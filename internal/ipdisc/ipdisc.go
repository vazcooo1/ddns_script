package ipdisc

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Family int

const (
	FamilyV4 Family = 4
	FamilyV6 Family = 6
)

func (f Family) String() string {
	if f == FamilyV6 {
		return "IPv6"
	}
	return "IPv4"
}

// Discoverer queries multiple public-IP APIs and returns a majority-agreed IP.
// The majority rule (≥2 providers agreeing) protects against a single
// misconfigured or hijacked provider returning a bogus value.
type Discoverer struct {
	// Client, if non-nil, is used as-is (tests inject this).
	// When nil, Discover builds a family-specific client that forces
	// tcp4 or tcp6 so we reach IPv4 providers over IPv4 etc.
	Client  *http.Client
	Timeout time.Duration
}

func New(timeout time.Duration) *Discoverer { return &Discoverer{Timeout: timeout} }

var ipKVRE = regexp.MustCompile(`(?m)^ip=([^\s]+)`)

// Discover queries all providers in parallel. Returns the majority IP or an error.
// Requires ≥2 providers to agree when ≥2 providers are configured.
func (d *Discoverer) Discover(ctx context.Context, providers []string, family Family) (string, error) {
	if len(providers) == 0 {
		return "", fmt.Errorf("no providers configured for %s", family)
	}
	client := d.Client
	if client == nil {
		client = buildFamilyClient(family, d.Timeout)
	}

	type result struct {
		ip       string
		err      error
		provider string
	}
	results := make(chan result, len(providers))
	var wg sync.WaitGroup
	for _, u := range providers {
		wg.Add(1)
		go func(url string) {
			defer wg.Done()
			ip, err := fetchOne(ctx, client, url, family)
			results <- result{ip: ip, err: err, provider: url}
		}(u)
	}
	wg.Wait()
	close(results)

	counts := make(map[string]int)
	var errs []string
	okCount := 0
	for r := range results {
		if r.err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", r.provider, r.err))
			continue
		}
		counts[r.ip]++
		okCount++
	}
	if okCount == 0 {
		return "", fmt.Errorf("all %s providers failed: %s", family, strings.Join(errs, "; "))
	}

	type scored struct {
		ip string
		n  int
	}
	pool := make([]scored, 0, len(counts))
	for ip, n := range counts {
		pool = append(pool, scored{ip: ip, n: n})
	}
	sort.Slice(pool, func(i, j int) bool {
		if pool[i].n != pool[j].n {
			return pool[i].n > pool[j].n
		}
		return pool[i].ip < pool[j].ip
	})
	winner := pool[0]

	if len(providers) >= 2 && winner.n < 2 {
		return "", fmt.Errorf("no %s majority (winner %q=%d, ok=%d, providers=%d). errors: %s",
			family, winner.ip, winner.n, okCount, len(providers), strings.Join(errs, "; "))
	}
	return winner.ip, nil
}

func buildFamilyClient(family Family, timeout time.Duration) *http.Client {
	network := "tcp4"
	if family == FamilyV6 {
		network = "tcp6"
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: timeout,
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}

func fetchOne(ctx context.Context, c *http.Client, url string, family Family) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "ddns-service/1.0 (+https://github.com/vazcooo1/ddns_script)")
	req.Header.Set("Accept", "text/plain")
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(body))
	if m := ipKVRE.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(m[1])
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return "", fmt.Errorf("unparseable response: %q", firstN(s, 80))
	}
	is4 := ip.To4() != nil
	if family == FamilyV4 && !is4 {
		return "", fmt.Errorf("expected IPv4 got %q", s)
	}
	if family == FamilyV6 && is4 {
		return "", fmt.Errorf("expected IPv6 got %q", s)
	}
	if !isPubliclyRoutable(ip) {
		return "", fmt.Errorf("non-public address %q", ip.String())
	}
	return ip.String(), nil
}

// isPubliclyRoutable rejects addresses we should never write into a public
// DNS record: loopback, RFC1918 / ULA, link-local, unspecified, multicast.
// Documentation ranges (TEST-NET) are accepted because Go's stdlib doesn't
// classify them as private and they're commonly used in test fixtures.
func isPubliclyRoutable(ip net.IP) bool {
	switch {
	case ip.IsUnspecified(),
		ip.IsLoopback(),
		ip.IsPrivate(),
		ip.IsLinkLocalUnicast(),
		ip.IsLinkLocalMulticast(),
		ip.IsMulticast(),
		ip.IsInterfaceLocalMulticast():
		return false
	}
	return true
}

func firstN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
