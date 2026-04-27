package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLoadMissingFileReturnsEmpty(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "nonexistent.json"))
	if err != nil {
		t.Fatalf("Load of missing file returned error: %v", err)
	}
	if s.IPv4 != "" || s.IPv6 != "" {
		t.Errorf("expected empty state, got %+v", s)
	}
}

func TestSaveLoadRoundtrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	now := time.Now().UTC().Truncate(time.Second)
	in := &State{IPv4: "203.0.113.5", IPv6: "2001:db8::1", UpdatedAt: now, LastOKAt: now}
	if err := Save(path, in); err != nil {
		t.Fatalf("Save: %v", err)
	}
	out, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if out.IPv4 != in.IPv4 || out.IPv6 != in.IPv6 {
		t.Errorf("roundtrip mismatch: got %+v want %+v", out, in)
	}
	if !out.UpdatedAt.Equal(in.UpdatedAt) {
		t.Errorf("UpdatedAt mismatch: got %v want %v", out.UpdatedAt, in.UpdatedAt)
	}
}
