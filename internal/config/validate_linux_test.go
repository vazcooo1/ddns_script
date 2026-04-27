//go:build linux

package config

import (
	"strings"
	"testing"
)

func TestValidateTokenPresence_Linux_FileMissing(t *testing.T) {
	// CredentialPath() points at /etc/ddns-service/credentials/cf_token.cred which
	// won't exist in a plain test environment. Helper should report it.
	c := &Config{}
	if err := validateTokenPresence(c); err == nil {
		t.Fatal("expected error when credential file missing, got nil")
	}
}

// TestValidateRequiresKeyFields_Linux covers the field checks in Validate() that
// run before validateTokenPresence. The happy-path cannot be exercised in a
// plain unit-test environment because it requires the credential file to exist
// at CredentialPath(); only the pre-token error paths are verified here.
func TestValidateRequiresKeyFields_Linux(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{
			name:    "empty zone",
			mutate:  func(c *Config) {},
			wantErr: "cloudflare.zone is required",
		},
		{
			name:    "missing zone_id",
			mutate:  func(c *Config) { c.Cloudflare.Zone = "example.com" },
			wantErr: "cloudflare.zone_id is empty",
		},
		{
			name: "missing record",
			mutate: func(c *Config) {
				c.Cloudflare.Zone = "example.com"
				c.Cloudflare.ZoneID = "z"
			},
			wantErr: "cloudflare.record is required",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := Defaults()
			tc.mutate(&c)
			err := c.Validate()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

