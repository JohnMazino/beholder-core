#!/usr/bin/env bash
set -euo pipefail

if [ "${EUID}" -ne 0 ]; then
  echo "Run as root: sudo $0" >&2
  exit 1
fi

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="$ROOT/bin/beholder"

if [ ! -x "$BIN" ]; then
  echo "Binary not found: $BIN" >&2
  echo "Build it first with: make build" >&2
  exit 1
fi

install -Dm755 "$BIN" /usr/bin/beholder
install -Dm644 "$ROOT/beholder/packaging/beholder.service" /usr/lib/systemd/system/beholder.service
install -Dm644 "$ROOT/beholder/configs/beholder.example.yaml" /usr/share/beholder/beholder.example.yaml

install -d -m755 /etc/beholder
if [ ! -f /etc/beholder/beholder.yaml ]; then
  install -Dm600 "$ROOT/beholder/configs/beholder.example.yaml" /etc/beholder/beholder.yaml
  echo "Created /etc/beholder/beholder.yaml"
else
  echo "Keeping existing /etc/beholder/beholder.yaml"
fi

systemctl daemon-reload
systemctl enable --now beholder.service

echo
echo "Beholder installed."
echo "  status: systemctl status beholder"
echo "  logs:   journalctl -u beholder -f"
echo "  health: curl -k https://127.0.0.1:8787/api/v1/health"
echo
echo "Pair a device:"
echo "  sudo beholder pair --config /etc/beholder/beholder.yaml --device phone --png /home/\$USER/beholder-qr.png"
