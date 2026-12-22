#!/usr/bin/env bash
# ha-link spike add-on entrypoint.
#  1. Make this box's Connector key in /data (once). It never leaves the box.
#  2. Until enrolled, print the public key and wait.
#  3. Once link_config is set, serve Home Assistant on this box's network address.
set -euo pipefail

KEY=/data/connector.key
CFG=/data/ha-link.json
OPTS=/data/options.json

PUB=$(ha-link keygen -key "$KEY")

LINK=$(jq -r '.link_config // ""' "$OPTS")
FORWARD=$(jq -r '.forward' "$OPTS")
PORT=$(jq -r '.port' "$OPTS")

if [ -z "$LINK" ]; then
  cat <<EOF
==================================================================
 ha-link: this Home Assistant is NOT enrolled yet.

 Its public key is:

   $PUB

 Enroll it from a computer logged in to Datum:
   ha-link enroll -pubkey $PUB -project PROJECT -name NAME -network NETWORK

 Paste the JSON it prints into this add-on's Configuration tab
 (link_config), save, and restart the add-on.
==================================================================
EOF
  exec sleep infinity
fi

printf '%s\n' "$LINK" > "$CFG"
chmod 600 "$CFG"
if ! jq -e --arg pub "$PUB" '.public_key == $pub' "$CFG" >/dev/null; then
  echo "ha-link: link_config was enrolled for a different key (this box's key is $PUB). Enroll this key again." >&2
  exec sleep infinity
fi

echo "ha-link: public key $PUB"
echo "ha-link: serving $FORWARD on port $PORT of $(jq -r .address "$CFG") in network $(jq -r .network "$CFG")"
exec ha-link serve -key "$KEY" -config "$CFG" -port "$PORT" -forward "$FORWARD"
