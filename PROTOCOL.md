# Beholder protocol

This document is the contract between the agent and the mobile app. It is
versioned by `schema` in every snapshot and by the pairing payload version.

## Pairing payload v2

The QR content is:

```
bh1:<base64url(raw)>
```

`base64url` uses the URL-safe alphabet and **no padding**.

### Binary layout

| Offset | Size | Field |
|---|---|---|
| 0 | 1 | version = `2` |
| 1 | 1 | host type |
| 2.. | variable | host |
| .. | 2 | port, uint16 big-endian |
| .. | 1 | server ID length |
| .. | N | server ID bytes, e.g. `srv_ab12cd34` |
| .. | 1 | token length |
| .. | N | token bytes |
| .. | 16 | certificate fingerprint |

Host types:

| Value | Meaning | Host bytes |
|---|---|---|
| 0 | IPv4 | 4 bytes |
| 1 | hostname | 1 byte length + bytes |
| 2 | IPv6 | 16 bytes |
| 3 | mDNS-derived | none |

For type 3 the host is:

```
beholder-<server-id-without-srv_->local
```

normalized to lowercase; any character outside `[a-z0-9-]` becomes `-`.

### Derived values

- **Bearer token** = `base64url(token bytes)` without padding.
- **Pinned fingerprint** = the 16 bytes in the payload; compare with the first
  16 bytes of `SHA-256(certificate DER)`.
- **Server name** is not in the payload; fetch it from `/api/v1/info`.

### Connecting

1. If the payload has a server ID, browse mDNS for `_beholder._tcp`.
2. Match the service whose TXT record `sid` equals the payload server ID.
3. Use the discovered address and port (LAN path).
4. If mDNS is unavailable, connect to the host from the payload. For type 1
   (DDNS), resolve DNS on every connection; never cache the IP.
5. Verify the certificate fingerprint.
6. Use `Authorization: Bearer <token>` for all requests.

mDNS TXT records:

| Key | Value |
|---|---|
| `sid` | `srv_ab12cd34` |
| `name` | hostname |
| `schema` | snapshot schema version |
| `tls` | `1` or `0` |
| `fp` | certificate fingerprint without colons |

## REST API

Base: `https://<host>:<port>`. JSON with UTF-8.

### `GET /api/v1/health`

No authentication. Returns:

```json
{
  "status": "ok",
  "name": "beholder",
  "version": "0.3.0",
  "uptime_sec": 123,
  "clients": 1,
  "max_clients": 100,
  "last_snapshot_age_sec": 2,
  "collectors_ok": true,
  "collector_status": { "...": "..." }
}
```

`status` is `degraded` when the first snapshot is missing, older than 30s, or a
collector reports an error.

### `GET /api/v1/info`

Authenticated. Returns server identity, listen/TLS info, health summary,
`collector_status`, and a `network` object:

```json
{
  "server": {"id": "srv_ab12cd34", "name": "host", "version": "0.3.0"},
  "schema": 2,
  "listen": "0.0.0.0:8787",
  "tls": true,
  "health": {"uptime_sec": 123, "clients": 1, "collectors_ok": true},
  "token": {"id": "tok_ab12cd34", "device": "phone", "expires_at": "2027-01-01T00:00:00Z"},
  "collector_status": {"cpu": "ok", "...": "..."},
  "network": {
    "public_ip": "203.0.113.10",
    "public_ip_error": "",
    "ddns_enabled": true,
    "ddns_last_ip": "203.0.113.10",
    "ddns_last_update": "2026-12-08T00:00:00Z",
    "ddns_error": "",
    "ddns_verified": true,
    "mdns_enabled": true,
    "mdns_name": "beholder-ab12cd34.local",
    "local_ips": ["192.168.1.10"]
  }
}
```

Snapshot network interfaces include an optional `mac` field (used by the mobile
app for Wake-on-LAN).

### `GET /api/v1/metrics`

Authenticated. Returns the latest snapshot (see below).

### `GET /api/v1/docker/{id}/logs?tail=100`

Authenticated. Returns `{"id": "...", "tail": 100, "logs": "..."}`. Requires
Docker access on the agent.

### `POST /api/v1/docker/{id}/{start|stop|restart}`

Authenticated. Requires `actions.enabled: true` in the agent config. Starts,
stops or restarts a container. Returns `{"id": "...", "action": "...", "ok": true}`.
The target must match `actions.allowed_containers` when the list is non-empty.
All actions are appended to `audit.log` in the state directory.

### `POST /api/v1/services/{name}/{start|stop|restart}`

Authenticated. Requires `actions.enabled: true`. Runs `systemctl` for a unit.
The unit name must match `actions.allowed_services` when the list is non-empty.
Unit names are restricted to `[A-Za-z0-9@._:-]+`.

### `GET /api/v1/services/{name}/logs?lines=200`

Authenticated. Returns recent `journalctl` output for a unit:
`{"name": "...", "lines": 200, "logs": "..."}`.

### `GET /metrics`

Authenticated. Prometheus text exposition format. Use a dedicated device token.

## WebSocket `/api/v1/stream`

Authenticated. Header `Authorization: Bearer <token>`, or `?token=` for clients
that cannot set headers. The server sends:

1. `hello`:

```json
{"type": "hello", "schema": 2, "server": {"id": "...", "name": "...", "version": "..."}}
```

2. The current snapshot immediately.
3. A snapshot after every collection tick.
4. Ping frames every 30 seconds; respond with pong.

Max clients is `server.max_clients` (default 100). Slow clients have frames
dropped rather than blocked. Reconnect with backoff on any close.

## Snapshot schema v2

```json
{
  "schema": 2,
  "timestamp": "2026-12-08T00:00:00Z",
  "server": {"id": "srv_...", "name": "host", "version": "0.3.0"},
  "host": {"hostname": "...", "os": "...", "kernel": "...", "arch": "...", "uptime_sec": 0},
  "cpu": {"model": "...", "usage_percent": 0, "per_core": [0], "load": [0,0,0], "temp_c": 0},
  "memory": {"total": 0, "used": 0, "available": 0, "used_percent": 0,
             "swap_total": 0, "swap_used": 0, "swap_percent": 0},
  "disks": [{"device": "...", "mount": "/", "fstype": "ext4",
             "total": 0, "used": 0, "free": 0, "used_percent": 0,
             "inodes_total": 0, "inodes_used": 0, "inodes_used_percent": 0}],
  "disk_io": [{"device": "nvme0n1", "read_bytes": 0, "write_bytes": 0,
               "read_ops": 0, "write_ops": 0, "read_time_ms": 0, "write_time_ms": 0}],
  "network": [{"iface": "eth0", "up": true, "mtu": 1500,
               "rx_bytes_per_sec": 0, "tx_bytes_per_sec": 0,
               "rx_total_bytes": 0, "tx_total_bytes": 0,
               "errin": 0, "errout": 0, "dropin": 0, "dropout": 0}],
  "gpus": [{"index": 0, "vendor": "nvidia", "name": "...",
            "busy_percent": 0, "temp_c": 0, "mem_used_bytes": 0, "mem_total_bytes": 0}],
  "docker": {"available": true, "containers": [{
    "id": "...", "name": "web", "image": "nginx", "state": "running",
    "status": "Up 2 hours", "health": "healthy", "restart_count": 0,
    "started_at": "2026-12-08T00:00:00Z", "uptime_sec": 0,
    "cpu_percent": 0, "mem_used_bytes": 0, "mem_limit_bytes": 0,
    "mem_percent": 0, "net_rx_bytes": 0, "net_tx_bytes": 0,
    "pids": 0, "block_read_bytes": 0, "block_write_bytes": 0
  }]},
  "processes": [{"pid": 1, "name": "...", "cpu_percent": 0,
                 "memory_percent": 0, "rss_bytes": 0, "command_line": "..."}],
  "services": [{"name": "...", "load": "loaded", "active": "failed",
                "sub": "failed", "description": "..."}],
  "fans": [{"name": "...", "rpm": 0}],
  "power": [{"name": "...", "type": "Mains", "status": "...",
             "online": true, "capacity_percent": 0,
             "energy_now_wh": 0, "power_now_w": 0, "voltage_now_v": 0}],
  "raid": [{"name": "md0", "level": "raid1", "state": "active", "devices": 2, "failed": 0}],
  "zfs": [{"name": "tank", "state": "ONLINE", "size_bytes": 0, "alloc_bytes": 0, "free_bytes": 0}],
  "smart": [{"device": "/dev/sda", "model": "...", "passed": true, "temp_c": 0}],
  "collector_status": {
    "host": "ok", "cpu": "ok", "memory": "ok", "disk": "ok", "disk_io": "ok",
    "network": "ok", "gpu": "ok", "docker": "unavailable: ...",
    "processes": "ok", "services": "ok", "sensors": "ok",
    "raid": "disabled", "zfs": "disabled", "smart": "disabled"
  },
  "status": "ok",
  "alerts": [{"level": "warn", "metric": "disk:/", "message": "..."}]
}
```

Optional arrays may be omitted when empty. `collector_status` values:

- `ok`
- `error: <detail>`
- `disabled` (configured off or external tool absent)
- `unavailable` (Docker daemon/socket not reachable)

Consumers must tolerate unknown fields and missing optional arrays.

## Versioning

- `schema` changes when the snapshot contract changes incompatibly.
- Pairing payload version is the first byte after `bh1:`; version 1 (without
  server ID) is still accepted by the agent's decoder.
- Clients should ignore unknown JSON fields.
