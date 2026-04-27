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
