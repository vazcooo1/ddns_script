package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/vazcooo1/ddns_script/internal/cloudflare"
	"github.com/vazcooo1/ddns_script/internal/config"
)

// newTestService builds a Service that talks to the given test server, with
// the provided config saved to a temp directory. Returns the service and the
// path the config was written to.
func newTestService(t *testing.T, srv *httptest.Server, cfg *config.Config) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatalf("save initial config: %v", err)
	}
	cf := cloudflare.New("test-token", cloudflare.Options{
		Timeout:   2 * time.Second,
		Retries:   2,
		BaseDelay: 5 * time.Millisecond,
		BaseURL:   srv.URL,
	})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := &Service{cfg: cfg, logger: logger, cf: cf}
	return svc, cfgPath
}

func successDelete(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true, "errors": []any{},
		"result": map[string]string{"id": "ok"},
	})
}

func notFoundDelete(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": false,
		"errors":  []map[string]any{{"code": 81044, "message": "Record not found."}},
	})
}

// TestDeleteRecordsAtomicityV4OkV6Fails verifies that when the v4 delete
// succeeds but the v6 delete fails, the v4 record id is cleared from the
// on-disk config — so re-running delete-records won't try to delete it again.
func TestDeleteRecordsAtomicityV4OkV6Fails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/zones/zid/dns_records/v4-id":
			successDelete(t, w)
		case "/zones/zid/dns_records/v6-id":
			w.WriteHeader(500)
			fmt.Fprint(w, `{"success":false}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cfg := &config.Config{
		Cloudflare: config.CloudflareConfig{
			Zone: "example.com", ZoneID: "zid", Record: "home.example.com",
			RecordIDv4: "v4-id", RecordIDv6: "v6-id",
		},
	}
	svc, cfgPath := newTestService(t, srv, cfg)

	err := svc.DeleteRecords(context.Background(), cfgPath)
	if err == nil {
		t.Fatal("expected error from v6 delete failure")
	}

	// Reload config from disk and assert v4 was persisted as cleared.
	saved, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if saved.Cloudflare.RecordIDv4 != "" {
		t.Errorf("RecordIDv4 = %q on disk; want \"\" after successful v4 delete",
			saved.Cloudflare.RecordIDv4)
	}
	if saved.Cloudflare.RecordIDv6 != "v6-id" {
		t.Errorf("RecordIDv6 = %q on disk; want \"v6-id\" (v6 delete failed, must be retriable)",
			saved.Cloudflare.RecordIDv6)
	}
}

// TestDeleteRecordsIdempotent404 verifies that if Cloudflare returns 404
// (record already gone — typical after a previous partial failure),
// DeleteRecords succeeds and clears the id.
func TestDeleteRecordsIdempotent404(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		notFoundDelete(t, w)
	}))
	defer srv.Close()

	cfg := &config.Config{
		Cloudflare: config.CloudflareConfig{
			Zone: "example.com", ZoneID: "zid", Record: "home.example.com",
			RecordIDv4: "v4-id", RecordIDv6: "v6-id",
		},
	}
	svc, cfgPath := newTestService(t, srv, cfg)

	if err := svc.DeleteRecords(context.Background(), cfgPath); err != nil {
		t.Fatalf("expected success when records already gone (404), got: %v", err)
	}
	saved, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if saved.Cloudflare.RecordIDv4 != "" || saved.Cloudflare.RecordIDv6 != "" {
		t.Errorf("ids not cleared: v4=%q v6=%q",
			saved.Cloudflare.RecordIDv4, saved.Cloudflare.RecordIDv6)
	}
}
