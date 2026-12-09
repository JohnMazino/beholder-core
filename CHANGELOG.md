# Changelog

## 0.4.0 — 2026-12-09

- Telegram alert notifications with min level, cooldown and persisted state.
- `beholder notify test` command.
- Token metadata (device and expiry) in `/api/v1/info`.
- Opt-in Docker and systemd actions: start/stop/restart, journal logs.
- Action allowlists and append-only `audit.log`.
- Network interfaces expose their MAC address for Wake-on-LAN.
- Protocol documentation for token metadata and action endpoints.

## 0.3.0

- Pairing payload v2 with server ID and mDNS-derived host.
- Built-in mDNS responder: stable `beholder-<id>.local`, `_beholder._tcp`
  service with TXT metadata, re-registration on IP change.
- Automatic public IP detection with fallback services; auto host in QR and
  certificate.
- DDNS hardening: GET/POST, custom headers, `{ip}` or appended `?ip=`, DNS
  verification, retry/backoff, CGNAT warning.
- Per-device token IDs, optional expiry, `tokens list/revoke/revoke-all`.
- Certificate coverage checks, auto-regeneration at service start, `cert info`
  and `cert regenerate`.
- Collector status map and partial-failure reporting.
- New metrics: disk I/O, inodes, network errors/drops/interface state, top
  processes, failed systemd services, fans/power, RAID/ZFS/SMART, Intel GPU,
  Docker health/restarts/PIDs/block I/O and on-demand log tail.
- Collector caching/ intervals for Docker, GPU, processes, SMART.
- WebSocket ping/pong and max-client limit.
- IP allowlist, auth failure lockout, mTLS option, TLS 1.2/1.3, query token
  restricted to WebSocket.
- Detailed `/api/v1/health`, Prometheus `/metrics`.
- `doctor`, `config check`, install/uninstall scripts, CI/release workflows,
  packaging templates and documentation.

## 0.2.0

- Docker, disk, network, GPU metrics.
- HTTPS REST and WebSocket API.
- Compact QR pairing, automatic public IP, mDNS, DDNS.
- Local CLI (`status`, `watch`, sections), systemd unit.

## 0.1.0

- Initial Go agent with CPU, memory and GPU probes.
