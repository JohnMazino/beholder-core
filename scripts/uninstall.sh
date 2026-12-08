#!/usr/bin/env bash
set -euo pipefail

if [ "${EUID}" -ne 0 ]; then
  echo "Run as root: sudo $0 [--purge]" >&2
  exit 1
fi

PURGE=0
if [ "${1:-}" = "--purge" ]; then
  PURGE=1
fi

systemctl disable --now beholder.service 2>/dev/null || true
rm -f /usr/bin/beholder /usr/lib/systemd/system/beholder.service /usr/share/beholder/beholder.example.yaml
rmdir /usr/share/beholder 2>/dev/null || true
systemctl daemon-reload

if [ "$PURGE" -eq 1 ]; then
  rm -rf /etc/beholder /var/lib/beholder
  echo "Beholder removed, including config and state."
else
  echo "Beholder removed. Config and state kept:"
  echo "  /etc/beholder/beholder.yaml"
  echo "  /var/lib/beholder"
  echo "Use --purge to remove them too."
fi
