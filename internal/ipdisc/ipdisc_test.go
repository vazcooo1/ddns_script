package ipdisc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func handler(body string, status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}
}

func TestMajorityWins(t *testing.T) {
	a := httptest.NewServer(handler("203.0.113.5\n", 200))
	b := httptest.NewServer(handler("203.0.113.5", 200))
	c := httptest.NewServer(handler("203.0.113.9", 200))
	defer a.Close()
	defer b.Close()
	defer c.Close()

	d := &Discoverer{Client: a.Client(), Timeout: 2 * time.Second}
	ip, err := d.Discover(context.Background(), []string{a.URL, b.URL, c.URL}, FamilyV4)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if ip != "203.0.113.5" {
		t.Errorf("ip = %q, want 203.0.113.5", ip)
	}
}

func TestCloudflareTraceFormat(t *testing.T) {
	trace := "fl=1f23\nh=1.1.1.1\nip=203.0.113.42\nts=123\n"
	a := httptest.NewServer(handler(trace, 200))
	b := httptest.NewServer(handler("203.0.113.42\n", 200))
	defer a.Close()
	defer b.Close()

	d := &Discoverer{Client: a.Client(), Timeout: 2 * time.Second}
	ip, err := d.Discover(context.Background(), []string{a.URL, b.URL}, FamilyV4)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if ip != "203.0.113.42" {
		t.Errorf("ip = %q, want 203.0.113.42", ip)
	}
}

func TestNoMajorityFails(t *testing.T) {
	a := httptest.NewServer(handler("203.0.113.1", 200))
	b := httptest.NewServer(handler("203.0.113.2", 200))
	c := httptest.NewServer(handler("203.0.113.3", 200))
	defer a.Close()
	defer b.Close()
	defer c.Close()

	d := &Discoverer{Client: a.Client(), Timeout: 2 * time.Second}
	_, err := d.Discover(context.Background(), []string{a.URL, b.URL, c.URL}, FamilyV4)
	if err == nil {
		t.Error("expected no-majority error; got nil")
	}
}

func TestAllProvidersFail(t *testing.T) {
	a := httptest.NewServer(handler("oops", 500))
	b := httptest.NewServer(handler("nope", 500))
	defer a.Close()
	defer b.Close()

	d := &Discoverer{Client: a.Client(), Timeout: 2 * time.Second}
	_, err := d.Discover(context.Background(), []string{a.URL, b.URL}, FamilyV4)
	if err == nil {
		t.Error("expected error when all providers fail")
	}
}

func TestWrongFamilyFiltered(t *testing.T) {
	// Server returns an IPv6 address when we asked for IPv4 — should be filtered.
	a := httptest.NewServer(handler("2001:db8::1\n", 200))
	b := httptest.NewServer(handler("203.0.113.5", 200))
	c := httptest.NewServer(handler("203.0.113.5", 200))
	defer a.Close()
	defer b.Close()
	defer c.Close()

	d := &Discoverer{Client: a.Client(), Timeout: 2 * time.Second}
	ip, err := d.Discover(context.Background(), []string{a.URL, b.URL, c.URL}, FamilyV4)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if ip != "203.0.113.5" {
		t.Errorf("ip = %q, want 203.0.113.5 (wrong-family response should be filtered)", ip)
	}
}
