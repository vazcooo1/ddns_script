package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDefaultsHasUsableValues(t *testing.T) {
	c := Defaults()
	if c.Service.PollInterval.D() != 5*time.Minute {
		t.Errorf("poll_interval = %v, want 5m", c.Service.PollInterval.D())
	}
	if c.Service.NetchangeDebounce.D() != 15*time.Second {
		t.Errorf("netchange_debounce = %v, want 15s", c.Service.NetchangeDebounce.D())
	}
	if !c.IP.EnableIPv4 || !c.IP.EnableIPv6 {
		t.Error("both IPv4 and IPv6 should default to enabled")
	}
	if len(c.IP.ProvidersV4) < 2 {
		t.Error("want at least 2 IPv4 providers for majority check")
	}
	if len(c.IP.ProvidersV6) < 2 {
		t.Error("want at least 2 IPv6 providers for majority check")
	}
	if c.Cloudflare.TTL != 300 {
		t.Errorf("default TTL = %d, want 300", c.Cloudflare.TTL)
	}
}

func TestSaveLoadRoundtrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	in := Defaults()
	in.Cloudflare.Zone = "example.com"
	in.Cloudflare.ZoneID = "zid"
	in.Cloudflare.Record = "home.example.com"
	in.Cloudflare.RecordIDv4 = "rid4"
	in.Cloudflare.RecordIDv6 = "rid6"
	in.Cloudflare.APITokenSecret = "base64blob"

	if err := Save(path, &in); err != nil {
		t.Fatalf("Save: %v", err)
	}
	out, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if out.Cloudflare.Zone != "example.com" {
		t.Errorf("zone = %q, want example.com", out.Cloudflare.Zone)
	}
	if out.Service.PollInterval.D() != 5*time.Minute {
		t.Errorf("poll_interval = %v, want 5m", out.Service.PollInterval.D())
	}
}

