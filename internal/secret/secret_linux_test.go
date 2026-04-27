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
	// Use a non-default name so the test actually verifies the derivation
	// in LoadToken (not the coincidence that the default and the literal match).
	credPath := "/nonexistent/my_token.cred"
	const want = "from-systemd"
	if err := os.WriteFile(filepath.Join(dir, "my_token"), []byte(want), 0o400); err != nil {
		t.Fatalf("setup tempfile: %v", err)
	}
	t.Setenv("CREDENTIALS_DIRECTORY", dir)

	got, err := LoadToken(credPath)
	if err != nil {
		t.Fatalf("LoadToken: %v", err)
	}
	if got != want {
		t.Errorf("expected systemd-cred read, got %q", got)
	}
}
