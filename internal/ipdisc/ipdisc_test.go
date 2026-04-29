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

func TestNonGlobalIPv4Rejected(t *testing.T) {
	// A misbehaving provider returning loopback / RFC1918 / link-local /
	// unspecified must not be promoted to "public IP" — those would replace
	// the user's Cloudflare record with an unreachable target.
	bogus := []string{
		"127.0.0.1",      // loopback
		"10.0.0.1",       // RFC1918
		"172.16.0.1",     // RFC1918
		"192.168.1.1",    // RFC1918
		"169.254.169.254", // link-local (cloud metadata)
		"0.0.0.0",        // unspecified
		"224.0.0.1",      // multicast
	}
	for _, ip := range bogus {
		t.Run(ip, func(t *testing.T) {
			a := httptest.NewServer(handler(ip+"\n", 200))
			b := httptest.NewServer(handler(ip+"\n", 200))
			defer a.Close()
			defer b.Close()

			d := &Discoverer{Client: a.Client(), Timeout: 2 * time.Second}
			got, err := d.Discover(context.Background(), []string{a.URL, b.URL}, FamilyV4)
			if err == nil {
				t.Errorf("Discover returned %q for non-global %q; want error", got, ip)
			}
		})
	}
}

func TestNonGlobalIPv6Rejected(t *testing.T) {
	bogus := []string{
		"::1",        // loopback
		"fe80::1",    // link-local
		"fc00::1",    // unique local (RFC4193, IsPrivate)
		"::",         // unspecified
		"ff02::1",    // link-local multicast
	}
	for _, ip := range bogus {
		t.Run(ip, func(t *testing.T) {
			a := httptest.NewServer(handler(ip+"\n", 200))
			b := httptest.NewServer(handler(ip+"\n", 200))
			defer a.Close()
			defer b.Close()

			d := &Discoverer{Client: a.Client(), Timeout: 2 * time.Second}
			got, err := d.Discover(context.Background(), []string{a.URL, b.URL}, FamilyV6)
			if err == nil {
				t.Errorf("Discover returned %q for non-global %q; want error", got, ip)
			}
		})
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
