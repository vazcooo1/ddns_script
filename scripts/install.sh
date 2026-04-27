#!/usr/bin/env bash
# install.sh — build and install ddns-service as a systemd service.
# Idempotent: re-running upgrades the binary and unit; preserves config/state.
set -euo pipefail

[[ $EUID -eq 0 ]] || { echo "install.sh must be run as root (sudo $0)" >&2; exit 1; }

REPO="$(cd "$(dirname "$0")/.." && pwd)"

# sudo strips PATH to secure_path on most distros, which doesn't include
# /usr/local/go/bin or ~go/bin. Re-extend PATH so we can find a user-installed
# Go toolchain. Caller can also: sudo -E ./scripts/install.sh
export PATH="/usr/local/go/bin:${SUDO_USER:+/home/$SUDO_USER/go/bin:}$PATH"

# --- preflight ---------------------------------------------------------------
need() { command -v "$1" >/dev/null || { echo "missing: $1 (PATH=$PATH)" >&2; exit 1; }; }
need go
need useradd
need install
need systemctl

SYSTEMD_VER=$(systemctl --version | awk 'NR==1{print $2}')
[[ "$SYSTEMD_VER" -ge 250 ]] || { echo "systemd >= 250 required (have $SYSTEMD_VER)" >&2; exit 1; }

GO_OK=$(go version | awk '{print $3}' | sed 's/go//' | awk -F. '{ if ($1>1 || ($1==1 && $2>=26)) print "ok" }')
[[ "$GO_OK" == "ok" ]] || { echo "go >= 1.26 required" >&2; exit 1; }

# --- build -------------------------------------------------------------------
VERSION=$(git -C "$REPO" describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT=$(git -C "$REPO" rev-parse --short HEAD 2>/dev/null || echo none)
BUILT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
mkdir -p "$REPO/build"
( cd "$REPO" && \
  go build -trimpath \
    -ldflags "-s -w -X main.buildVersion=$VERSION -X main.buildCommit=$COMMIT -X main.buildDate=$BUILT" \
    -o "$REPO/build/ddns-service" ./cmd/ddns-service )

# --- service user ------------------------------------------------------------
id ddns >/dev/null 2>&1 || \
    useradd --system --no-create-home --shell /usr/sbin/nologin --home-dir /var/lib/ddns-service ddns

# --- directories -------------------------------------------------------------
install -d -m 0750 -o root -g ddns /etc/ddns-service /etc/ddns-service/credentials
install -d -m 0750 -o ddns -g ddns /var/lib/ddns-service /var/log/ddns-service

# --- binary + unit -----------------------------------------------------------
install -m 0755 -o root -g root "$REPO/build/ddns-service" /usr/local/bin/ddns-service
install -m 0644 -o root -g root "$REPO/scripts/ddns-service.service.tmpl" /etc/systemd/system/ddns-service.service
systemctl daemon-reload

# --- next steps --------------------------------------------------------------
cat <<'EOF'

ddns-service installed.

Next:
  sudo ddns-service setup
  sudo systemctl enable --now ddns-service
  sudo systemctl status ddns-service
  sudo journalctl -u ddns-service -f

To upgrade later: re-run this script. Config, credentials, and state survive.
To uninstall:     sudo ./scripts/uninstall.sh    (--purge wipes config + state)
EOF
