// Package httpjson sends JSON requests and decodes JSON responses.
package httpjson

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const maxBody = 64 << 20

// DefaultClient is used when a caller passes a nil *http.Client.
var DefaultClient = &http.Client{Timeout: 60 * time.Second}

// StatusError is returned for non-2xx responses.
type StatusError struct {
	Method string
	URL    string
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s %s: HTTP %d: %s", e.Method, e.URL, e.Status, e.Body)
}

// Do sends body (when non-nil) as JSON and decodes the response into out
// (when non-nil).
func Do(ctx context.Context, hc *http.Client, method, rawURL string, header http.Header, body, out any) error {
	if hc == nil {
		hc = DefaultClient
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, Redact(req.URL), err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return fmt.Errorf("%s %s: read body: %w", method, Redact(req.URL), err)
	}
	if resp.StatusCode/100 != 2 {
		return &StatusError{Method: method, URL: Redact(req.URL), Status: resp.StatusCode, Body: excerpt(data)}
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s %s: decode response: %w", method, Redact(req.URL), err)
	}
	return nil
}

// Redact hides credentials passed in the query string.
func Redact(u *url.URL) string {
	c := *u
	q := c.Query()
	for _, k := range []string{"api_key", "api_token", "token"} {
		if q.Has(k) {
			q.Set(k, "REDACTED")
		}
	}
	c.RawQuery = q.Encode()
	return c.String()
}

func excerpt(b []byte) string {
	b = bytes.TrimSpace(b)
	if len(b) > 300 {
		return string(b[:300]) + "…"
	}
	return string(b)
}
