# Cross-platform OS abstraction — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add Linux (Ubuntu/Pop!_OS) support to ddns-service running under systemd, while keeping the Windows/NSSM build untouched.

**Architecture:** Per-feature platform-tagged Go files (`*_windows.go`, `*_linux.go`) — no central abstraction. Linux secret storage uses `systemd-creds` (TPM2-when-available, host-key fallback) decrypted at unit start via `LoadCredentialEncrypted=`. Linux IP-change detection uses `AF_NETLINK`. An `install.sh` builds, installs, and wires up the systemd unit; `uninstall.sh` reverses it.

**Tech Stack:** Go 1.26+, `golang.org/x/sys/unix` (already a dep) for netlink, `systemd-creds` (system binary, ≥250) for secrets, `bash`/`install`/`useradd`/`systemctl` for installer, systemd unit file with sandboxing directives.

**Reference:** Spec at `docs/superpowers/specs/2026-04-26-cross-platform-os-abstraction-design.md`. Read it before starting; this plan references decisions from it without restating them.

**Working environment:** Linux host (Pop!_OS, systemd 255). Windows behavior must continue compiling but cannot be runtime-tested here. After every code task, run BOTH:
- `go build ./...` (Linux)
- `GOOS=windows go build ./...` (Windows cross-compile check)
- `go vet ./...` and `GOOS=windows go vet ./...`

If any of those fail, the task is not done.

---

## Task 1: Rename config field `APITokenDPAPI` → `APITokenSecret`

**Why first:** atomic rename touching small, well-bounded set of files. Leaves both platforms still compiling. Removes the Windows-specific name from cross-platform code so subsequent tasks don't carry it forward.

**Files:**
- Modify: `internal/config/config.go` (field declaration)
- Modify: `internal/setup/setup.go` (one assignment site)
- Modify: `internal/service/service.go` (one read site, in `New`)
- Modify: `cmd/ddns-service/main.go` (one read site, in `cmdDeleteRecords`)
- Modify: `internal/config/config_test.go` (uses the field — verify and update)
- Modify: `config.example.yaml` (YAML key in example)

- [ ] **Step 1: Verify cross-platform build baseline**

Run:
```bash
cd /home/basque/OneDrive/GitHub/ddns_script
go build ./... && GOOS=windows go build ./... && go vet ./... && GOOS=windows go vet ./...
```
Expected: all four succeed. (If they don't, stop and investigate before renaming.)

- [ ] **Step 2: Locate every occurrence of `APITokenDPAPI` and `api_token_dpapi`**

Run:
```bash
grep -rn 'APITokenDPAPI\|api_token_dpapi' --include='*.go' --include='*.yaml' .
```
Expected: hits in `config.go`, `setup.go`, `service.go`, `main.go`, `config_test.go`, `config.example.yaml`. Note exact files/lines.

- [ ] **Step 3: Update `internal/config/config.go`**

Change the struct field:
```go
// Before:
APITokenDPAPI string `yaml:"api_token_dpapi"`

// After:
APITokenSecret string `yaml:"api_token_secret"`
```

Also update the message in `Validate()`:
```go
// Before:
if c.Cloudflare.APITokenDPAPI == "" {
    return fmt.Errorf("cloudflare.api_token_dpapi is empty (run `setup`)")
}

// After:
if c.Cloudflare.APITokenSecret == "" {
    return fmt.Errorf("cloudflare.api_token_secret is empty (run `setup`)")
}
```

- [ ] **Step 4: Update callers**

`internal/setup/setup.go` (one line — find `cfg.Cloudflare.APITokenDPAPI = blob`, change to `cfg.Cloudflare.APITokenSecret = blob`).
`internal/service/service.go` (`secret.UnprotectBase64(cfg.Cloudflare.APITokenDPAPI)` → `secret.UnprotectBase64(cfg.Cloudflare.APITokenSecret)`).
`cmd/ddns-service/main.go` (in `cmdDeleteRecords`, same substitution).

- [ ] **Step 5: Update `config.example.yaml`**

Change the YAML key:
```yaml
# Before:
  api_token_dpapi: ""       # DPAPI-encrypted token (machine scope, base64)

# After:
  api_token_secret: ""      # platform-encrypted token blob (Windows only; Linux uses /etc/ddns-service/credentials/cf_token.cred)
```

- [ ] **Step 6: Update `internal/config/config_test.go`**

Read the file first, then rename any reference to `APITokenDPAPI` to `APITokenSecret`. (Likely one or two occurrences in test fixtures.)

- [ ] **Step 7: Verify nothing references the old name**

Run:
```bash
grep -rn 'APITokenDPAPI\|api_token_dpapi' --include='*.go' --include='*.yaml' .
```
Expected: no matches.

- [ ] **Step 8: Build + test on both platforms**

Run:
```bash
go build ./... && GOOS=windows go build ./... && go vet ./... && GOOS=windows go vet ./... && go test ./...
```
Expected: all pass. (Linux `go test ./...` skips Windows-only tests automatically via build tags.)

- [ ] **Step 9: Commit (optional — user has said "forget git" for now; skip unless re-instructed)**

```bash
git add -A
git commit -m "Rename cloudflare.api_token_dpapi → api_token_secret (cross-platform-neutral name)"
```

---

## Task 2: Extract platform-aware paths

**Why next:** small, isolated refactor. Lets every later task reference `config.DefaultLogPath()` etc. without touching paths again.

**Files:**
- Create: `internal/config/paths_windows.go`
- Create: `internal/config/paths_linux.go`
- Modify: `internal/config/config.go` (remove `DataDir()`/`DefaultPath()`, simplify `Defaults()`)

- [ ] **Step 1: Create `internal/config/paths_windows.go`**

```go
//go:build windows

package config

import (
	"os"
	"path/filepath"
)

// DataDir returns %ProgramData%\ddns-service (or C:\ProgramData fallback).
func DataDir() string {
	pd := os.Getenv("ProgramData")
	if pd == "" {
		pd = `C:\ProgramData`
	}
	return filepath.Join(pd, "ddns-service")
}

// DefaultPath is the config.yaml location NSSM uses.
func DefaultPath() string { return filepath.Join(DataDir(), "config.yaml") }

// DefaultLogPath is the rotating log location.
func DefaultLogPath() string { return filepath.Join(DataDir(), "logs", "ddns.log") }

// DefaultStatePath is the last-seen-IPs state file.
func DefaultStatePath() string { return filepath.Join(DataDir(), "state.json") }
```

- [ ] **Step 2: Create `internal/config/paths_linux.go`**

```go
//go:build linux

package config

import "path/filepath"

const (
	sysConfigDir = "/etc/ddns-service"
	dataDir      = "/var/lib/ddns-service"
	logDir       = "/var/log/ddns-service"
)

// DataDir is the writable runtime data directory (state).
func DataDir() string { return dataDir }

// DefaultPath is /etc/ddns-service/config.yaml.
func DefaultPath() string { return filepath.Join(sysConfigDir, "config.yaml") }

// CredentialPath is the encrypted systemd-creds blob for the Cloudflare token.
func CredentialPath() string { return filepath.Join(sysConfigDir, "credentials/cf_token.cred") }

// DefaultLogPath is the rotating log location.
func DefaultLogPath() string { return filepath.Join(logDir, "ddns.log") }

// DefaultStatePath is the last-seen-IPs state file.
func DefaultStatePath() string { return filepath.Join(dataDir, "state.json") }
```

(`CredentialPath()` is Linux-only — Windows has no analogue and no caller for it.)

- [ ] **Step 3: Modify `internal/config/config.go`**

Delete the existing `DataDir()` and `DefaultPath()` functions (they live in the platform files now). Update `Defaults()` to consume `DefaultLogPath()` and `DefaultStatePath()`:

```go
// Before:
Logging: LoggingConfig{
    Path:       filepath.Join(dir, "logs", "ddns.log"),
    MaxSizeMB:  10,
    ...
},
State: StateConfig{Path: filepath.Join(dir, "state.json")},

// After:
Logging: LoggingConfig{
    Path:       DefaultLogPath(),
    MaxSizeMB:  10,
    ...
},
State: StateConfig{Path: DefaultStatePath()},
```

Remove the unused `dir := DataDir()` line at the top of `Defaults()` if it becomes orphaned. Remove the `os` and `path/filepath` imports from `config.go` if nothing else in the file uses them after the move (check — `Save()` still uses `filepath.Dir`, so keep `path/filepath`; `os` may also still be used by `Load`/`Save`, keep it).

- [ ] **Step 4: Build + vet on both platforms**

```bash
go build ./... && GOOS=windows go build ./... && go vet ./... && GOOS=windows go vet ./... && go test ./...
```
Expected: all pass.

- [ ] **Step 5: Commit (optional)**

```bash
git add internal/config/
git commit -m "Extract platform-aware path defaults"
```

---

## Task 3: Platform-aware token-presence validation

**Why:** Linux validation must check the credential file exists on disk (token is not in YAML). Windows checks the YAML field. Splitting `validateTokenPresence` lets `Validate()` itself stay cross-platform.

**Files:**
- Create: `internal/config/validate_windows.go`
- Create: `internal/config/validate_linux.go`
- Modify: `internal/config/config.go` (replace inline check in `Validate()` with call to helper)
- Test: extend or add `internal/config/config_test.go`

- [ ] **Step 1: Write a failing test for the Linux helper**

Append to `internal/config/config_test.go`:

```go
//go:build linux

func TestValidateTokenPresence_Linux_FileMissing(t *testing.T) {
	// CredentialPath() points at /etc/ddns-service/credentials/cf_token.cred which
	// won't exist in a plain test environment. Helper should report it.
	c := &Config{}
	if err := validateTokenPresence(c); err == nil {
		t.Fatal("expected error when credential file missing, got nil")
	}
}
```

(This test file becomes platform-tagged; if `config_test.go` is unsplit, copy this into a new file `internal/config/validate_linux_test.go` instead, with the build tag at top.)

- [ ] **Step 2: Run the test — expect compile failure**

```bash
go test ./internal/config/...
```
Expected: FAIL because `validateTokenPresence` doesn't exist yet.

- [ ] **Step 3: Create `internal/config/validate_linux.go`**

```go
//go:build linux

package config

import (
	"fmt"
	"os"
)

// validateTokenPresence verifies the systemd-creds credential file exists.
// The token is not stored in YAML on Linux; the file at CredentialPath() is.
func validateTokenPresence(_ *Config) error {
	p := CredentialPath()
	if _, err := os.Stat(p); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("credential file %s does not exist (run `sudo ddns-service setup`)", p)
		}
		return fmt.Errorf("stat credential file %s: %w", p, err)
	}
	return nil
}
```

- [ ] **Step 4: Create `internal/config/validate_windows.go`**

```go
//go:build windows

package config

import "fmt"

// validateTokenPresence verifies the YAML field holds an encrypted blob.
func validateTokenPresence(c *Config) error {
	if c.Cloudflare.APITokenSecret == "" {
		return fmt.Errorf("cloudflare.api_token_secret is empty (run `setup`)")
	}
	return nil
}
```

- [ ] **Step 5: Modify `internal/config/config.go`**

In `Validate()`, replace:

```go
if c.Cloudflare.APITokenSecret == "" {
    return fmt.Errorf("cloudflare.api_token_secret is empty (run `setup`)")
}
```

with:

```go
if err := validateTokenPresence(c); err != nil {
    return err
}
```

- [ ] **Step 6: Run the new test — expect pass**

```bash
go test ./internal/config/... -v -run TestValidateTokenPresence_Linux_FileMissing
```
Expected: PASS.

- [ ] **Step 7: Build + vet on both platforms, full test suite**

```bash
go build ./... && GOOS=windows go build ./... && go vet ./... && GOOS=windows go vet ./... && go test ./...
```
Expected: all pass.

- [ ] **Step 8: Commit (optional)**

```bash
git add internal/config/
git commit -m "Split Validate() token-presence check per platform"
```

---

## Task 4: Replace netwatch stub with real netlink watcher

**Why:** can be done independently of the secret refactor. Same exported signature, so callers don't change. Once landed, Linux gains the same event-driven IP-change reaction Windows already has.

**Files:**
- Delete: `internal/netwatch/netwatch_stub.go`
- Create: `internal/netwatch/netwatch_linux.go`
- Create: `internal/netwatch/netwatch_linux_test.go` (skipped if not root or `ip` missing)

- [ ] **Step 1: Write a failing test**

Create `internal/netwatch/netwatch_linux_test.go`:

```go
//go:build linux

package netwatch

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestWatch_FiresOnInterfaceChange(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to add a dummy interface")
	}
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("requires `ip` command")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}

	// Drain any startup events.
	drainFor := time.NewTimer(200 * time.Millisecond)
	for draining := true; draining; {
		select {
		case <-events:
		case <-drainFor.C:
			draining = false
		}
	}

	const ifname = "ddnstest0"
	if out, err := exec.Command("ip", "link", "add", ifname, "type", "dummy").CombinedOutput(); err != nil {
		t.Fatalf("ip link add: %v: %s", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command("ip", "link", "del", ifname).Run()
	})

	select {
	case <-events:
		// got an event, success
	case <-time.After(2 * time.Second):
		t.Fatal("no event received within 2s of `ip link add`")
	}
}

func TestWatch_ChannelClosesOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	events, err := Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	cancel()
	select {
	case _, ok := <-events:
		if ok {
			// drain, then check next
			select {
			case _, ok2 := <-events:
				if ok2 {
					t.Fatal("channel did not close after first drain")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("channel did not close within 2s of cancel")
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("channel did not close within 2s of cancel")
	}
}
```

- [ ] **Step 2: Run the test — expect compile failure**

```bash
go test ./internal/netwatch/... -v
```
Expected: FAIL — `Watch` exists in the stub but the test file is new; or it'll just compile-pass but the actual netwatch_linux.go we want doesn't exist yet. (If the stub still resolves, the dummy-iface test will fire no events — also a fail. Either way: not green.)

- [ ] **Step 3: Delete the old stub and create the real watcher**

Remove `internal/netwatch/netwatch_stub.go` (it had `//go:build !windows` — its replacement gets `//go:build linux`, so non-Linux Unix targets are no longer covered, which is fine because we only support Linux + Windows).

Create `internal/netwatch/netwatch_linux.go`:

```go
//go:build linux

package netwatch

import (
	"context"
	"fmt"

	"golang.org/x/sys/unix"
)

// Watch subscribes to AF_NETLINK / NETLINK_ROUTE for link, address, and route
// changes. Each notification fires a non-blocking send on the returned
// channel (buffer of 1 — duplicate events coalesce). The channel closes when
// ctx is cancelled. Service-side debouncing handles event bursts.
func Watch(ctx context.Context) (<-chan struct{}, error) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return nil, fmt.Errorf("netlink socket: %w", err)
	}

	const groups = unix.RTMGRP_LINK |
		unix.RTMGRP_IPV4_IFADDR | unix.RTMGRP_IPV6_IFADDR |
		unix.RTMGRP_IPV4_ROUTE | unix.RTMGRP_IPV6_ROUTE

	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: groups}); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("netlink bind: %w", err)
	}

	events := make(chan struct{}, 1)

	go func() {
		buf := make([]byte, 8192)
		for {
			n, _, err := unix.Recvfrom(fd, buf, 0)
			if err != nil || n <= 0 {
				// ctx-cancel side closed the socket; exit cleanly.
				return
			}
			select {
			case events <- struct{}{}:
			default:
				// previous event still pending — coalesce
			}
		}
	}()

	go func() {
		<-ctx.Done()
		_ = unix.Close(fd)
		close(events)
	}()

	return events, nil
}
```

- [ ] **Step 4: Run the test — expect pass when run as root**

```bash
sudo go test ./internal/netwatch/... -v
```
Expected: PASS for both tests. As non-root, `TestWatch_FiresOnInterfaceChange` skips.

- [ ] **Step 5: Build + vet on both platforms**

```bash
go build ./... && GOOS=windows go build ./... && go vet ./... && GOOS=windows go vet ./...
```
Expected: all pass. The Linux-only test file with `//go:build linux` is invisible to the Windows build.

- [ ] **Step 6: Commit (optional)**

```bash
git add internal/netwatch/
git commit -m "Add real netlink-based IP-change watcher for Linux"
```

---

## Task 5: Move setup token storage and post-install message behind platform helpers

**Why:** prepare the call sites in `setup.go` so the next task (real Linux secret backend) only changes one Linux-tagged file. Also splits the NSSM-vs-systemd post-install message.

At this point, Linux still uses the old `secret.ProtectBase64` stub (which returns an error). That's intentional — Linux setup doesn't work yet, but the codebase compiles and Windows behavior is unchanged. Task 8 swaps Linux to the real systemd-creds backend.

**Files:**
- Create: `internal/setup/secretstore_windows.go`
- Create: `internal/setup/secretstore_linux.go`
- Create: `internal/setup/postinstall_windows.go`
- Create: `internal/setup/postinstall_linux.go`
- Modify: `internal/setup/setup.go` (replace inline calls with helper calls)

- [ ] **Step 1: Create `internal/setup/secretstore_windows.go`**

```go
//go:build windows

package setup

import (
	"fmt"

	"github.com/vazcooo1/ddns_script/internal/config"
	"github.com/vazcooo1/ddns_script/internal/secret"
)

// storeToken encrypts plaintext via DPAPI and embeds the base64 blob in cfg.
func storeToken(cfg *config.Config, plaintext string) error {
	blob, err := secret.ProtectBase64(plaintext)
	if err != nil {
		return fmt.Errorf("encrypt token with DPAPI: %w", err)
	}
	cfg.Cloudflare.APITokenSecret = blob
	return nil
}
```

- [ ] **Step 2: Create `internal/setup/secretstore_linux.go` (transitional — uses old stub)**

```go
//go:build linux

package setup

import (
	"fmt"

	"github.com/vazcooo1/ddns_script/internal/config"
	"github.com/vazcooo1/ddns_script/internal/secret"
)

// storeToken on Linux currently goes through the legacy stub. Task 8 replaces
// the body with a call to secret.Protect(plaintext, config.CredentialPath()).
func storeToken(cfg *config.Config, plaintext string) error {
	blob, err := secret.ProtectBase64(plaintext)
	if err != nil {
		return fmt.Errorf("encrypt token: %w", err)
	}
	cfg.Cloudflare.APITokenSecret = blob
	return nil
}
```

- [ ] **Step 3: Create `internal/setup/postinstall_windows.go`**

Move the existing `printNSSMInstructions` body here, renamed:

```go
//go:build windows

package setup

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/vazcooo1/ddns_script/internal/config"
)

func printPostInstall() {
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	data := config.DataDir()

	fmt.Println()
	fmt.Println("Next steps — install as a Windows service via NSSM (run in an ELEVATED shell):")
	fmt.Println()
	fmt.Printf(`  nssm install DDNSService "%s" run`+"\n", exe)
	fmt.Printf(`  nssm set DDNSService AppDirectory "%s"`+"\n", dir)
	fmt.Printf(`  nssm set DDNSService AppStdout    "%s\logs\stdout.log"`+"\n", data)
	fmt.Printf(`  nssm set DDNSService AppStderr    "%s\logs\stderr.log"`+"\n", data)
	fmt.Println(`  nssm set DDNSService Start         SERVICE_AUTO_START`)
	fmt.Println(`  nssm set DDNSService AppExit       Default Restart`)
	fmt.Println(`  nssm set DDNSService AppRestartDelay 5000`)
	fmt.Println(`  nssm start DDNSService`)
	fmt.Println()
	fmt.Println(`Or run (elevated shell, from the install root): .\scripts\install-service.ps1`)
}
```

- [ ] **Step 4: Create `internal/setup/postinstall_linux.go`**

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

- [ ] **Step 5: Modify `internal/setup/setup.go`**

Delete the existing `printNSSMInstructions` function entirely (it lives in `postinstall_windows.go` now, renamed).

Find and replace the token-storage block in `Run()`:

```go
// Before:
blob, err := secret.ProtectBase64(token)
if err != nil {
    return fmt.Errorf("encrypt token with DPAPI: %w", err)
}
// ...
cfg.Cloudflare.APITokenSecret = blob

// After:
if err := storeToken(&cfg, token); err != nil {
    return fmt.Errorf("store token: %w", err)
}
```

(Note: `cfg.Cloudflare.APITokenSecret = blob` and the line declaring `blob` both go away; the rest of the assignments to `cfg.Cloudflare.*` stay.)

Replace the `printNSSMInstructions()` call at the bottom of `Run()` with `printPostInstall()`.

Remove the now-unused `secret` import from `setup.go` if no other call to it remains. (Check with `goimports` or by hand.)

- [ ] **Step 6: Build + vet on both platforms**

```bash
go build ./... && GOOS=windows go build ./... && go vet ./... && GOOS=windows go vet ./... && go test ./...
```
Expected: all pass.

- [ ] **Step 7: Commit (optional)**

```bash
git add internal/setup/
git commit -m "Move setup token-store and post-install message behind platform helpers"
```

---

## Task 6: Move service token loading behind platform helper

**Why:** mirror image of Task 5 on the read side. Prepares for Task 8 swap.

**Files:**
- Create: `internal/service/tokenload_windows.go`
- Create: `internal/service/tokenload_linux.go`
- Modify: `internal/service/service.go` (`New` reads via helper)

- [ ] **Step 1: Create `internal/service/tokenload_windows.go`**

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

- [ ] **Step 2: Create `internal/service/tokenload_linux.go` (transitional)**

```go
//go:build linux

package service

import (
	"github.com/vazcooo1/ddns_script/internal/config"
	"github.com/vazcooo1/ddns_script/internal/secret"
)

// loadToken on Linux currently goes through the legacy stub. Task 8 replaces
// the body with secret.LoadToken(config.CredentialPath()).
func loadToken(cfg *config.Config) (string, error) {
	return secret.UnprotectBase64(cfg.Cloudflare.APITokenSecret)
}
```

- [ ] **Step 3: Modify `internal/service/service.go`**

In `New`, replace:

```go
token, err := secret.UnprotectBase64(cfg.Cloudflare.APITokenSecret)
if err != nil {
    return nil, fmt.Errorf("decrypt token (config may have been moved to a different machine): %w", err)
}
```

with:

```go
token, err := loadToken(cfg)
if err != nil {
    return nil, fmt.Errorf("decrypt token: %w", err)
}
```

Remove the `secret` import from `service.go` if no other call remains.

- [ ] **Step 4: Build + vet on both platforms**

```bash
go build ./... && GOOS=windows go build ./... && go vet ./... && GOOS=windows go vet ./... && go test ./...
```
Expected: all pass.

- [ ] **Step 5: Commit (optional)**

```bash
git add internal/service/
git commit -m "Move service token loading behind platform helper"
```

---

## Task 7: Extract `service.DeleteRecords` and refactor `cmdDeleteRecords`

**Why:** `cmd/ddns-service/main.go` still calls `secret.UnprotectBase64` directly inside `cmdDeleteRecords`. Moving the deletion logic into a method on `service` (which uses `loadToken`) removes the last cross-platform direct reference to `secret.UnprotectBase64`.

**Files:**
- Modify: `internal/service/service.go` (add method `DeleteRecords`)
- Modify: `cmd/ddns-service/main.go` (`cmdDeleteRecords` shrinks)

- [ ] **Step 1: Add `DeleteRecords` to `internal/service/service.go`**

Append (or place near `Test`):

```go
// DeleteRecords deletes the A and/or AAAA records currently referenced in cfg
// (whichever have non-empty IDs), then clears those IDs from cfg and writes
// cfg back to disk via configSave (typically config.Save).
//
// Caller is responsible for any user confirmation; this method is non-interactive.
func (s *Service) DeleteRecords(ctx context.Context, configPath string, configSave func(string, *config.Config) error) error {
	haveV4 := s.cfg.Cloudflare.RecordIDv4 != ""
	haveV6 := s.cfg.Cloudflare.RecordIDv6 != ""
	if !haveV4 && !haveV6 {
		return nil
	}
	if haveV4 {
		if err := s.cf.DeleteRecord(ctx, s.cfg.Cloudflare.ZoneID, s.cfg.Cloudflare.RecordIDv4); err != nil {
			return fmt.Errorf("delete A: %w", err)
		}
		s.logger.Info("A record deleted", "id", s.cfg.Cloudflare.RecordIDv4)
		s.cfg.Cloudflare.RecordIDv4 = ""
	}
	if haveV6 {
		if err := s.cf.DeleteRecord(ctx, s.cfg.Cloudflare.ZoneID, s.cfg.Cloudflare.RecordIDv6); err != nil {
			return fmt.Errorf("delete AAAA: %w", err)
		}
		s.logger.Info("AAAA record deleted", "id", s.cfg.Cloudflare.RecordIDv6)
		s.cfg.Cloudflare.RecordIDv6 = ""
	}
	if err := configSave(configPath, s.cfg); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	return nil
}
```

(`configSave` is passed in to keep `service` from importing back into `config` — but `service` already imports `config`, so this is mostly cosmetic. Acceptable to call `config.Save` directly inside the method instead — pick one and use it consistently. Recommendation: call `config.Save` directly; drop the `configSave` parameter.)

If you take the recommendation, the signature becomes:
```go
func (s *Service) DeleteRecords(ctx context.Context, configPath string) error {
    // ... same body ...
    if err := config.Save(configPath, s.cfg); err != nil {
```

- [ ] **Step 2: Refactor `cmd/ddns-service/main.go` `cmdDeleteRecords`**

Replace the existing function body. The new version:
1. Loads config.
2. Prints the about-to-delete summary and prompts (UI).
3. Constructs the service via `service.New(cfg, logger)` (which now uses `loadToken` internally).
4. Calls `svc.DeleteRecords(ctx, *cfgPath)`.
5. Prints success.

```go
func cmdDeleteRecords(args []string) error {
	fs := flag.NewFlagSet("delete-records", flag.ExitOnError)
	cfgPath := addConfigFlag(fs)
	force := fs.Bool("yes", false, "skip confirmation prompt")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}

	haveV4 := cfg.Cloudflare.RecordIDv4 != ""
	haveV6 := cfg.Cloudflare.RecordIDv6 != ""
	if !haveV4 && !haveV6 {
		fmt.Println("No record IDs in config — nothing to delete.")
		return nil
	}

	fmt.Printf("About to DELETE from Cloudflare zone %q:\n", cfg.Cloudflare.Zone)
	if haveV4 {
		fmt.Printf("  A    %s (id=%s)\n", cfg.Cloudflare.Record, cfg.Cloudflare.RecordIDv4)
	}
	if haveV6 {
		fmt.Printf("  AAAA %s (id=%s)\n", cfg.Cloudflare.Record, cfg.Cloudflare.RecordIDv6)
	}

	if !*force {
		in := bufio.NewReader(os.Stdin)
		fmt.Print("Proceed? [y/N]: ")
		line, _ := in.ReadString('\n')
		resp := strings.ToLower(strings.TrimSpace(line))
		if resp != "y" && resp != "yes" {
			return fmt.Errorf("aborted")
		}
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	svc, err := service.New(cfg, logger)
	if err != nil {
		return err
	}

	ctx, cancel := signalContext()
	defer cancel()

	if err := svc.DeleteRecords(ctx, *cfgPath); err != nil {
		return err
	}
	fmt.Println()
	fmt.Println("Record IDs cleared from config. Re-run `setup` to point at a different FQDN.")
	return nil
}
```

Remove unused imports from `main.go` — likely `cloudflare` and `secret` (if `cmdDeleteRecords` was their only consumer in this file).

- [ ] **Step 3: Build + vet on both platforms**

```bash
go build ./... && GOOS=windows go build ./... && go vet ./... && GOOS=windows go vet ./... && go test ./...
```
Expected: all pass.

- [ ] **Step 4: Verify there are no remaining direct callers of `secret.ProtectBase64` or `secret.UnprotectBase64` outside the platform-tagged setup/service files**

```bash
grep -rn 'secret\.\(ProtectBase64\|UnprotectBase64\)' --include='*.go' .
```
Expected: hits only in `internal/setup/secretstore_windows.go`, `internal/setup/secretstore_linux.go`, `internal/service/tokenload_windows.go`, `internal/service/tokenload_linux.go`. No hits in `setup.go`, `service.go`, or `main.go`.

- [ ] **Step 5: Commit (optional)**

```bash
git add internal/service/ cmd/ddns-service/main.go
git commit -m "Extract service.DeleteRecords; main.go no longer touches secret directly"
```

---

## Task 8: Replace dpapi stub with real Linux systemd-creds backend (the cutover)

**Why:** every cross-platform call site now goes through `secretstore_*.go` / `tokenload_*.go`. We can swap the secret package's Linux side from "stub" to "real" by editing only those two helpers + the `secret` package itself.

**Files:**
- Delete: `internal/secret/dpapi_stub.go`
- Modify: `internal/secret/secret.go` — add `//go:build windows`
- Create: `internal/secret/secret_linux.go`
- Create: `internal/secret/secret_linux_test.go`
- Modify: `internal/setup/secretstore_linux.go` (call new API)
- Modify: `internal/service/tokenload_linux.go` (call new API)

- [ ] **Step 1: Write a failing round-trip test**

Create `internal/secret/secret_linux_test.go`:

```go
//go:build linux

package secret

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestProtectAndLoadToken_Roundtrip(t *testing.T) {
	if _, err := exec.LookPath("systemd-creds"); err != nil {
		t.Skip("systemd-creds not in PATH")
	}
	if os.Geteuid() != 0 {
		t.Skip("requires root for systemd-creds (host key access)")
	}

	dir := t.TempDir()
	credPath := filepath.Join(dir, "test.cred")
	const want = "cf_test_token_abc123"

	if err := Protect([]byte(want), credPath); err != nil {
		t.Fatalf("Protect: %v", err)
	}
	info, err := os.Stat(credPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("credential file is empty")
	}

	got, err := LoadToken(credPath)
	if err != nil {
		t.Fatalf("LoadToken: %v", err)
	}
	if got != want {
		t.Errorf("roundtrip mismatch: got %q want %q", got, want)
	}
}

func TestLoadToken_FromCredentialsDirectory(t *testing.T) {
	dir := t.TempDir()
	credName := "cf_token"
	if err := os.WriteFile(filepath.Join(dir, credName), []byte("from-systemd"), 0o400); err != nil {
		t.Fatalf("setup tempfile: %v", err)
	}
	t.Setenv("CREDENTIALS_DIRECTORY", dir)

	got, err := LoadToken("/nonexistent/cf_token.cred")
	if err != nil {
		t.Fatalf("LoadToken: %v", err)
	}
	if got != "from-systemd" {
		t.Errorf("expected systemd-cred read, got %q", got)
	}
}
```

(The second test exercises the `$CREDENTIALS_DIRECTORY` branch without needing systemd to be running — we just set the env var ourselves.)

- [ ] **Step 2: Run the test — expect compile failure**

```bash
go test ./internal/secret/... -v
```
Expected: FAIL — `Protect(plaintext, credPath)` and `LoadToken(credPath)` don't exist. The existing `dpapi_stub.go` has a different `Protect` signature.

- [ ] **Step 3: Add `//go:build windows` to `internal/secret/secret.go`**

Prepend the build tag to the file:

```go
//go:build windows

package secret
// ... rest unchanged
```

- [ ] **Step 4: Delete `internal/secret/dpapi_stub.go`**

```bash
rm internal/secret/dpapi_stub.go
```

- [ ] **Step 5: Create `internal/secret/secret_linux.go`**

```go
//go:build linux

package secret

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Protect encrypts plaintext into a systemd-creds credential file at credPath.
// Caller must be root (systemd-creds needs access to the host key under
// /var/lib/systemd/credential.secret). Writes atomically: tmpfile + rename.
//
// Implementation: pipes plaintext into
//   systemd-creds encrypt --name=<basename> - <credPath>
// where basename is derived from credPath ("cf_token.cred" → "cf_token") so
// it matches the unit's LoadCredentialEncrypted=cf_token:... reference.
func Protect(plaintext []byte, credPath string) error {
	if err := os.MkdirAll(filepath.Dir(credPath), 0o750); err != nil {
		return fmt.Errorf("mkdir credential dir: %w", err)
	}

	name := filepath.Base(credPath)
	for _, ext := range []string{".cred", ".credential"} {
		if len(name) > len(ext) && name[len(name)-len(ext):] == ext {
			name = name[:len(name)-len(ext)]
			break
		}
	}

	tmp := credPath + ".tmp"
	cmd := exec.Command("systemd-creds", "encrypt", "--name="+name, "-", tmp)
	cmd.Stdin = bytes.NewReader(plaintext)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("systemd-creds encrypt: %w (%s)", err, stderr.String())
	}

	if err := os.Chmod(tmp, 0o640); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("chmod credential: %w", err)
	}
	if err := os.Rename(tmp, credPath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename credential: %w", err)
	}
	return nil
}

// LoadToken returns the decrypted token using the cheapest available path:
//
//  1. If $CREDENTIALS_DIRECTORY is set (the service is running under a
//     systemd unit with LoadCredentialEncrypted=cf_token:...), read directly
//     from $CREDENTIALS_DIRECTORY/cf_token. Already plaintext on tmpfs.
//  2. Otherwise (CLI invocation: check-now / test / delete-records), shell
//     out to `systemd-creds decrypt <credPath> -`. Requires root.
func LoadToken(credPath string) (string, error) {
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" {
		data, err := os.ReadFile(filepath.Join(dir, "cf_token"))
		if err != nil {
			return "", fmt.Errorf("read $CREDENTIALS_DIRECTORY/cf_token: %w", err)
		}
		return string(data), nil
	}

	cmd := exec.Command("systemd-creds", "decrypt", credPath, "-")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("systemd-creds decrypt: %w (%s)", err, stderr.String())
	}
	return stdout.String(), nil
}
```

- [ ] **Step 6: Update `internal/setup/secretstore_linux.go`**

Replace the body to call the new API:

```go
//go:build linux

package setup

import (
	"fmt"
	"os"

	"github.com/vazcooo1/ddns_script/internal/config"
	"github.com/vazcooo1/ddns_script/internal/secret"
)

func storeToken(cfg *config.Config, plaintext string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("setup must be run as root (sudo) on Linux to write the systemd credential")
	}
	if err := secret.Protect([]byte(plaintext), config.CredentialPath()); err != nil {
		return fmt.Errorf("encrypt token via systemd-creds: %w", err)
	}
	cfg.Cloudflare.APITokenSecret = ""
	return nil
}
```

- [ ] **Step 7: Update `internal/service/tokenload_linux.go`**

```go
//go:build linux

package service

import (
	"github.com/vazcooo1/ddns_script/internal/config"
	"github.com/vazcooo1/ddns_script/internal/secret"
)

func loadToken(_ *config.Config) (string, error) {
	return secret.LoadToken(config.CredentialPath())
}
```

- [ ] **Step 8: Run the new tests**

```bash
go test ./internal/secret/... -v
```
Expected: `TestLoadToken_FromCredentialsDirectory` PASSes. `TestProtectAndLoadToken_Roundtrip` PASSes if you ran with `sudo` AND `systemd-creds` is installed; otherwise SKIPs.

```bash
sudo -E env "PATH=$PATH" go test ./internal/secret/... -v -run TestProtectAndLoadToken_Roundtrip
```
Expected: PASS (this is the real round-trip test).

- [ ] **Step 9: Build + vet on both platforms, full test suite**

```bash
go build ./... && GOOS=windows go build ./... && go vet ./... && GOOS=windows go vet ./... && go test ./...
```
Expected: all pass.

- [ ] **Step 10: Commit (optional)**

```bash
git add internal/secret/ internal/setup/secretstore_linux.go internal/service/tokenload_linux.go
git commit -m "Implement Linux secret backend via systemd-creds; remove DPAPI stub"
```

---

## Task 9: systemd unit template

**Files:**
- Create: `scripts/ddns-service.service.tmpl`

- [ ] **Step 1: Create the unit file**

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

- [ ] **Step 2: Validate locally (does not require service to be installed)**

```bash
systemd-analyze verify /home/basque/OneDrive/GitHub/ddns_script/scripts/ddns-service.service.tmpl
```
Expected: no errors. Warnings about the binary not existing yet are acceptable; pure-syntax errors are not.

- [ ] **Step 3: Commit (optional)**

```bash
git add scripts/ddns-service.service.tmpl
git commit -m "Add systemd unit template"
```

---

## Task 10: install.sh

**Files:**
- Create: `scripts/install.sh` (executable)

- [ ] **Step 1: Create the script**

```bash
#!/usr/bin/env bash
# install.sh — build and install ddns-service as a systemd service.
# Idempotent: re-running upgrades the binary and unit; preserves config/state.
set -euo pipefail

[[ $EUID -eq 0 ]] || { echo "install.sh must be run as root (sudo $0)" >&2; exit 1; }

REPO="$(cd "$(dirname "$0")/.." && pwd)"

# --- preflight ---------------------------------------------------------------
need() { command -v "$1" >/dev/null || { echo "missing: $1" >&2; exit 1; }; }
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
```

- [ ] **Step 2: Make it executable**

```bash
chmod +x /home/basque/OneDrive/GitHub/ddns_script/scripts/install.sh
```

- [ ] **Step 3: Lint with shellcheck if available (optional but recommended)**

```bash
command -v shellcheck >/dev/null && shellcheck /home/basque/OneDrive/GitHub/ddns_script/scripts/install.sh || echo "shellcheck not installed, skipping"
```
Expected: clean (or shellcheck not installed).

- [ ] **Step 4: Smoke-test the script's preflight (without committing to a full install)**

Run as a non-root user — should fail at the first check:
```bash
/home/basque/OneDrive/GitHub/ddns_script/scripts/install.sh 2>&1 | head -3
```
Expected: `install.sh must be run as root (sudo …)` and exit code 1.

(Don't run as sudo yet; that's covered in Task 14 manual verification.)

- [ ] **Step 5: Commit (optional)**

```bash
git add scripts/install.sh
git commit -m "Add install.sh"
```

---

## Task 11: uninstall.sh

**Files:**
- Create: `scripts/uninstall.sh` (executable)

- [ ] **Step 1: Create the script**

```bash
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
```

- [ ] **Step 2: Make it executable**

```bash
chmod +x /home/basque/OneDrive/GitHub/ddns_script/scripts/uninstall.sh
```

- [ ] **Step 3: Smoke-test the root check**

```bash
/home/basque/OneDrive/GitHub/ddns_script/scripts/uninstall.sh 2>&1 | head -3
```
Expected: `uninstall.sh must be run as root (sudo …)` and exit code 1.

- [ ] **Step 4: Commit (optional)**

```bash
git add scripts/uninstall.sh
git commit -m "Add uninstall.sh"
```

---

## Task 12: Linux example config and README updates

**Files:**
- Create: `config.example.linux.yaml`
- Modify: `README.md` (add Linux section)
- Modify: `config.example.yaml` (clarify it's the Windows example)

- [ ] **Step 1: Create `config.example.linux.yaml`**

```yaml
# ddns-service — example config (Linux / systemd)
# The real config is written by `sudo ddns-service setup` to
# /etc/ddns-service/config.yaml. This file is only a reference.
#
# Note: api_token_secret is intentionally empty on Linux.
# The actual encrypted token lives at /etc/ddns-service/credentials/cf_token.cred
# (managed by systemd-creds; loaded into the service via LoadCredentialEncrypted=).

cloudflare:
  zone: example.com
  zone_id: ""               # filled in by `setup`
  record: home.example.com
  record_id_v4: ""          # filled in by `setup`
  record_id_v6: ""          # filled in by `setup` (empty if IPv6 disabled)
  api_token_secret: ""      # always empty on Linux; credential is on disk
  proxied: false
  ttl: 300

ip:
  enable_ipv4: true
  enable_ipv6: true
  providers_v4:
    - https://api.ipify.org
    - https://ipv4.icanhazip.com
    - https://1.1.1.1/cdn-cgi/trace
  providers_v6:
    - https://api6.ipify.org
    - https://ipv6.icanhazip.com

service:
  poll_interval: 5m
  netchange_debounce: 15s
  http_timeout: 10s
  retry_attempts: 3
  retry_base_delay: 2s

logging:
  path: /var/log/ddns-service/ddns.log
  max_size_mb: 10
  max_backups: 5
  max_age_days: 30
  level: info               # debug | info | warn | error

state:
  path: /var/lib/ddns-service/state.json
```

- [ ] **Step 2: Update the header of `config.example.yaml` to clarify scope**

Read the file, then change the top comment:

```yaml
# Before:
# ddns-service — example config
# The real config is written by `ddns-service setup` to
# %ProgramData%\ddns-service\config.yaml. This file is only a reference.

# After:
# ddns-service — example config (Windows / NSSM)
# The real config is written by `ddns-service setup` to
# %ProgramData%\ddns-service\config.yaml. This file is only a reference.
# For Linux see config.example.linux.yaml.
```

- [ ] **Step 3: Add a Linux section to `README.md`**

Read the file. After the "Uninstall" section (Windows), insert a new top-level section. Suggested text — adapt to the existing tone:

```markdown
## Linux (systemd)

Tested on Pop!_OS 22.04+ / Ubuntu 22.04+. Requires Go ≥ 1.26 and systemd ≥ 250.

### Install

```bash
git clone https://github.com/vazcooo1/ddns_script
cd ddns_script
sudo ./scripts/install.sh
```

This builds a static binary, creates a system user `ddns`, lays out
`/etc/ddns-service/`, `/var/lib/ddns-service/`, and `/var/log/ddns-service/`
with appropriate ownership, installs the binary to `/usr/local/bin/ddns-service`,
and drops the systemd unit at `/etc/systemd/system/ddns-service.service`.

### Configure

```bash
sudo ddns-service setup
sudo systemctl enable --now ddns-service
sudo systemctl status ddns-service
sudo journalctl -u ddns-service -f
```

`setup` requires root because it shells out to `systemd-creds encrypt` to
write the encrypted Cloudflare API token at
`/etc/ddns-service/credentials/cf_token.cred`. The systemd unit decrypts it
at start time via `LoadCredentialEncrypted=` — the running service receives
the token on a tmpfs file readable only by the `ddns` user. The token is
never on disk in plaintext; it is bound to this host (TPM2 if available,
else a host key under `/var/lib/systemd/`).

### Verify / debug

```bash
sudo ddns-service test          # dry-run
sudo ddns-service check-now     # one-shot update
```

### Upgrade

```bash
git pull && sudo ./scripts/install.sh
sudo systemctl restart ddns-service
```

Config, credentials, and state are preserved.

### Uninstall

```bash
sudo ./scripts/uninstall.sh             # keeps config / credentials / state
sudo ./scripts/uninstall.sh --purge     # wipes everything including the ddns user
```

### Security notes (Linux)

- Token at-rest: encrypted by `systemd-creds`. Bound to this machine. Cloning
  the disk to another host invalidates the credential — re-run `setup`.
- Token at-runtime: decrypted into a tmpfs file under the unit's
  `$CREDENTIALS_DIRECTORY`, mode 0400, owner `ddns`. Not visible in `/proc`.
- Service runs as the unprivileged `ddns` user with `ProtectSystem=strict`,
  `NoNewPrivileges=yes`, `MemoryDenyWriteExecute=yes`, and a restricted
  `RestrictAddressFamilies=` set.
```

- [ ] **Step 4: Build + test (no code changed; just sanity check)**

```bash
go build ./... && GOOS=windows go build ./... && go test ./...
```
Expected: all pass.

- [ ] **Step 5: Commit (optional)**

```bash
git add config.example.linux.yaml config.example.yaml README.md
git commit -m "Document Linux install workflow"
```

---

## Task 13: Cleanup

**Files:**
- Delete: `ddns-service.exe` (already in `.gitignore`, but the file is still in the working tree)
- Modify: `cmd/ddns-service/main.go` (any platform-specific text in the usage banner)

- [ ] **Step 1: Remove the checked-in Windows binary from the working tree**

```bash
ls -la /home/basque/OneDrive/GitHub/ddns_script/ddns-service.exe 2>/dev/null && \
    rm /home/basque/OneDrive/GitHub/ddns_script/ddns-service.exe || \
    echo "already gone"
```

- [ ] **Step 2: Audit `cmd/ddns-service/main.go` usage strings for Windows-specific phrasing**

```bash
grep -n -i 'nssm\|windows\|powershell\|programdata' cmd/ddns-service/main.go
```
Expected: no matches in user-facing strings. (Currently `printUsage` says "Service mode (invoked by NSSM)" — change to "Service mode (invoked by NSSM on Windows / systemd on Linux)".)

Apply the suggested edit:

```go
// Before:
fmt.Fprintln(os.Stderr, "  run             Service mode (invoked by NSSM)")

// After:
fmt.Fprintln(os.Stderr, "  run             Service mode (invoked by the service manager: NSSM on Windows, systemd on Linux)")
```

- [ ] **Step 3: Final cross-platform sanity sweep**

```bash
go build ./... && GOOS=windows go build ./... && go vet ./... && GOOS=windows go vet ./... && go test ./...
```
Expected: all pass.

- [ ] **Step 4: Manual install verification (Linux host only)**

This is the real-world acceptance test for the Linux side. Run on a clean (or test) machine — be aware it will create a system user, write to `/etc/`, `/var/lib/`, `/var/log/`, and create a systemd unit:

```bash
cd /home/basque/OneDrive/GitHub/ddns_script
sudo ./scripts/install.sh
sudo ddns-service setup     # walk through the wizard with a real Cloudflare token
sudo ddns-service test      # dry-run; should print current IPs and CF records
sudo systemctl enable --now ddns-service
sudo systemctl status ddns-service
sudo journalctl -u ddns-service -n 50
```

Expected: service active (running), log shows `cloudflare token verified`, and after a few minutes log shows `no change` ticks. Force a check via `sudo ddns-service check-now`.

If anything fails, the journal output is the primary diagnostic. Common failures:
- `systemd-creds: file too small`: the credential file is 0 bytes; re-run `setup`.
- `LoadCredentialEncrypted: Permission denied`: credential file ownership wrong; check `ls -la /etc/ddns-service/credentials/`.
- Service immediately exits with `decrypt token`: `LoadCredentialEncrypted=` in the unit doesn't match the credential `--name=` used at encrypt time. Both must be `cf_token`.

- [ ] **Step 5: Commit (optional)**

```bash
git add -u cmd/ddns-service/main.go
git rm --cached ddns-service.exe 2>/dev/null || true
git commit -m "Cleanup: drop checked-in Windows binary, neutralize usage text"
```

---

## Self-review (post-write)

Performed inline. Findings + fixes:

1. **Spec coverage** — every `Files:` entry in spec §4.1 is created in some task; every `Files removed` (§4.2) is deleted; every `Files edited` (§4.3) is touched. Validated by walking each spec list and pointing at the task: paths → T2; validate split → T3; netwatch → T4; secretstore + postinstall → T5; tokenload → T6; DeleteRecords extraction → T7; secret_linux + cleanup of stub + secret.go build tag → T8; unit → T9; install.sh → T10; uninstall.sh → T11; example.linux.yaml + README → T12; .exe removal + main.go usage → T13.

2. **Type consistency** — `loadToken(cfg *config.Config) (string, error)` and `storeToken(cfg *config.Config, plaintext string) error` are used identically in T5/T6 and T8. `secret.Protect([]byte, string) error` and `secret.LoadToken(string) (string, error)` are used identically in T8. `Service.DeleteRecords(ctx, configPath)` signature is consistent in T7.

3. **Placeholder scan** — no TBDs, no "implement later", no "similar to Task X". Each step has the actual code or actual command. `service.DeleteRecords` deliberately has two presented variants (with/without `configSave` parameter); the recommendation pins the choice — clarified inline that the recommendation is the intended path and the alternative is informational only.

4. **Ambiguity** — Task 8 step 5 derives the credential `--name` from the file basename by stripping `.cred`/`.credential` suffixes. Spec uses `cf_token.cred` → name `cf_token` → matches `LoadCredentialEncrypted=cf_token:...` in the unit. Confirmed consistent.

5. **Build-discipline check** — every code task ends in a "build + vet on both platforms" step. Linux-only test files have `//go:build linux`. Windows-only test files have `//go:build windows`. Verified.

No remaining issues. Ready for execution.
