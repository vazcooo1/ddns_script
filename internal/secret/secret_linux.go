//go:build linux

package secret

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// credName derives the systemd-creds credential name from a credPath:
// strips a trailing ".cred" or ".credential" suffix from the basename.
// "cf_token.cred" → "cf_token". This name is used both at encrypt time
// (--name= argument) and at service-mode decrypt time (filename inside
// $CREDENTIALS_DIRECTORY).
func credName(credPath string) string {
	name := filepath.Base(credPath)
	for _, ext := range []string{".cred", ".credential"} {
		if strings.HasSuffix(name, ext) {
			return strings.TrimSuffix(name, ext)
		}
	}
	return name
}

// Protect encrypts plaintext into a systemd-creds credential file at credPath.
// Caller must be root (systemd-creds needs the host key under
// /var/lib/systemd/credential.secret). Writes atomically: tmpfile + rename.
//
// The credential's --name= is derived from credPath's basename: trailing
// ".cred" or ".credential" suffix is stripped (so "cf_token.cred" → "cf_token").
// This name must match what the unit's LoadCredentialEncrypted=NAME:PATH uses.
func Protect(plaintext []byte, credPath string) error {
	if err := os.MkdirAll(filepath.Dir(credPath), 0o750); err != nil {
		return fmt.Errorf("mkdir credential dir: %w", err)
	}

	name := credName(credPath)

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
//     systemd unit with LoadCredentialEncrypted=NAME:...), read directly
//     from $CREDENTIALS_DIRECTORY/<credName(credPath)>. Already plaintext on tmpfs.
//  2. Otherwise (CLI invocation: check-now / test / delete-records), shell
//     out to `systemd-creds decrypt <credPath> -`. Requires root.
func LoadToken(credPath string) (string, error) {
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" {
		name := credName(credPath)
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", fmt.Errorf("read $CREDENTIALS_DIRECTORY/%s: %w", name, err)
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
