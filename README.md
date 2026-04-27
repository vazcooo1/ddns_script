# ddns-service

Self-hosted **Cloudflare** Dynamic DNS for home-labs and home-routed services. A single static binary, a scoped API token, and an OS-managed service — no third-party DDNS provider, no account-wide credentials, no plaintext secrets at rest.

![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)
![Platform](https://img.shields.io/badge/platform-linux%20%7C%20windows-blue)
![Service](https://img.shields.io/badge/service-systemd%20%7C%20NSSM-success)
![Secret](https://img.shields.io/badge/secret%20store-DPAPI%20%7C%20systemd--creds-9cf)

---

## What it does

| | |
|---|---|
| **Updates one DNS record** | Keeps `A` and/or `AAAA` for one FQDN pointed at this host's current public IP, on **Cloudflare**. Other providers are out of scope by design. |
| **Multi-provider IP discovery** | Queries 3+ independent IP-echo services and only trusts a value a majority agree on, so a single hijacked or misconfigured provider can't poison your DNS. |
| **Event-driven, not just polled** | Subscribes to OS network-change notifications (Windows `iphlpapi`, Linux `netlink`) so DNS catches up within seconds of an ISP reconnect. A 5-minute timer is the safety net, not the primary signal. |
| **Only PATCHes on change** | An IP that hasn't moved produces zero Cloudflare API calls. |
| **Scoped API token** | Token is a Cloudflare *Custom Token* with exactly two permissions on exactly one zone: `Zone:Zone:Read` and `Zone:DNS:Edit`. Compromise of the token cannot touch other zones, the account, or anything outside DNS. |
| **No plaintext secrets** | Token at rest is encrypted by the OS machine-bound secret store (DPAPI on Windows, `systemd-creds` on Linux). The plaintext lives in the running process and nowhere else. |

---

## Supported platforms

| OS | Service manager | Secret store | IP-change events |
|---|---|---|---|
| Windows 10/11, Server 2016+ | NSSM | DPAPI (`CRYPTPROTECT_LOCAL_MACHINE`) | `NotifyIpInterfaceChange` |
| Ubuntu / Pop!_OS / Debian (systemd ≥ 250) | systemd | `systemd-creds` (TPM2 when available) | `AF_NETLINK` `RTMGRP_*` |

Tested on Pop!_OS 22.04+ / Windows 11. Other systemd ≥ 250 distros should work; only Pop!_OS and Ubuntu are exercised regularly.

---

## Quickstart

### Linux

**From source** (recommended while there are no signed releases):

```bash
git clone https://github.com/vazcooo1/ddns_script
cd ddns_script
sudo ./scripts/install.sh
sudo ddns-service setup
sudo systemctl enable --now ddns-service
sudo journalctl -u ddns-service -f
```

**From a release binary**:

```bash
# Replace VERSION with the tag you want
VERSION=v0.1.0
curl -LO "https://github.com/vazcooo1/ddns_script/releases/download/${VERSION}/ddns-service-linux-amd64.tar.gz"
tar xzf "ddns-service-linux-amd64.tar.gz"
sudo install -m 0755 ddns-service /usr/local/bin/
# Pull the install scripts + unit template from the same release tarball, or clone the repo
sudo ./scripts/install.sh   # detects existing binary and skips the build step
```

### Windows

```powershell
git clone https://github.com/vazcooo1/ddns_script
cd ddns_script
go build -o ddns-service.exe ./cmd/ddns-service
# or grab ddns-service-windows-amd64.zip from a release

.\ddns-service.exe setup                  # interactive wizard
.\scripts\install-service.ps1             # elevated shell
```

NSSM must be on `PATH` — `winget install NSSM.NSSM` or download from <https://nssm.cc/>.

---

## Cloudflare API token setup

The wizard validates your token before writing anything. Create it at <https://dash.cloudflare.com/profile/api-tokens> with:

- **Permissions**:
  - `Zone` → `Zone` → `Read`
  - `Zone` → `DNS` → `Edit`
- **Zone Resources**: `Include` → `Specific zone` → *your zone*

Do **not** use a Global API Key. Do **not** scope the token wider than one zone. The point of this project is that even total token disclosure cannot escape one DNS zone.

---

## Architecture

```
            ┌──────────────────────────────────────────────┐
            │            Cloudflare API (HTTPS)            │
            │   token: Zone:Read + DNS:Edit, ONE zone      │
            └────────────────────┬─────────────────────────┘
                                 │ PATCH only on change
            ┌────────────────────┴─────────────────────────┐
            │                ddns-service                  │
            │                                              │
            │   netwatch ──┐                               │
            │   (OS event) │                               │
            │              ▼                               │
            │   ticker ──► debouncer ──► checkAndUpdate    │
            │   (5 min)                  ▲     │           │
            │                            │     │ (Δ?)      │
            │                            │     ▼           │
            │                       ┌────┴───────┐         │
            │                       │   ipdisc   │         │
            │                       │ majority   │         │
            │                       │ vote of N  │         │
            │                       │ HTTP echos │         │
            │                       └────────────┘         │
            │                                              │
            │   secret  ◄──── token at rest ────► state    │
            │   (DPAPI /     (machine-bound)     (last-IP) │
            │    sd-creds)                                 │
            └──────────────────────────────────────────────┘
                       │                    │
                       ▼                    ▼
                  Windows: NSSM        Linux: systemd
                                       (LoadCredentialEncrypted)
```

### Components

- **`internal/ipdisc`** — fans out to N HTTP IP-echo providers, returns the value with majority agreement (≥ 2 matching). On disagreement the round is skipped, not guessed.
- **`internal/netwatch`** — `Watch(ctx) <-chan struct{}` with a buffer-1 channel and event coalescing. Linux uses `AF_NETLINK` subscribed to `RTMGRP_LINK | RTMGRP_IPV4_IFADDR | RTMGRP_IPV6_IFADDR | RTMGRP_IPV4_ROUTE | RTMGRP_IPV6_ROUTE`. Windows uses `iphlpapi.NotifyIpInterfaceChange`.
- **`internal/secret`** — token store. Linux: `systemd-creds encrypt`/`decrypt` via the system binary, with a `$CREDENTIALS_DIRECTORY` fast path so the running unit reads the already-decrypted blob from tmpfs without spawning a subprocess. Windows: `crypt32.dll` `CryptProtectData`/`CryptUnprotectData` with `CRYPTPROTECT_LOCAL_MACHINE`.
- **`internal/cloudflare`** — minimal client; only the four endpoints we need (verify, list zones, list records, update/create/delete records). Retries with backoff on transient failures.
- **`internal/service`** — orchestrator. Debounces netwatch events (~15 s), ticks every 5 min, decides change-or-not, calls Cloudflare only on Δ, persists `last-IPv4` / `last-IPv6` to `state.json`.
- **`cmd/ddns-service`** — single binary, several subcommands (see below).

Platform divergences live in `*_windows.go` / `*_linux.go` files inside each package via Go build tags. There is no central platform abstraction layer; each feature owns its split.

---

## Filesystem layout

### Linux

| Path | Mode | Owner | What |
|---|---|---|---|
| `/usr/local/bin/ddns-service` | `0755` | `root:root` | binary (auto on `$PATH`) |
| `/etc/ddns-service/` | `0750` | `root:ddns` | config root |
| `/etc/ddns-service/config.yaml` | `0640` | `root:ddns` | config (no plaintext token) |
| `/etc/ddns-service/credentials/cf_token.cred` | `0640` | `root:ddns` | encrypted token (systemd-creds blob) |
| `/var/lib/ddns-service/state.json` | `0600` | `ddns:ddns` | last-seen IPs |
| `/var/log/ddns-service/ddns.log` | `0640` | `ddns:ddns` | rotating log |
| `/etc/systemd/system/ddns-service.service` | `0644` | `root:root` | unit file |

The service runs as the unprivileged `ddns` user with `ProtectSystem=strict`, `NoNewPrivileges=yes`, `MemoryDenyWriteExecute=yes`, `RestrictAddressFamilies=AF_INET AF_INET6 AF_NETLINK AF_UNIX`.

### Windows

Everything under `%ProgramData%\ddns-service\`:

| File | What |
|---|---|
| `config.yaml` | config including base64 DPAPI ciphertext of the token |
| `state.json` | last-seen IPs |
| `logs\ddns.log` | rotating log |
| `logs\stdout.log`, `stderr.log` | NSSM-captured streams |

---

## Subcommands

| Subcommand | Purpose |
|---|---|
| `setup` | Interactive wizard — collects token, zone, record; encrypts token; writes config. Linux: requires `sudo`. Windows: normal user shell. |
| `run` | Service mode (invoked by NSSM on Windows, systemd on Linux). |
| `check-now` | One-shot check-and-update. Exits after one pass. |
| `test` | Dry-run. Verifies token, prints current public IPs and current Cloudflare record values. No writes. |
| `delete-records` | Removes the A/AAAA records currently referenced in config and clears their IDs. Use before re-running `setup` at a different FQDN. Pass `-yes` to skip the confirmation prompt. |
| `version` | Print version, commit, and build date. |

All subcommands accept `-config <path>` to override the config file location.

---

## Troubleshooting

| Symptom | Cause / fix |
|---|---|
| `cloudflare token verify failed` | Token is wrong, expired, or missing the `Zone:DNS:Edit` scope. Re-run `setup`. |
| `decrypt token: ...` | Token blob can't be decrypted on this host. On Windows, DPAPI is machine-scoped; on Linux, `systemd-creds` is host-bound. Re-run `setup` after migrating to a new machine. |
| `no ipv4 majority` | Fewer than 2 IP providers returned a matching value. Either multiple providers are down or the network is flapping. The next tick retries; check the log for per-provider errors. |
| **Linux** service won't start | `journalctl -u ddns-service -e`. Common: missing credential file (re-run `setup`), `LoadCredentialEncrypted=` failure (mismatched name), DNS error (network not up). |
| **Windows** service won't start | `%ProgramData%\ddns-service\logs\stderr.log`. Common: bad token, no network, missing config. |

---

## Releases

The project ships pre-built binaries for `linux/amd64`, `linux/arm64`, and `windows/amd64`. To cut a release:

```bash
# Maintainer flow
./scripts/release.sh v0.1.0
```

That script:

1. Verifies a clean working tree and that you're on `main`.
2. Runs `go test ./...` on both Linux and the Windows cross-compile.
3. Builds three binaries with `-ldflags` baking in version + commit + build date.
4. Computes SHA-256 sums.
5. Creates a git tag and pushes it.
6. Creates a GitHub release via `gh release create` and uploads each binary plus the SHA-256 sums file.

Binaries are **not** committed to the git history (they're 7+ MB and produced reproducibly from source). They live as GitHub Release assets, fetched on demand by `install.sh`.

Requires: `gh` CLI authenticated (`gh auth login`), Go ≥ 1.26 toolchain, clean working tree.

---

## Development

### Layout

```
cmd/ddns-service/        # main binary entry point
internal/
  cloudflare/            # tiny CF API client
  config/                # YAML config; platform paths (paths_{windows,linux}.go)
  ipdisc/                # multi-provider IP discovery with majority vote
  logging/               # rotating file log + stderr tee
  netwatch/              # OS-event-driven IP-change watcher (per-OS impl)
  secret/                # token store (DPAPI on Win, systemd-creds on Linux)
  service/               # orchestrator: ticker + netwatch + checkAndUpdate
  setup/                 # interactive setup wizard
  state/                 # last-IP persistence
scripts/
  install.sh             # Linux installer (build + user + dirs + unit)
  uninstall.sh           # Linux uninstaller (--purge to wipe state)
  release.sh             # cross-platform release builder + GH release upload
  install-service.ps1    # Windows NSSM installer
  uninstall-service.ps1  # Windows NSSM uninstaller
  ddns-service.service.tmpl  # systemd unit template
```

### Build

The repo root has no `.go` files — it's a Go module with `cmd/ddns-service/` as the entry point. Builds:

```bash
go build ./...                              # all packages, both platforms
go build -o ddns-service ./cmd/ddns-service # named binary, host platform
GOOS=windows go build -o ddns-service.exe ./cmd/ddns-service
GOOS=linux GOARCH=arm64 go build -o ddns-service-arm64 ./cmd/ddns-service
```

### Tests

```bash
go test ./...
go vet ./...
GOOS=windows go vet ./...
sudo -E env "PATH=$PATH" go test ./...   # exercises root-only tests (netlink, systemd-creds round-trip)
```

Build tags keep platform-specific files compiling only on their target. CI runs both `linux/amd64` and a `windows/amd64` cross-compile sanity check.

### Patterns to follow when contributing

- New platform-specific behavior goes in a new file pair (`foo_windows.go`, `foo_linux.go`) inside the package that owns it. **No central platform abstraction layer.**
- Cross-platform code should never import `golang.org/x/sys/windows` or `golang.org/x/sys/unix` directly — those imports only appear in build-tagged files.
- The `secret` package's exported API differs per OS (Windows: `Protect([]byte) ([]byte, error)`; Linux: `Protect([]byte, string) error`). Callers go through `setup/secretstore_*.go` and `service/tokenload_*.go` so this asymmetry doesn't leak.

---

## Why Cloudflare-only?

Two reasons:

1. **Scoped tokens.** Cloudflare's token model lets you grant exactly the two permissions this service needs on exactly one zone. No other major DNS provider matches that posture as cleanly. Route 53 IAM works but is heavier; most consumer DNS providers ship account-wide credentials only.
2. **Free, fast, well-documented API.** Cloudflare's DNS API is rate-limit-friendly for this use case (one PATCH every few hours at most), the `dns_records` schema is stable, and `api.cloudflare.com` has near-universal reachability.

If you need a different provider, the `internal/cloudflare` package is small and isolated; an analogous `internal/route53` is plausible, but no plans to ship one.

---

## Security notes

- Token compromise is bounded to one DNS zone.
- Token never appears in logs.
- On Linux, the token file at `/etc/ddns-service/credentials/cf_token.cred` is a `systemd-creds` ciphertext, host-bound (TPM2 when present, else `/var/lib/systemd/credential.secret`). Cloning the disk to another host invalidates it.
- On Windows, the token blob in `config.yaml` is encrypted with `CRYPTPROTECT_LOCAL_MACHINE`, so any process running as any user on this PC can decrypt it. This is an intentional tradeoff so the NSSM-hosted service (Local System) can decrypt a config written by the interactive setup user. Do not use this build on a shared Windows host with non-trusted local accounts.

---

## License

Add a `LICENSE` file before publishing. Recommended: MIT or Apache-2.0.
