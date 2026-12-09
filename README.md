# Beholder

Beholder is a Linux server monitoring agent. It collects CPU, GPU, memory, disk,
disk I/O, network, Docker, processes, systemd failures, fans/power and
RAID/ZFS/SMART health, then exposes the data over HTTPS/WebSocket for a mobile
app or Prometheus.

- **Agent only** — no database or cloud dependency.
- **TLS with certificate pinning** — self-signed certificate, fingerprint
  embedded in the pairing QR.
- **Compact pairing** — binary payload v2, mDNS discovery and auto public IP.
- **Dynamic addresses** — built-in mDNS name for LAN, optional DDNS for a
  changing public IP.
- **Telegram alerts** — alert transitions (new, level change, resolved) with
  cooldown, even when the mobile app is closed.
- **Opt-in actions** — start/stop/restart Docker containers and systemd units,
  with allowlists and an append-only audit log.
- **Wake-on-LAN metadata** — network interfaces expose their MAC addresses.
- **Prometheus exporter** — `/metrics` for Grafana.
- **No history on the agent** — the mobile app keeps its own history; the agent
  always serves the latest snapshot and real-time stream.

## Architecture

```
collectors ──► processing/thresholds ──► snapshot
                                          │
                    ┌─────────────────────┼─────────────────────┐
                    ▼                     ▼                     ▼
              HTTPS REST             WebSocket             Prometheus
           /api/v1/metrics         /api/v1/stream            /metrics
                    │                     │
                    └──────── mobile app / Grafana ─────────┘
```

Slow collectors (Docker, GPU, processes, SMART) are cached between ticks. Each
collector reports its own status (`ok`, `error: ...`, `disabled`,
`unavailable`) in `collector_status`.

## Quick start

Requirements: Linux, systemd, Go 1.27+ to build. Optional: Docker for container
metrics, `nvidia-smi` for NVIDIA, `smartmontools`/`zpool` for storage health.

```bash
git clone <repo> beholder-core
cd beholder-core
make build
sudo ./scripts/install.sh          # binary, systemd unit, example config
sudo beholder pair --device phone --png /home/$USER/beholder-qr.png
```

The install script does not overwrite an existing `/etc/beholder/beholder.yaml`.
Edit it if needed, then:

```bash
sudo systemctl enable --now beholder
curl -k https://127.0.0.1:8787/api/v1/health
```

The service listens on `0.0.0.0:8787` by default. Open TCP 8787 in the firewall
and, if the machine is behind a router, forward the port to it.

## Pairing

```bash
sudo beholder pair --config /etc/beholder/beholder.yaml \
  --device phone --ttl 720h --png /home/$USER/beholder-qr.png
```

`pair` prints:

- a compact `bh1:...` payload,
- server address (config, auto public IP or mDNS),
- server ID and mDNS name,
- full TLS fingerprint,
- an ASCII QR and optional PNG.

Scanning the QR in the mobile app is enough. Add `--rotate` to revoke all
existing tokens and issue a fresh one. `--ttl` sets a token expiry.

### How the app connects

1. Decode `bh1:` (see [PROTOCOL.md](PROTOCOL.md)).
2. Try mDNS `_beholder._tcp`, matching TXT `sid` to the payload server ID.
3. Otherwise connect to the host from the payload. For a hostname (DDNS),
   resolve DNS on every connect — do not cache the IP.
4. Verify the first 16 bytes of SHA-256 of the TLS certificate against the
   payload fingerprint.
5. Send `Authorization: Bearer <base64url(token)>`.

## Addressing modes

### Static white IP (automatic)

Leave `server.public_host` empty. At startup and in `pair`, the agent detects the
public IP, adds it to the TLS SAN and embeds it in the QR. No configuration is
needed. Open TCP 8787. If the IP changes, re-run `pair` (and regenerate the
certificate) or enable DDNS.

### Dynamic public IP (DDNS)

```yaml
server:
  public_host: "myhost.duckdns.org"

network:
  public_ip:
    enabled: true
    url: "https://api.ipify.org"
    fallback_urls:
      - "https://api64.ipify.org"
      - "https://ifconfig.me/ip"
  ddns:
    enabled: true
    hostname: "myhost.duckdns.org"
    method: "GET"                  # GET or POST
    verify: true
    update_url: "https://www.duckdns.org/update?domains=myhost&token=SECRET&ip={ip}"
```

The QR contains the stable hostname. The agent detects the public IP every 5
minutes, updates the DDNS record when it changes, and verifies DNS if
`verify: true`. If `{ip}` is omitted, the agent appends `?ip=<detected-ip>`.
`method: POST` sends `ip=<ip>` as a form body; `headers` can add auth headers.

### Local dynamic IP (mDNS)

The agent advertises:

- host `beholder-<server-id>.local`,
- service `_beholder._tcp` with TXT `sid`, `name`, `schema`, `tls`, `fp`.

The name follows the LAN IP when DHCP changes it. No DDNS or relay is needed on
the same LAN. The QR payload uses host type 3, so the app can derive the mDNS
name from the server ID.

### Grey IP / CGNAT

A private or CGNAT address cannot be reached from the internet without a relay
or port forwarding. Beholder does not include a relay. Options:

- same LAN: use mDNS,
- router port forwarding + DDNS: works only if the ISP is not CGNAT,
- public relay/VPN: separate component, not part of this agent.

The agent warns when the detected address is in the CGNAT range
(`100.64.0.0/10`).

## Configuration

See [`beholder/configs/beholder.example.yaml`](beholder/configs/beholder.example.yaml)
for a complete example. Main sections:

- `server` — listen address, public host, state dir, Docker socket, TLS,
  rate limit, max clients, allowed IPs.
- `network` — public IP detection, DDNS, mDNS.
- `collection` — intervals, top processes, systemd services, SMART interval.
- `thresholds` — CPU, memory, disk and temperature alerts.
- `logging` — level.
- `notifications` — Telegram alerts on alert transitions.
- `actions` — allow Docker/systemd start/stop/restart (disabled by default).

If the config contains DDNS credentials, keep it `0600`.

Environment overrides: `BEHOLDER_LISTEN`, `BEHOLDER_PUBLIC_HOST`,
`BEHOLDER_STATE_DIR`, `BEHOLDER_DOCKER_SOCKET`, `BEHOLDER_LOG_LEVEL`,
`BEHOLDER_PUBLIC_IP_URL`, `BEHOLDER_DDNS_UPDATE_URL`, `BEHOLDER_MDNS_ENABLED`.

## Commands

```bash
beholder run                       # daemon + API
beholder pair                      # token + QR
beholder status [--json]           # one snapshot
beholder watch [--json]            # live terminal view
beholder cpu|memory|disk|io|net|gpu|docker|processes|services|sensors|storage
beholder tokens list
beholder tokens revoke <id>
beholder tokens revoke-all --yes
beholder cert info
beholder cert regenerate
beholder config check
beholder notify test              # send a Telegram test message
beholder doctor [--json]
beholder --version
```

## Telegram notifications

The agent can send alert transitions to Telegram while the mobile app is closed:

```yaml
notifications:
  enabled: true
  min_level: "warn"        # warn or critical
  cooldown: "15m"          # repeat a still-firing alert at most this often
  telegram:
    bot_token: "123456:ABC..."
    chat_id: "123456789"
```

Create a bot with `@BotFather`, send it a message, and read `chat_id` from
`https://api.telegram.org/bot<token>/getUpdates`. Then verify:

```bash
sudo beholder notify test --config /etc/beholder/beholder.yaml
```

New alerts, level changes and resolved alerts are sent once; repeats are
rate-limited by `cooldown`. State is stored in `<state_dir>/notify.json`.

## Actions

Docker and systemd actions are disabled by default:

```yaml
actions:
  enabled: true
  allowed_containers: []   # empty = all, or exact names/IDs, "*" wildcard
  allowed_services: []     # empty = all, e.g. ["nginx.service"]
```

Any paired device token can perform actions, so enable this deliberately.
Every action is written to `<state_dir>/audit.log` with IP, target and result.
The mobile app asks for confirmation before each action.

`doctor` checks config, public IP, DNS, mDNS, certificate coverage, local API,
Docker, GPU and collector statuses.

## API

Authenticated endpoints (except `/api/v1/health`):

| Method | Path | Description |
|---|---|---|
| GET | `/api/v1/health` | status, uptime, clients, collector health |
| GET | `/api/v1/info` | server ID/name, network status, collector status |
| GET | `/api/v1/metrics` | latest snapshot |
| GET | `/api/v1/stream` | WebSocket: `hello`, then snapshots, ping/pong |
| GET | `/api/v1/docker/{id}/logs?tail=100` | container log tail |
| POST | `/api/v1/docker/{id}/{start,stop,restart}` | container action (opt-in) |
| POST | `/api/v1/services/{name}/{start,stop,restart}` | systemd action (opt-in) |
| GET | `/api/v1/services/{name}/logs?lines=200` | journal tail |
| GET | `/metrics` | Prometheus text format |

Auth: `Authorization: Bearer <token>`. Query token is accepted only for the
WebSocket endpoint. Optional `server.allowed_ips` restricts clients; optional
`server.tls.client_ca` enables mTLS; TLS 1.2/1.3.

See [PROTOCOL.md](PROTOCOL.md) for the full payload and snapshot contract.

## Prometheus

```yaml
scrape_configs:
  - job_name: beholder
    scheme: https
    tls_config:
      insecure_skip_verify: true
    authorization:
      credentials: <device-token>
    static_configs:
      - targets: ["server:8787"]
```

Use a dedicated token from `beholder tokens list` / `pair`.

## Security

- Self-signed TLS certificate, valid 10 years, pinned by the app.
- Per-device tokens with optional expiry; revoke individually or all.
- Rate limiting per IP; lockout after repeated auth failures.
- Optional IP allowlist and mTLS client CA.
- The service runs as root by default because Docker/sensors may require it.
  On servers where that is not needed, use a dedicated user with Docker group
  membership and adjust the unit.
- Regenerating the certificate changes the fingerprint: every device must pair
  again.

## Development

```bash
make test          # go test ./...
make vet           # go vet ./...
make build         # bin/beholder
make cross         # dist/beholder-linux-{amd64,arm64}
make packages      # deb/rpm via nfpm, if installed
```

CI runs `go vet`, `go test -race`, and cross-builds. Tagged releases build
Linux amd64/arm64 archives.

## License

MIT. See [LICENSE](LICENSE).
