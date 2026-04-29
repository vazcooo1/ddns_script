package setup

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vazcooo1/ddns_script/internal/cloudflare"
)

// TestRecordRollbackDeletesTrackedIDs verifies that a rollback ledger
// constructed during setup deletes every record id it was told about. Used
// when setup fails partway through (after creating some DNS records but
// before persisting config or token), so we don't leak Cloudflare records.
func TestRecordRollbackDeletesTrackedIDs(t *testing.T) {
	var deleted atomic.Int32
	gotPaths := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("method = %s, want DELETE", r.Method)
			return
		}
		deleted.Add(1)
		gotPaths <- r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"errors":[],"result":{"id":"x"}}`))
	}))
	defer srv.Close()

	cf := cloudflare.New("tok", cloudflare.Options{
		Timeout: 2 * time.Second, Retries: 1, BaseDelay: time.Millisecond,
		BaseURL: srv.URL,
	})
	rb := &recordRollback{cf: cf, zoneID: "zid"}
	rb.trackCreated("first-id")
	rb.trackCreated("second-id")
	rb.run()
	close(gotPaths)

	if got := deleted.Load(); got != 2 {
		t.Fatalf("expected 2 deletes, got %d", got)
	}
	want := map[string]bool{
		"/zones/zid/dns_records/first-id":  true,
		"/zones/zid/dns_records/second-id": true,
	}
	for p := range gotPaths {
		if !want[p] {
			t.Errorf("unexpected delete path %q", p)
		}
	}
}

// TestRecordRollbackEmptyIsNoop verifies that calling run() with no tracked
// IDs makes zero HTTP calls — the common path when setup succeeds.
func TestRecordRollbackEmptyIsNoop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	cf := cloudflare.New("tok", cloudflare.Options{
		Timeout: 2 * time.Second, BaseURL: srv.URL,
	})
	rb := &recordRollback{cf: cf, zoneID: "zid"}
	rb.run() // must be a no-op
}

func TestRecordInZone(t *testing.T) {
	tests := []struct {
		name   string
		record string
		zone   string
		want   bool
	}{
		{"apex equals zone", "example.com", "example.com", true},
		{"subdomain", "home.example.com", "example.com", true},
		{"deep subdomain", "a.b.example.com", "example.com", true},
		{"adjacent zone fakes suffix", "evilexample.com", "example.com", false},
		{"different zone", "example.org", "example.com", false},
		{"trailing dot in record", "home.example.com.", "example.com", false},
		{"empty record", "", "example.com", false},
		{"empty zone", "home.example.com", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := recordInZone(tt.record, tt.zone)
			if got != tt.want {
				t.Errorf("recordInZone(%q, %q) = %v, want %v", tt.record, tt.zone, got, tt.want)
			}
		})
	}
}
