//go:build windows

package config

import "testing"

func TestValidateRequiresKeyFields(t *testing.T) {
	c := Defaults()
	if err := c.Validate(); err == nil {
		t.Error("expected error for empty zone/record/token")
	}

	c.Cloudflare.Zone = "example.com"
	c.Cloudflare.ZoneID = "z"
	c.Cloudflare.Record = "home.example.com"
	c.Cloudflare.APITokenSecret = "blob"
	c.Cloudflare.RecordIDv4 = "r4"
	c.Cloudflare.RecordIDv6 = "r6"
	if err := c.Validate(); err != nil {
		t.Errorf("unexpected validation error: %v", err)
	}
}
