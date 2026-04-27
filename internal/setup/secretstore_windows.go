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
