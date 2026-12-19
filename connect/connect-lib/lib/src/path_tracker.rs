use std::collections::HashMap;
use std::net::SocketAddr;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use iroh::endpoint::{AfterHandshakeOutcome, Connection, EndpointHooks, WeakConnectionHandle};
use iroh::{EndpointId, RelayUrl, TransportAddr};

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum PathKind {
    Direct(SocketAddr),
    Relay(RelayUrl),
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct PeerPath {
    pub kind: PathKind,
    pub rtt: Duration,
}

#[derive(Clone, Debug, Default)]
pub struct PathTracker {
    connections: Arc<Mutex<HashMap<EndpointId, Vec<WeakConnectionHandle>>>>,
}

impl PathTracker {
    pub fn selected_path(&self, remote_id: EndpointId) -> Option<PeerPath> {
        let handles = self.connections.lock().ok()?.get(&remote_id)?.clone();
        handles
            .iter()
            .rev()
            .filter_map(|handle| handle.upgrade())
            .filter(|conn| conn.close_reason().is_none())
            .find_map(|conn| selected_path_of(&conn))
    }

    fn reclaim(&self, remote_id: EndpointId) {
        if let Ok(mut map) = self.connections.lock()
            && let Some(handles) = map.get_mut(&remote_id)
        {
            handles.retain(is_live);
            if handles.is_empty() {
                map.remove(&remote_id);
            }
        }
    }
}

fn is_live(handle: &WeakConnectionHandle) -> bool {
    handle
        .upgrade()
        .is_some_and(|conn| conn.close_reason().is_none())
}

fn selected_path_of(conn: &Connection) -> Option<PeerPath> {
    let paths = conn.paths();
    let path = paths.iter().find(|p| p.is_selected())?;
    let kind = match path.remote_addr() {
        TransportAddr::Ip(addr) => PathKind::Direct(*addr),
        TransportAddr::Relay(url) => PathKind::Relay(url.clone()),
        _ => return None,
    };
    Some(PeerPath {
        kind,
        rtt: path.rtt(),
    })
}

impl EndpointHooks for PathTracker {
    async fn after_handshake<'a>(&'a self, conn: &'a Connection) -> AfterHandshakeOutcome {
        let remote_id = conn.remote_id();
        let handle = conn.weak_handle();
        let closed = handle.closed();
        if let Ok(mut map) = self.connections.lock() {
            map.entry(remote_id).or_default().push(handle);
        }
        let tracker = self.clone();
        tokio::spawn(async move {
            closed.await;
            tracker.reclaim(remote_id);
        });
        AfterHandshakeOutcome::accept()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use iroh::endpoint::{RelayMode, presets};
    use iroh::{Endpoint, SecretKey};

    const ALPN: &[u8] = b"datum/path-tracker-test";

    #[tokio::test]
    async fn reports_selected_path_and_rtt_for_live_connection_only() {
        let server = Endpoint::builder(presets::N0)
            .relay_mode(RelayMode::Disabled)
            .secret_key(SecretKey::generate())
            .alpns(vec![ALPN.to_vec()])
            .bind_addr("127.0.0.1:0")
            .unwrap()
            .bind()
            .await
            .unwrap();
        let tracker = PathTracker::default();
        let client = Endpoint::builder(presets::N0)
            .relay_mode(RelayMode::Disabled)
            .secret_key(SecretKey::generate())
            .bind_addr("127.0.0.1:0")
            .unwrap()
            .hooks(tracker.clone())
            .bind()
            .await
            .unwrap();

        assert_eq!(tracker.selected_path(server.id()), None);

        let accept = tokio::spawn({
            let server = server.clone();
            async move {
                let conn = server.accept().await.unwrap().await.unwrap();
                conn.closed().await;
            }
        });
        let conn = client.connect(server.addr(), ALPN).await.unwrap();
        let (mut send, _recv) = conn.open_bi().await.unwrap();
        send.write_all(b"x").await.unwrap();

        let path = tracker.selected_path(server.id()).expect("live connection has a path");
        assert!(matches!(path.kind, PathKind::Direct(_)));

        conn.close(0u32.into(), b"done");
        drop(conn);
        accept.await.unwrap();
        client.close().await;
        assert_eq!(tracker.selected_path(server.id()), None);
    }

    #[tokio::test]
    async fn forgets_a_peer_once_its_last_connection_closes() {
        let tracker = PathTracker::default();
        let client = loopback_endpoint(Some(tracker.clone())).await;
        let server = loopback_endpoint(None).await;
        let accept = tokio::spawn({
            let server = server.clone();
            async move {
                let mut open = Vec::new();
                for _ in 0..2 {
                    open.push(server.accept().await.unwrap().await.unwrap());
                }
                for conn in open {
                    conn.closed().await;
                }
            }
        });

        let first = client.connect(server.addr(), ALPN).await.unwrap();
        let second = client.connect(server.addr(), ALPN).await.unwrap();
        assert_eq!(tracked_connections(&tracker, server.id()), Some(2));

        first.close(0u32.into(), b"done");
        wait_for_tracked(&tracker, server.id(), Some(1)).await;
        assert!(tracker.selected_path(server.id()).is_some());

        drop(second);
        wait_for_tracked(&tracker, server.id(), None).await;
        accept.await.unwrap();
    }

    async fn loopback_endpoint(tracker: Option<PathTracker>) -> Endpoint {
        let mut builder = Endpoint::builder(presets::N0)
            .relay_mode(RelayMode::Disabled)
            .secret_key(SecretKey::generate())
            .alpns(vec![ALPN.to_vec()])
            .bind_addr("127.0.0.1:0")
            .unwrap();
        if let Some(tracker) = tracker {
            builder = builder.hooks(tracker);
        }
        builder.bind().await.unwrap()
    }

    fn tracked_connections(tracker: &PathTracker, remote_id: EndpointId) -> Option<usize> {
        let map = tracker.connections.lock().unwrap();
        map.get(&remote_id).map(Vec::len)
    }

    async fn wait_for_tracked(tracker: &PathTracker, remote_id: EndpointId, want: Option<usize>) {
        for _ in 0..100 {
            if tracked_connections(tracker, remote_id) == want {
                return;
            }
            tokio::time::sleep(Duration::from_millis(50)).await;
        }
        assert_eq!(tracked_connections(tracker, remote_id), want);
    }
}
