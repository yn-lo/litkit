package httpclient

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 错误信息不得携带 URL 中的 API key / 凭据（会进入 search JSON 与日志）。
func TestRedactURLError_hidesSecrets(t *testing.T) {
	err := &url.Error{
		Op:  "Get",
		URL: "https://user:pass@example.com/x?api_key=secret-value&rows=1",
		Err: errors.New("boom"),
	}
	got := redactURLError(err).Error()
	if strings.Contains(got, "secret-value") || strings.Contains(got, "pass") {
		t.Fatalf("错误信息不应包含密钥/凭据：%q", got)
	}
	if !strings.Contains(got, "REDACTED") || !strings.Contains(got, "rows=1") {
		t.Fatalf("敏感参数应脱敏且保留非敏感参数：%q", got)
	}
}

// TestRetryWait_CapsRetryAfter：异常大的 Retry-After 不得让命令长时间挂起。
func TestRetryWait_CapsRetryAfter(t *testing.T) {
	c := New(Options{BackoffBaseMS: 10})
	resp := &http.Response{Header: http.Header{}}
	resp.Header.Set("Retry-After", "99999")
	if got := c.retryWait(resp, 0); got != maxRetryAfter {
		t.Errorf("Retry-After 应被钳制为 %v，got %v", maxRetryAfter, got)
	}
	resp.Header.Set("Retry-After", "2")
	if got := c.retryWait(resp, 0); got != 2*time.Second {
		t.Errorf("正常 Retry-After 应被尊重，got %v", got)
	}
}

func TestRetryWait_HTTPDate(t *testing.T) {
	c := New(Options{BackoffBaseMS: 10})
	resp := &http.Response{Header: http.Header{}}
	resp.Header.Set("Retry-After", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
	if got := c.retryWait(resp, 0); got != maxRetryAfter {
		t.Fatalf("未来 HTTP-date 应被解析并钳制为 %v，got %v", maxRetryAfter, got)
	}
	resp.Header.Set("Retry-After", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat))
	if got := c.retryWait(resp, 0); got <= 0 || got > maxRetryAfter {
		t.Fatalf("过去 HTTP-date 应回落指数退避，got %v", got)
	}
}

// newTestProxy 启动一个仅支持普通 HTTP 转发的测试代理，返回代理服务器与命中标记。
func newTestProxy(t *testing.T) (*httptest.Server, *atomic.Bool) {
	t.Helper()
	var hit atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.Store(true)
		// 普通 HTTP 经代理转发时请求行为绝对 URI（r.URL.Host 非空）
		if r.URL.Host == "" {
			http.Error(w, "expected absolute-uri request", http.StatusBadRequest)
			return
		}
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		for k, vv := range resp.Header {
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(proxy.Close)
	return proxy, &hit
}

func TestNew_withProxyRequestGoesThroughProxy(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer target.Close()
	proxy, hit := newTestProxy(t)
	proxyURL, err := ParseProxyURL(proxy.URL)
	if err != nil {
		t.Fatalf("ParseProxyURL: %v", err)
	}

	c := New(Options{TimeoutMS: 2000, Proxy: proxyURL})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, target.URL+"/x", nil)
	resp, err := c.Do(context.Background(), req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	body, err := ReadAll(resp)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(body) != "ok" {
		t.Errorf("应取回目标响应 ok，got %q", body)
	}
	if !hit.Load() {
		t.Errorf("请求应经代理转发")
	}
}

func TestNew_withoutProxyBypassesProxy(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("direct"))
	}))
	defer target.Close()
	_, hit := newTestProxy(t)

	c := New(Options{TimeoutMS: 2000})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, target.URL, nil)
	resp, err := c.Do(context.Background(), req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if _, err = ReadAll(resp); err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if hit.Load() {
		t.Errorf("未配置代理时请求不应经过代理")
	}
}

type staticResolver []netip.Addr

func (r staticResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r, nil
}

type testRoundTripper func(*http.Request) (*http.Response, error)

func (f testRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestSSRFProtection_CustomTransport(t *testing.T) {
	called := false
	c := New(Options{TimeoutMS: 1000})
	c.http.Transport = testRoundTripper(func(req *http.Request) (*http.Response, error) {
		called = true
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}, nil
	})
	c = c.WithSSRFProtection("public.example")
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1/admin", nil)
	if _, err := c.Do(t.Context(), req); err == nil || called {
		t.Fatalf("自定义 Transport 不应 panic，且未授权私网请求不得下发: err=%v called=%v", err, called)
	}
	req, _ = http.NewRequestWithContext(t.Context(), http.MethodGet, "http://public.example/paper.pdf", nil)
	resp, err := c.Do(t.Context(), req)
	if err != nil {
		t.Fatalf("显式信任目标应继续使用自定义 Transport: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if !called {
		t.Fatal("自定义 Transport 未被调用")
	}
}

func TestSSRFProtection_BlocksMixedDNSResults(t *testing.T) {
	c := New(Options{}).withSSRFProtection(nil, staticResolver{
		netip.MustParseAddr("8.8.8.8"),
		netip.MustParseAddr("127.0.0.1"),
	})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://public.example/paper.pdf", nil)
	if _, err := c.Do(t.Context(), req); err == nil {
		t.Fatal("DNS 结果中只要含私网地址就必须拒绝")
	}
}

func TestSSRFProtection_RejectsDNSRebindingAtDial(t *testing.T) {
	var hit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit.Store(true)
		_, _ = w.Write([]byte("unexpected"))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	u.Host = "localhost:" + u.Port()
	// 仅允许拨到已校验的公网 IP。若传入原域名，系统会再次解析它并访问本地服务器。
	c := New(Options{TimeoutMS: 1000})
	c.http.Transport = &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if address == "8.8.8.8:"+u.Port() {
			return nil, errors.New("pinned")
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	c = c.withSSRFProtection(nil, staticResolver{netip.MustParseAddr("8.8.8.8")})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, u.String(), nil)
	if _, err := c.Do(t.Context(), req); err == nil || !strings.Contains(err.Error(), "pinned") {
		t.Fatalf("未固定已校验地址: %v", err)
	}
	if hit.Load() {
		t.Fatal("DNS rebinding 请求不应到达目标服务器")
	}
}

func TestSSRFProtection_ExactPrivateAllowlist(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	c := New(Options{TimeoutMS: 1000}).WithSSRFProtection("127.0.0.1")
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	resp, err := c.Do(t.Context(), req)
	if err != nil {
		t.Fatalf("显式白名单应允许本地测试服务器: %v", err)
	}
	body, err := ReadAll(resp)
	if err != nil || string(body) != "ok" {
		t.Fatalf("白名单请求应成功，got %q, err=%v", body, err)
	}
}

func TestValidateIP_SpecialRanges(t *testing.T) {
	for _, raw := range []string{
		"127.0.0.1", "10.1.2.3", "100.64.0.1", "169.254.169.254",
		"192.0.2.1", "::1", "::ffff:127.0.0.1", "fc00::1", "fe80::1", "64:ff9b::7f00:1",
	} {
		if err := validateIP(netip.MustParseAddr(raw)); err == nil {
			t.Errorf("应拒绝保留/私网地址 %s", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if err := validateIP(netip.MustParseAddr(raw)); err != nil {
			t.Errorf("公网地址 %s 不应被拒绝: %v", raw, err)
		}
	}
}

func TestParseProxyURL(t *testing.T) {
	cases := []struct {
		raw    string
		want   string // 期望解析结果；空串表示期望 nil
		hasErr bool
	}{
		{raw: "", want: ""},
		{raw: "http://127.0.0.1:7890", want: "http://127.0.0.1:7890"},
		{raw: "https://user:pass@proxy.example.com:8443", want: "https://user:pass@proxy.example.com:8443"},
		{raw: "socks5://127.0.0.1:1080", want: "socks5://127.0.0.1:1080"},
		{raw: "socks5h://127.0.0.1:1080", want: "socks5h://127.0.0.1:1080"},
		{raw: "ftp://proxy.example.com", hasErr: true}, // 不支持的协议
		{raw: "proxy.example.com:7890", hasErr: true},  // 缺协议（scheme 为空）
		{raw: "://bad", hasErr: true},                  // 非法 URL
	}
	for _, tc := range cases {
		u, err := ParseProxyURL(tc.raw)
		if tc.hasErr {
			if err == nil {
				t.Errorf("ParseProxyURL(%q) 应报错", tc.raw)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseProxyURL(%q): %v", tc.raw, err)
			continue
		}
		if tc.want == "" {
			if u != nil {
				t.Errorf("ParseProxyURL(%q) 应返回 nil，got %v", tc.raw, u)
			}
			continue
		}
		if u == nil || u.String() != tc.want {
			t.Errorf("ParseProxyURL(%q) = %v, want %s", tc.raw, u, tc.want)
		}
	}
}

func TestSSRFProtectionPublicHostname(t *testing.T) {
	addresses := make(chan string, 2)
	c := New(Options{TimeoutMS: 1000})
	c.http.Transport = &http.Transport{DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
		addresses <- addr
		return nil, errors.New("test dial")
	}}
	c = c.withSSRFProtection(nil, staticResolver{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("1.1.1.1")})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://public.example/paper.pdf", nil)
	if _, err := c.Do(t.Context(), req); err == nil || !strings.Contains(err.Error(), "test dial") {
		t.Fatalf("expected public dial, got %v", err)
	}
	if len(addresses) != 2 || <-addresses != "8.8.8.8:443" || <-addresses != "1.1.1.1:443" {
		t.Fatal("expected validated IPs only")
	}
}

func TestBadProxyDisablesNetwork(t *testing.T) {
	var hit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Store(true) }))
	defer srv.Close()
	for _, raw := range []string{"ftp://marker:marker@invalid", "http://marker:marker@host:bad", "http://", "socks5://host:90000"} {
		u, err := ParseProxyURL(raw)
		if err == nil || strings.Contains(err.Error(), "marker") {
			t.Errorf("unsafe proxy diagnostic %v", err)
		}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"?mailto=marker&email=marker", nil)
		res, err := New(Options{Proxy: u}).Do(t.Context(), req)
		if res != nil {
			_ = res.Body.Close()
		}
		if err == nil || hit.Load() || strings.Contains(err.Error(), "marker") {
			t.Errorf("network or disclosure after invalid proxy: %v", err)
		}
	}
}
