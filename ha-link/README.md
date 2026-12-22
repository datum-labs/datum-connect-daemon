# ha-link (spike)

Puts a device on a Datum Connect gVPC network with
[connect-go](https://github.com/datum-cloud/connect-go)'s userspace network
stack: no TUN interface, no root. Runs on Linux, macOS and Windows.

```sh
ha-link keygen -key FILE
ha-link enroll -key FILE -project P -name N -network NET [-gateway GW] -out CONFIG
ha-link enroll -pubkey HEX -project P -name N -network NET     # key stays on that device
ha-link serve  -key FILE -config CONFIG -port 80 -forward 127.0.0.1:80
ha-link local  -key FILE -config CONFIG -listen 127.0.0.1:8123 -to '[ADDRESS]:80'
```

- `enroll` uses `datumctl auth get-token` (override with `-token-cmd`) to create
  a `connect.datumapis.com` Connector and a ConnectNetworkBinding, waits for the
  binding to be Ready, and writes the gateway authority, VPC selector and the
  device's address.
- `serve` listens on the device's network address and forwards each connection
  to a local target. The Home Assistant add-on uses it.
- `local` listens on this machine and forwards each connection into the network.

The network needs a ConnectGateway (by default named after the network).
`datumctl connect join NETWORK` offers to create one.

Pinned to connect-go `8ee4e8002f0c` (SDK contract 0.3), which production
gateways accepted on 2026-12-21.

Build: `CGO_ENABLED=0 go build` with Go 1.27.5 or later.
