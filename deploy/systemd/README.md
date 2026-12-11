# ZRoute systemd Base Units (NOT Executed Outside Local)

> **WARNING:** These unit files are base deployment artifacts adapted from `OmniRoute/fork/deploy/systemd/`. They have **NOT** been executed on any remote host or VPS.

## Architecture
- `zroute-gateway.socket` holds the public port (`127.0.0.1:20128`) while the gateway sleeps.
- First connection wakes `zroute-gateway-proxy.service` (`systemd-socket-proxyd --exit-idle-time=15min`), which starts `zroute-gateway-backend.service` (`127.0.0.1:20138`).
- `zroute-dataplane.service` runs independently and exposes `/run/zroute/dataplane.sock` with `RuntimeDirectoryMode=0700` and `UMask=0077` (socket mode `0600`).
- `zroute-healthcheck.timer` + `zroute-healthcheck.service` implement **asleep-skip**: if `zroute-gateway-backend.service` is inactive (idle-exited), the healthcheck exits `0` without waking the socket-activated service.
- Secrets are loaded strictly from `0600` `EnvironmentFile` paths (`/etc/zroute/gateway.env`).
