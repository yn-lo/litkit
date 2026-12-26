package httpclient

import (
	"context"
	"io"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRetryDoesNotTurn429IntoTimeout(t *testing.T) {
	for _, retry := range []string{"120", "1"} {
		c := New(Options{MaxRetries: 2})
		c.http.Transport = testRoundTripper(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {retry}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.org", nil)
		resp, err := c.Do(ctx, req)
		if err != nil {
			t.Errorf("retry=%s lost 429: %v", retry, err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != 429 || ctx.Err() != nil {
			t.Errorf("retry=%s status=%d deadline=%v", retry, resp.StatusCode, ctx.Err())
		}
	}
}
func TestRetryTransientGETSeparatelyFromHTTP(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		c := New(Options{MaxRetries: 1, BackoffBaseMS: 1})
		attempts := 0
		c.http.Transport = testRoundTripper(func(*http.Request) (*http.Response, error) {
			attempts++
			if attempts == 1 {
				return nil, syscall.ECONNRESET
			}
			code := 429
			if attempts == 3 {
				code = 200
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		req, _ := http.NewRequestWithContext(t.Context(), method, "https://example.org", nil)
		resp, err := c.Do(t.Context(), req)
		if resp != nil {
			resp.Body.Close()
		}
		if method == http.MethodGet && (err != nil || resp.StatusCode != 200 || attempts != 3) {
			t.Errorf("GET attempts=%d, err=%v", attempts, err)
		}
		if method == http.MethodPost && (err == nil || attempts != 1) {
			t.Errorf("non-idempotent request retried")
		}
	}
}
