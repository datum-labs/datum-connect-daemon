# Datum ha-link (spike)

Joins this Home Assistant to a Datum gVPC network with
[`ha-link`](../../ha-link), built on the connect-go SDK's userspace network
stack. It needs no TUN device, no `NET_ADMIN` and no privileges. Devices on the
same network reach Home Assistant at this box's network address.

This is a spike toward moving the add-on off the iroh tunnel and onto the new
Datum Connect.

## Set up

1. Start the add-on. The first start creates this box's Connector key in
   `/data`; the key never leaves the box. The **Log** tab shows its public key.
2. On a computer logged in to Datum, enroll that public key:

   ```sh
   ha-link enroll -pubkey PUBLIC_KEY -project PROJECT -name NAME -network NETWORK
   ```

   It creates the Connector and its network binding, waits until the gateway
   accepts the key, and prints a JSON config.
3. Paste that JSON into **Configuration → link_config**, save, and restart.

The log then shows the address Home Assistant is served on, for example
`[fd20:0:82:c:0:7:0:1]:80`.

## Options

| Option | Default | Meaning |
| --- | --- | --- |
| `link_config` | empty | The JSON from `ha-link enroll`. |
| `forward` | `127.0.0.1:80` | Where Home Assistant listens on this box. |
| `port` | `80` | The port other devices use on this box's network address. |

## Known limits

- **Private only.** Only devices on the same Datum network can reach Home
  Assistant. The ALB can't target new Connect devices yet.
- **Home Assistant sees these connections as local.** ha-link forwards raw TCP
  from `127.0.0.1`, so Home Assistant treats network traffic as coming from
  this box: local-only webhooks and trusted-network logins apply. Acceptable
  for a private spike; must be fixed before wider use.
- Enrollment is manual (paste the JSON). Pairing from the sidebar comes later.
