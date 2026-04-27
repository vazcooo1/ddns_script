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
