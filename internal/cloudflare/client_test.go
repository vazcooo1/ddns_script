package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func jsonBody(t *testing.T, w http.ResponseWriter, status int, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func newTestClient(srv *httptest.Server) *Client {
	return New("test-token", Options{
		Timeout:   2 * time.Second,
		Retries:   3,
		BaseDelay: 10 * time.Millisecond,
		BaseURL:   srv.URL,
	})
}

func TestVerifyTokenSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user/tokens/verify" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("auth header = %q", got)
		}
		jsonBody(t, w, 200, map[string]any{
			"success": true,
			"errors":  []any{},
			"result":  map[string]string{"id": "tok", "status": "active"},
		})
	}))
	defer srv.Close()

	tv, err := newTestClient(srv).VerifyToken(context.Background())
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if tv.Status != "active" {
		t.Errorf("status = %q, want active", tv.Status)
	}
}

func TestUpdateRecordRetryOn5xx(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n < 3 {
			w.WriteHeader(500)
			fmt.Fprint(w, `{"success":false}`)
			return
		}
		jsonBody(t, w, 200, map[string]any{
			"success": true,
			"errors":  []any{},
			"result": map[string]any{
				"id": "rid", "type": "A", "name": "home.example.com",
				"content": "203.0.113.5", "ttl": 300, "proxied": false,
			},
		})
	}))
	defer srv.Close()

	r, err := newTestClient(srv).UpdateRecord(context.Background(), "zid", "rid", UpdateRecordInput{Content: "203.0.113.5"})
	if err != nil {
		t.Fatalf("UpdateRecord: %v", err)
	}
	if r.Content != "203.0.113.5" {
		t.Errorf("content = %q", r.Content)
	}
	if calls.Load() != 3 {
		t.Errorf("expected 3 calls (2 retries), got %d", calls.Load())
	}
}

func TestRetryAfterHonored(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			fmt.Fprint(w, `{"success":false}`)
			return
		}
		jsonBody(t, w, 200, map[string]any{
			"success": true, "errors": []any{},
			"result": map[string]string{"id": "tok", "status": "active"},
		})
	}))
	defer srv.Close()

	start := time.Now()
	_, err := newTestClient(srv).VerifyToken(context.Background())
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Errorf("Retry-After not honored: elapsed %v, expected ≥ 1s", elapsed)
	}
}

func TestAPIErrorReturned(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonBody(t, w, 400, map[string]any{
			"success": false,
			"errors":  []map[string]any{{"code": 10000, "message": "bad token"}},
		})
	}))
	defer srv.Close()

	_, err := newTestClient(srv).VerifyToken(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr APIError
	if !errorsAs(err, &apiErr) {
		t.Errorf("expected APIError, got %T: %v", err, err)
	}
}

func errorsAs(err error, target any) bool {
	ae, ok := target.(*APIError)
	if !ok {
		return false
	}
	if e, ok := err.(APIError); ok {
		*ae = e
		return true
	}
	return false
}

func TestDeleteRecord(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("method = %s, want DELETE", r.Method)
		}
		if r.URL.Path != "/zones/zid/dns_records/rid" {
			t.Errorf("path = %s", r.URL.Path)
		}
		jsonBody(t, w, 200, map[string]any{
			"success": true, "errors": []any{},
			"result": map[string]string{"id": "rid"},
		})
	}))
	defer srv.Close()

	if err := newTestClient(srv).DeleteRecord(context.Background(), "zid", "rid"); err != nil {
		t.Fatalf("DeleteRecord: %v", err)
	}
}

func TestDeleteRecordReturnsErrNotFoundOn404(t *testing.T) {
	// Cloudflare returns 404 when a record id is unknown (e.g. it was already
	// deleted in a prior partial run). DeleteRecord must report this as a
	// distinguishable sentinel so callers can treat it as idempotent success.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonBody(t, w, 404, map[string]any{
			"success": false,
			"errors":  []map[string]any{{"code": 81044, "message": "Record not found."}},
		})
	}))
	defer srv.Close()

	err := newTestClient(srv).DeleteRecord(context.Background(), "zid", "missing-rid")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestListZones(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") != "example.com" {
			t.Errorf("missing name query: %s", r.URL.RawQuery)
		}
		jsonBody(t, w, 200, map[string]any{
			"success": true, "errors": []any{},
			"result": []map[string]string{{"id": "zid", "name": "example.com"}},
		})
	}))
	defer srv.Close()

	zs, err := newTestClient(srv).ListZones(context.Background(), "example.com")
	if err != nil {
		t.Fatalf("ListZones: %v", err)
	}
	if len(zs) != 1 || zs[0].ID != "zid" {
		t.Errorf("unexpected zones: %+v", zs)
	}
}
