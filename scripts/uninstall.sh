#!/usr/bin/env bash
# uninstall.sh — remove ddns-service. Pass --purge to also wipe config/state/user.
set -euo pipefail

[[ $EUID -eq 0 ]] || { echo "uninstall.sh must be run as root (sudo $0)" >&2; exit 1; }

PURGE=false
[[ "${1:-}" == "--purge" ]] && PURGE=true

systemctl disable --now ddns-service 2>/dev/null || true
rm -f /etc/systemd/system/ddns-service.service
rm -f /usr/local/bin/ddns-service
systemctl daemon-reload

if $PURGE; then
    rm -rf /etc/ddns-service /var/lib/ddns-service /var/log/ddns-service
    userdel ddns 2>/dev/null || true
    echo "Purged config, credentials, state, logs, and ddns user."
else
    echo "Service stopped and binary/unit removed."
    echo "Config, credentials, state, logs, and the ddns user remain. Re-run with --purge to remove them."
fi
