# Cross-platform OS abstraction for ddns-service

**Status:** approved (design phase)
**Date:** 2026-04-26
**Scope:** add Linux (Ubuntu / Pop!_OS) support to ddns-service, keeping Windows behavior unchanged.

## 1. Goal

ddns-service today only runs as a Windows service hosted by NSSM. This work adds first-class Linux support running as a systemd service, with the same security posture as the Windows build (machine-bound encrypted token, OS-event-driven IP-change detection on top of polling). The implementation extends the project's existing per-feature platform-split pattern rather than introducing a centralized abstraction layer.

## 2. Non-goals

- Debian / RPM packaging (`.deb`, `.rpm`). The installer is `install.sh`; package-manager integration is future work.
- Auto-update of the binary. Re-running `install.sh` is the upgrade path.
- macOS support.
- Backwards compatibility with existing live Windows deployments. There are none; one YAML field rename is acceptable.
- CI configuration changes.
- Replacing the Windows build's NSSM workflow. Windows continues to ship via the existing PowerShell scripts.

## 3. Architectural decisions

### 3.1 Code organization — per-feature platform splits

We extend the codebase's existing pattern: each feature package (`internal/secret`, `internal/netwatch`, etc.) owns its own `*_windows.go` / `*_linux.go` split via Go build tags. We do **not** introduce a central `internal/osplat/` package, because the platform concerns (secret storage, netlink watching, default paths, post-install instructions) are independent and would not benefit from a shared abstraction object.

A small platform-aware helper lives in `internal/setup/` and `internal/service/` to encapsulate the divergence in *how* the token is loaded/stored, since the secret package's API necessarily differs between OSes (Windows returns a YAML-embeddable blob; Linux writes a separate credential file).

### 3.2 Secret storage on Linux — `systemd-creds`

Linux uses `systemd-creds` for at-rest token encryption. Rationale: it provides the closest semantic mirror of Windows DPAPI machine-scope (host-bound, non-portable, automatic re-keying with TPM2 when available, host-key fallback otherwise), and it integrates natively with systemd via `LoadCredentialEncrypted=` so the running service receives an already-decrypted token via tmpfs without any in-process crypto code. systemd ≥ 250 is a hard requirement (Pop!_OS 22.04+ ships ≥ 249; Pop!_OS 22.10+ has 251+; the user has 255).

Trade-off accepted: commands run outside systemd (`setup`, `check-now`, `test`, `delete-records`) need a separate decryption path that shells out to `systemd-creds decrypt` and therefore requires root. This is consistent with the operations being administrative anyway.

### 3.3 Network-change watching on Linux — netlink

Linux uses `AF_NETLINK` / `NETLINK_ROUTE` to subscribe to interface, address, and route changes (`RTMGRP_LINK | RTMGRP_IPV4_IFADDR | RTMGRP_IPV6_IFADDR | RTMGRP_IPV4_ROUTE | RTMGRP_IPV6_ROUTE`). Implemented via `golang.org/x/sys/unix` (already a dependency). The exported function signature matches Windows: `func Watch(ctx context.Context) (<-chan struct{}, error)`. The existing service-side debouncer (~15 s default) handles event coalescing.

### 3.4 Filesystem layout (Linux)

| Path | Purpose | Mode | Owner |
|---|---|---|---|
| `/usr/local/bin/ddns-service` | binary (auto on `$PATH`) | `0755` | `root:root` |
| `/etc/ddns-service/` | config root | `0750` | `root:ddns` |
| `/etc/ddns-service/config.yaml` | config (no plaintext token) | `0640` | `root:ddns` |
| `/etc/ddns-service/credentials/` | credential dir | `0750` | `root:ddns` |
| `/etc/ddns-service/credentials/cf_token.cred` | encrypted token | `0640` | `root:ddns` |
| `/var/lib/ddns-service/state.json` | last-seen IPs | `0600` | `ddns:ddns` |
| `/var/log/ddns-service/ddns.log` | rotating log | `0640` | `ddns:ddns` |
| `/etc/systemd/system/ddns-service.service` | unit | `0644` | `root:root` |

Service user: `ddns` — system user, no shell, home `/var/lib/ddns-service`, locked password. Created by `install.sh` with `useradd --system --no-create-home --shell /usr/sbin/nologin --home-dir /var/lib/ddns-service ddns`.

### 3.5 systemd unit hardening (default)

```ini
[Unit]
Description=Cloudflare Dynamic DNS updater
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/ddns-service run
Restart=on-failure
RestartSec=5s
User=ddns
Group=ddns
LoadCredentialEncrypted=cf_token:/etc/ddns-service/credentials/cf_token.cred
ReadWritePaths=/var/lib/ddns-service /var/log/ddns-service
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
NoNewPrivileges=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_NETLINK AF_UNIX
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
```

`Type=simple` (not `notify`); the existing service does not call `sd_notify`, and integrating it is not justified by the current behavior.

## 4. File plan

### 4.1 New files

- `internal/secret/secret_linux.go` — systemd-creds wrapper.
- `internal/netwatch/netwatch_linux.go` — netlink watcher.
- `internal/config/paths_windows.go` — relocates current `DataDir()` / `DefaultPath()`; adds `DefaultLogPath()`, `DefaultStatePath()`.
- `internal/config/paths_linux.go` — Linux defaults including `CredentialPath()`, `DefaultLogPath()`, `DefaultStatePath()`.
- `internal/config/validate_windows.go` — Windows `validateTokenPresence(c)` (require `APITokenSecret != ""`).
- `internal/config/validate_linux.go` — Linux `validateTokenPresence(c)` (stat `CredentialPath()`).
- `internal/setup/secretstore_windows.go` — `storeToken(cfg, plaintext)` — embeds DPAPI blob in YAML field.
- `internal/setup/secretstore_linux.go` — `storeToken(cfg, plaintext)` — writes credential file via systemd-creds; requires `EUID=0`.
- `internal/setup/postinstall_windows.go` — current `printNSSMInstructions()` renamed `printPostInstall()`.
- `internal/setup/postinstall_linux.go` — prints systemd next-steps.
- `internal/service/tokenload_windows.go` — `loadToken(cfg)` — `secret.UnprotectBase64(cfg.Cloudflare.APITokenSecret)`.
- `internal/service/tokenload_linux.go` — `loadToken(cfg)` — `secret.LoadToken(config.CredentialPath())` (auto-uses `$CREDENTIALS_DIRECTORY` under systemd, falls back to `systemd-creds decrypt` from CLI).
- `scripts/install.sh` — installer.
- `scripts/uninstall.sh` — uninstaller.
- `scripts/ddns-service.service.tmpl` — unit file (single source of truth, `install.sh` copies verbatim).
- `config.example.linux.yaml` — Linux example config.

### 4.2 Files removed

- `internal/secret/dpapi_stub.go` — replaced by `secret_linux.go`.
- `internal/netwatch/netwatch_stub.go` — replaced by `netwatch_linux.go`.
- `ddns-service.exe` (repo root) — moved to `.gitignore`.

### 4.3 Files edited

- `cmd/ddns-service/main.go` — usage text becomes platform-neutral; existing logic untouched.
- `internal/config/config.go` — `DataDir()` and `DefaultPath()` move out to platform files; `Defaults()` consumes new `DefaultLogPath()` / `DefaultStatePath()` helpers; field `APITokenDPAPI` (YAML key `api_token_dpapi`) renamed to `APITokenSecret` (YAML key `api_token_secret`).
- `internal/config/validate_windows.go` / `validate_linux.go` — extracts the token-presence check from the cross-platform `Validate()`. Windows requires `APITokenSecret != ""`; Linux requires the credential file at `CredentialPath()` to exist and be readable. The rest of `Validate()` stays in `config.go` and calls `validateTokenPresence(c)` (defined per OS) at the appropriate point.
- `internal/setup/setup.go` — replaces inline `secret.ProtectBase64` / config-field assignment with a call to `storeToken(cfg, token)`; replaces `printNSSMInstructions()` call with `printPostInstall()`.
- `internal/service/service.go` — replaces inline `secret.UnprotectBase64(cfg.Cloudflare.APITokenDPAPI)` with `loadToken(cfg)`. Same call site, both OSes.
- `cmd/ddns-service/main.go` `cmdDeleteRecords` — same `loadToken(cfg)` substitution.
- `internal/config/config_test.go` — update for the renamed field.
- `.gitignore` — add `ddns-service`, `ddns-service.exe`, `build/`.
- `README.md` — Linux install section.
- `config.example.yaml` — keep as Windows-flavored, drop the YAML key rename note inline.

## 5. Subsystem detail

### 5.1 `internal/secret/secret_linux.go`

API:

```go
// Protect encrypts plaintext into a systemd-creds credential file at credPath.
// Caller must be root. Sets owner root:ddns, mode 0640. Atomic via tmp+rename.
// Implementation: pipes plaintext into `systemd-creds encrypt --name=cf_token - <credPath>`.
func Protect(plaintext []byte, credPath string) error

// LoadToken returns the decrypted token. Two paths:
//   1. Under systemd: $CREDENTIALS_DIRECTORY is set; reads $CREDENTIALS_DIRECTORY/cf_token directly.
//   2. CLI: shells out to `systemd-creds decrypt <credPath> -`. Requires root.
func LoadToken(credPath string) (string, error)
```

The Windows `Protect` and `Unprotect` keep their current signatures (`[]byte → []byte`); they are only called from `internal/setup/secretstore_windows.go` and `internal/service/tokenload_windows.go`, so no shared interface is needed. The package compiles cleanly on both OSes via build tags.

`UnprotectBase64` and `ProtectBase64` (in `secret.go`) become Windows-only by adding `//go:build windows` to `secret.go`. The Linux build does not need them.

### 5.2 `internal/netwatch/netwatch_linux.go`

```go
func Watch(ctx context.Context) (<-chan struct{}, error)
```

Implementation outline:

1. Open socket: `unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)`.
2. Bind: `unix.Bind(fd, &unix.SockaddrNetlink{Family: AF_NETLINK, Groups: RTMGRP_LINK | RTMGRP_IPV4_IFADDR | RTMGRP_IPV6_IFADDR | RTMGRP_IPV4_ROUTE | RTMGRP_IPV6_ROUTE})`.
3. Reader goroutine: loops on `unix.Recvfrom`. On any successful recv, non-blocking send to the buffer-of-1 channel (drop if already pending — same coalescing behavior as Windows). Exits when read fails (e.g., on socket close).
4. Cancel goroutine: blocks on `<-ctx.Done()`, calls `unix.Close(fd)` to unblock the reader, then `close(events)`.

No message parsing — any netlink message in our subscribed groups is signal enough to wake the debouncer.

### 5.3 `internal/config/paths_linux.go`

```go
//go:build linux

package config

import "path/filepath"

const (
    sysConfigDir = "/etc/ddns-service"
    dataDir      = "/var/lib/ddns-service"
    logDir       = "/var/log/ddns-service"
)

func DataDir() string          { return dataDir }
func DefaultPath() string      { return filepath.Join(sysConfigDir, "config.yaml") }
func CredentialPath() string   { return filepath.Join(sysConfigDir, "credentials/cf_token.cred") }
func DefaultLogPath() string   { return filepath.Join(logDir, "ddns.log") }
func DefaultStatePath() string { return filepath.Join(dataDir, "state.json") }
```

`paths_windows.go` declares `DataDir`, `DefaultPath`, `DefaultLogPath`, `DefaultStatePath` (same shape as today). It does **not** declare `CredentialPath()`; that symbol exists only in `paths_linux.go` because its only callers are `secretstore_linux.go` and `tokenload_linux.go`. Keeping it Linux-only avoids an unused stub on Windows.

`config.go`'s `Defaults()` becomes:

```go
Logging: LoggingConfig{
    Path:       DefaultLogPath(),
    // ...
},
State: StateConfig{Path: DefaultStatePath()},
```

### 5.4 `internal/setup/secretstore_*.go`

Windows:

```go
//go:build windows

package setup

import (
    "github.com/vazcooo1/ddns_script/internal/config"
    "github.com/vazcooo1/ddns_script/internal/secret"
)

func storeToken(cfg *config.Config, token string) error {
    blob, err := secret.ProtectBase64(token)
    if err != nil { return err }
    cfg.Cloudflare.APITokenSecret = blob
    return nil
}
```

Linux:

```go
//go:build linux

package setup

import (
    "fmt"
    "os"

    "github.com/vazcooo1/ddns_script/internal/config"
    "github.com/vazcooo1/ddns_script/internal/secret"
)

func storeToken(cfg *config.Config, token string) error {
    if os.Geteuid() != 0 {
        return fmt.Errorf("setup must be run as root (sudo) on Linux to write the systemd credential")
    }
    if err := secret.Protect([]byte(token), config.CredentialPath()); err != nil {
        return err
    }
    // YAML field stays empty on Linux; the credential lives at config.CredentialPath().
    cfg.Cloudflare.APITokenSecret = ""
    return nil
}
```

`setup.Run` swaps:

```go
blob, err := secret.ProtectBase64(token)
if err != nil { ... }
// ...
cfg.Cloudflare.APITokenDPAPI = blob
```

for:

```go
if err := storeToken(&cfg, token); err != nil {
    return fmt.Errorf("store token: %w", err)
}
```

### 5.5 `internal/service/tokenload_*.go`

Windows:

```go
//go:build windows

package service

import (
    "github.com/vazcooo1/ddns_script/internal/config"
    "github.com/vazcooo1/ddns_script/internal/secret"
)

func loadToken(cfg *config.Config) (string, error) {
    return secret.UnprotectBase64(cfg.Cloudflare.APITokenSecret)
}
```

Linux:

```go
//go:build linux

package service

import (
    "github.com/vazcooo1/ddns_script/internal/config"
    "github.com/vazcooo1/ddns_script/internal/secret"
)

func loadToken(cfg *config.Config) (string, error) {
    return secret.LoadToken(config.CredentialPath())
}
```

`service.New` becomes:

```go
token, err := loadToken(cfg)
if err != nil {
    return nil, fmt.Errorf("decrypt token: %w", err)
}
```

The same swap is needed in `cmd/ddns-service/main.go`'s `cmdDeleteRecords` (which currently calls `secret.UnprotectBase64` directly). It moves to `service.LoadTokenForCLI(cfg)` or equivalent — concretely, expose a small wrapper from the `service` package so `main.go` doesn't need its own platform split. Alternative: pull the delete-records logic into the `service` package as a method, which is cleaner and removes the duplicated wiring.

**Decision:** move `cmdDeleteRecords`'s body into a new `service.DeleteRecords(ctx, cfg, opts) error` method. `main.go`'s `cmdDeleteRecords` shrinks to flag parsing + confirmation prompt + a single call. This keeps platform-specific token loading inside the `service` package only.

### 5.6 Setup post-install instructions

`postinstall_linux.go`:

```go
//go:build linux

package setup

import "fmt"

func printPostInstall() {
    fmt.Println()
    fmt.Println("Next steps:")
    fmt.Println("  sudo systemctl enable --now ddns-service")
    fmt.Println("  sudo systemctl status ddns-service")
    fmt.Println("  sudo journalctl -u ddns-service -f")
    fmt.Println()
}
```

`postinstall_windows.go` is the existing `printNSSMInstructions` body, renamed.

## 6. install.sh

```bash
#!/usr/bin/env bash
set -euo pipefail

# (1) root check
[[ $EUID -eq 0 ]] || { echo "install.sh must be run as root" >&2; exit 1; }

# (2) repo root
REPO="$(cd "$(dirname "$0")/.." && pwd)"

# (3) preflight
command -v go         >/dev/null || { echo "go not found"; exit 1; }
command -v useradd    >/dev/null || { echo "useradd not found"; exit 1; }
command -v systemctl  >/dev/null || { echo "systemctl not found"; exit 1; }
SYSTEMD_VER=$(systemctl --version | awk 'NR==1{print $2}')
[[ "$SYSTEMD_VER" -ge 250 ]] || { echo "systemd >= 250 required (have $SYSTEMD_VER)"; exit 1; }
GO_OK=$(go version | awk '{print $3}' | sed 's/go//' | awk -F. '{ if ($1>1 || ($1==1 && $2>=26)) print "ok" }')
[[ "$GO_OK" == "ok" ]] || { echo "go >= 1.26 required"; exit 1; }

# (4) build
VERSION=$(git -C "$REPO" describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT=$(git -C "$REPO" rev-parse --short HEAD 2>/dev/null || echo none)
BUILT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
mkdir -p "$REPO/build"
( cd "$REPO" && \
  go build -trimpath \
    -ldflags "-s -w -X main.buildVersion=$VERSION -X main.buildCommit=$COMMIT -X main.buildDate=$BUILT" \
    -o "$REPO/build/ddns-service" ./cmd/ddns-service )

# (5) user
id ddns >/dev/null 2>&1 || \
    useradd --system --no-create-home --shell /usr/sbin/nologin --home-dir /var/lib/ddns-service ddns

# (6) dirs
install -d -m 0750 -o root -g ddns /etc/ddns-service /etc/ddns-service/credentials
install -d -m 0750 -o ddns -g ddns /var/lib/ddns-service /var/log/ddns-service

# (7) binary + unit
install -m 0755 -o root -g root "$REPO/build/ddns-service" /usr/local/bin/ddns-service
install -m 0644 -o root -g root "$REPO/scripts/ddns-service.service.tmpl" /etc/systemd/system/ddns-service.service
systemctl daemon-reload

# (8) next steps
cat <<EOF

ddns-service installed.

Next:
  sudo ddns-service setup
  sudo systemctl enable --now ddns-service
  sudo systemctl status ddns-service
  sudo journalctl -u ddns-service -f

To upgrade later: re-run this script. Config and state survive.
To uninstall:     sudo ./scripts/uninstall.sh    (add --purge to wipe config + state)
EOF
```

## 7. uninstall.sh

```bash
#!/usr/bin/env bash
set -euo pipefail

[[ $EUID -eq 0 ]] || { echo "uninstall.sh must be run as root" >&2; exit 1; }

PURGE=false
[[ "${1:-}" == "--purge" ]] && PURGE=true

systemctl disable --now ddns-service 2>/dev/null || true
rm -f /etc/systemd/system/ddns-service.service
rm -f /usr/local/bin/ddns-service
systemctl daemon-reload

if $PURGE; then
    rm -rf /etc/ddns-service /var/lib/ddns-service /var/log/ddns-service
    userdel ddns 2>/dev/null || true
    echo "Purged config, state, logs, and ddns user."
else
    echo "Service stopped and binary/unit removed."
    echo "Config (/etc/ddns-service), state (/var/lib/ddns-service), logs (/var/log/ddns-service),"
    echo "and the ddns user remain. Re-run with --purge to remove them."
fi
```

## 8. Testing strategy

- **Cross-platform compilation:** `go build ./...` and `go vet ./...` pass on both OSes after the build-tag discipline is in place. Verified locally on Linux; Windows verification is the user's responsibility (no Windows host accessible from this environment).
- **Unit tests:** existing `secret/dpapi_windows_test.go` is untouched and continues to gate Windows behavior. New `secret/secret_linux_test.go` does a round-trip via the real `systemd-creds` binary if present and skips otherwise (`t.Skip` in the absence of `systemd-creds` or root). New `netwatch/netwatch_linux_test.go` opens the watcher and asserts the channel returns when a dummy interface is created/destroyed (`ip link add type dummy`); skipped without root or `ip`.
- **Integration:** post-install, run `sudo ddns-service test` (dry run) to verify token decryption and Cloudflare reachability before enabling the service.
- **CI:** out of scope.

## 9. Migration

There are no live deployments. The single behavior change visible to the existing Windows author is the YAML field rename (`api_token_dpapi` → `api_token_secret`). Existing example configs and the example file are updated. Anyone with a hand-written config edits one line.

## 10. Out of scope (explicit)

- Linux-side TPM enrollment guidance (systemd-creds handles TPM2 transparently when present).
- IPv6-only hosts (already handled by existing IPv6 fallback logic).
- DNS-over-HTTPS for IP discovery (existing HTTP discoverers stay).
- Multiple Cloudflare records per host (single record only, as today).
- GUI / TUI for setup beyond the existing line-prompted wizard.
