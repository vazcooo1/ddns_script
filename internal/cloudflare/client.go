package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const DefaultBaseURL = "https://api.cloudflare.com/client/v4"

// ErrNotFound is returned by DeleteRecord (and other lookups) when Cloudflare
// responds 404. Callers can use errors.Is to treat the operation as a no-op,
// which is what `delete-records` wants when retrying after a partial failure.
var ErrNotFound = errors.New("cloudflare: not found")

type Client struct {
	token     string
	http      *http.Client
	base      string
	retries   int
	baseDelay time.Duration
}

type Options struct {
	Timeout   time.Duration
	Retries   int
	BaseDelay time.Duration
	BaseURL   string
}

func New(token string, opts Options) *Client {
	if opts.Timeout == 0 {
		opts.Timeout = 10 * time.Second
	}
	if opts.Retries == 0 {
		opts.Retries = 3
	}
	if opts.BaseDelay == 0 {
		opts.BaseDelay = 2 * time.Second
	}
	if opts.BaseURL == "" {
		opts.BaseURL = DefaultBaseURL
	}
	return &Client{
		token:     token,
		http:      &http.Client{Timeout: opts.Timeout},
		base:      opts.BaseURL,
		retries:   opts.Retries,
		baseDelay: opts.BaseDelay,
	}
}

type APIError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e APIError) Error() string { return fmt.Sprintf("cloudflare %d: %s", e.Code, e.Message) }

type envelope struct {
	Success bool            `json:"success"`
	Errors  []APIError      `json:"errors"`
	Result  json.RawMessage `json:"result"`
}

type Zone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Record struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied bool   `json:"proxied"`
}

type TokenVerify struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func (c *Client) VerifyToken(ctx context.Context) (*TokenVerify, error) {
	var tv TokenVerify
	if err := c.do(ctx, http.MethodGet, "/user/tokens/verify", nil, &tv); err != nil {
		return nil, err
	}
	return &tv, nil
}

func (c *Client) ListZones(ctx context.Context, name string) ([]Zone, error) {
	q := url.Values{}
	q.Set("name", name)
	var zs []Zone
	if err := c.do(ctx, http.MethodGet, "/zones?"+q.Encode(), nil, &zs); err != nil {
		return nil, err
	}
	return zs, nil
}

func (c *Client) ListRecords(ctx context.Context, zoneID, name, recordType string) ([]Record, error) {
	q := url.Values{}
	if name != "" {
		q.Set("name", name)
	}
	if recordType != "" {
		q.Set("type", recordType)
	}
	var rs []Record
	path := fmt.Sprintf("/zones/%s/dns_records?%s", zoneID, q.Encode())
	if err := c.do(ctx, http.MethodGet, path, nil, &rs); err != nil {
		return nil, err
	}
	return rs, nil
}

type CreateRecordInput struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied bool   `json:"proxied"`
}

func (c *Client) CreateRecord(ctx context.Context, zoneID string, in CreateRecordInput) (*Record, error) {
	var r Record
	path := fmt.Sprintf("/zones/%s/dns_records", zoneID)
	if err := c.do(ctx, http.MethodPost, path, in, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// UpdateRecord PATCHes only the IP. We don't touch proxied/ttl on every tick;
// those are set at `setup` time and only change via re-running setup.
type UpdateRecordInput struct {
	Content string `json:"content"`
}

func (c *Client) UpdateRecord(ctx context.Context, zoneID, recordID string, in UpdateRecordInput) (*Record, error) {
	var r Record
	path := fmt.Sprintf("/zones/%s/dns_records/%s", zoneID, recordID)
	if err := c.do(ctx, http.MethodPatch, path, in, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// DeleteRecord removes a DNS record from a zone. Used by the `delete-records`
// subcommand to undo records created by a wrong-FQDN `setup`.
func (c *Client) DeleteRecord(ctx context.Context, zoneID, recordID string) error {
	path := fmt.Sprintf("/zones/%s/dns_records/%s", zoneID, recordID)
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var reqBody []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reqBody = b
	}

	var lastErr error
	for attempt := 0; attempt < c.retries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(reqBody))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")

		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return ctx.Err()
			}
			sleep(ctx, backoff(c.baseDelay, attempt))
			continue
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusTooManyRequests {
			wait := backoff(c.baseDelay, attempt)
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				if n, parseErr := strconv.Atoi(ra); parseErr == nil {
					wait = time.Duration(n) * time.Second
				}
			}
			lastErr = fmt.Errorf("429 rate-limited: %s", firstN(string(respBody), 200))
			sleep(ctx, wait)
			continue
		}
		if resp.StatusCode >= 500 && resp.StatusCode < 600 {
			lastErr = fmt.Errorf("%d server error: %s", resp.StatusCode, firstN(string(respBody), 200))
			sleep(ctx, backoff(c.baseDelay, attempt))
			continue
		}
		if resp.StatusCode == http.StatusNotFound {
			return ErrNotFound
		}

		var env envelope
		if err := json.Unmarshal(respBody, &env); err != nil {
			return fmt.Errorf("decode %s: %w (body: %s)", path, err, firstN(string(respBody), 200))
		}
		if !env.Success {
			if len(env.Errors) > 0 {
				return env.Errors[0]
			}
			return fmt.Errorf("cloudflare %s %s failed (status %d)", method, path, resp.StatusCode)
		}
		if out != nil && len(env.Result) > 0 && string(env.Result) != "null" {
			if err := json.Unmarshal(env.Result, out); err != nil {
				return fmt.Errorf("decode result of %s: %w", path, err)
			}
		}
		return nil
	}
	if lastErr == nil {
		lastErr = errors.New("exhausted retries")
	}
	return lastErr
}

func backoff(base time.Duration, attempt int) time.Duration {
	d := base << attempt
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func firstN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
