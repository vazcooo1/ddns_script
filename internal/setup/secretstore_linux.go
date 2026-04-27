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
