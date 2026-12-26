// Package httpclient 提供带超时与 429/503 指数退避重试的 HTTP 客户端（叶子层）。
//
// 用于满足 NFR-PERF-03（单源超时不阻塞整体）与 NFR-REL-01（429/503 指数退避重试）。
// 限速由调用方经 ratelimit.Limiter 注入；本客户端只负责超时与重试。
package httpclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// maxBackoffShift 指数退避位移上限（2^6=64 倍基数，约 6.4s @ base=100ms）。
const maxBackoffShift = 6

// Options HTTP 客户端选项。
type Options struct {
	TimeoutMS     int      // 单请求超时（毫秒），0 表示无超时
	MaxRetries    int      // 429/503 重试次数（不含首次请求）
	BackoffBaseMS int      // 指数退避基数（毫秒），默认 100
	Proxy         *url.URL // 显式代理；nil=默认 Transport（尊重标准 HTTPS_PROXY 环境变量）
}

// Client HTTP 客户端，封装 net/http.Client + 重试逻辑。
type Client struct {
	http        *http.Client
	maxRetries  int
	backoffBase int
}

// New 创建客户端。
func New(opts Options) *Client {
	timeout := time.Duration(opts.TimeoutMS) * time.Millisecond
	if opts.TimeoutMS == 0 {
		timeout = 0
	}
	backoffBase := opts.BackoffBaseMS
	if backoffBase == 0 {
		backoffBase = 100
	}
	hc := &http.Client{Timeout: timeout}
	if tr := ProxyTransport(opts.Proxy); tr != nil {
		hc.Transport = tr
	}
	return &Client{
		http:        hc,
		maxRetries:  opts.MaxRetries,
		backoffBase: backoffBase,
	}
}

var errInvalidProxy = errors.New("代理配置无效，已停用网络请求")

// ParseProxyURL 仅在没有配置时返回 nil。错误时保留非空占位，禁止回退到默认网络。
func ParseProxyURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return &url.URL{}, errInvalidProxy
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return &url.URL{}, errInvalidProxy
		}
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
		return u, nil
	default:
		return &url.URL{}, errInvalidProxy
	}
}

type blockedTransport struct{}

func (blockedTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, errInvalidProxy }

// ProxyTransport 返回显式代理 Transport（克隆 DefaultTransport 保留 HTTP/2 与默认配置）。
// u 为 nil 返回 nil：调用方保持 nil Transport 即走默认代理规则（标准环境变量）。
func ProxyTransport(u *url.URL) http.RoundTripper {
	if u == nil {
		return nil
	}
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok || u.Hostname() == "" {
		return blockedTransport{}
	}
	tr := base.Clone()
	tr.Proxy = http.ProxyURL(u)
	return tr
}

// Do 执行请求。仅无请求体的 GET 允许重试，调用方负责关闭响应体。
func (c *Client) Do(ctx context.Context, req *http.Request) (*http.Response, error) {
	return c.DoLimited(ctx, req, nil)
}

// DoLimited 在首次请求和每次重试前获取同一来源的限速令牌。
func (c *Client) DoLimited(ctx context.Context, req *http.Request, acquire func(context.Context) error) (*http.Response, error) {
	statusRetries, networkRetries := 0, 0
	retryable := req.Method == http.MethodGet && (req.Body == nil || req.Body == http.NoBody)
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("http do: %w", err)
		}
		if acquire != nil {
			if err := acquire(ctx); err != nil {
				return nil, fmt.Errorf("rate limit: %w", err)
			}
		}
		resp, err := c.http.Do(req.Clone(ctx))
		if err != nil {
			wait := c.backoffDuration(networkRetries)
			if retryable && networkRetries < c.maxRetries && transient(err) && canRetry(ctx, wait) && sleepForRetry(ctx, wait) {
				networkRetries++
				continue
			}
			return nil, fmt.Errorf("http do: %w", redactURLError(err))
		}
		if !retryable || !shouldRetry(resp.StatusCode) || statusRetries >= c.maxRetries {
			return resp, nil
		}
		wait := c.retryWait(resp, statusRetries)
		// 预算不足时保留 429/503。上游要求等待过久时放弃本次重试，不提前再发。
		if !canRetry(ctx, wait) {
			return resp, nil
		}
		_ = resp.Body.Close()
		if !sleepForRetry(ctx, wait) {
			return nil, fmt.Errorf("http do: HTTP %d: %w", resp.StatusCode, ctx.Err())
		}
		statusRetries++
	}
}

func transient(err error) bool {
	var ne net.Error
	return (errors.As(err, &ne) && ne.Timeout()) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

// sensitiveQueryKeys URL 查询串中的敏感参数名（错误信息需脱敏）。
var sensitiveQueryKeys = map[string]bool{
	"api_key": true, "apikey": true, "api-key": true,
	"key": true, "token": true, "access_token": true,
	"email": true, "mailto": true, "password": true, "signature": true, "x-amz-signature": true,
}

// redactURLError 移除网络错误中 URL 的凭据与敏感查询参数。
// net/http 的 *url.Error 会携带完整 URL；若查询串含 api_key，错误信息会把密钥
// 带进 search 的 JSON 输出与日志，故在向上返回前统一脱敏。
func redactURLError(err error) error {
	var uerr *url.Error
	if !errors.As(err, &uerr) {
		return err
	}
	return &url.Error{Op: uerr.Op, URL: RedactURL(uerr.URL), Err: uerr.Err}
}

// RedactURL 清理诊断信息和缓存地址，解析失败时丢弃整串。
func RedactURL(raw string) string {
	if u, perr := url.Parse(raw); perr == nil {
		u.Fragment = ""
		u.User = nil
		q := u.Query()
		for k := range q {
			if sensitiveQueryKeys[strings.ToLower(k)] {
				q.Set(k, "REDACTED")
			}
		}
		u.RawQuery = q.Encode()
		return u.String()
	}
	return "REDACTED"
}

// 为下一次实际请求至少留出剩余时间的一半。
func canRetry(ctx context.Context, wait time.Duration) bool {
	deadline, ok := ctx.Deadline()
	return wait < maxRetryAfter && (!ok || wait < time.Until(deadline)/2)
}

func sleepForRetry(ctx context.Context, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// maxRetryAfter Retry-After 等待上限：防止异常响应让命令挂起数小时。
const maxRetryAfter = 30 * time.Second

// retryWait 计算本次重试等待时长（优先 Retry-After，受 maxRetryAfter 约束）。
func (c *Client) retryWait(resp *http.Response, attempt int) time.Duration {
	wait := c.backoffDuration(attempt)
	if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
		if secs, perr := strconv.Atoi(ra); perr == nil && secs > 0 {
			if secs > int(maxRetryAfter/time.Second) {
				wait = maxRetryAfter
			} else {
				wait = time.Duration(secs) * time.Second
			}
		} else if when, perr := http.ParseTime(ra); perr == nil {
			if delta := time.Until(when); delta > 0 {
				wait = delta
				if wait > maxRetryAfter {
					wait = maxRetryAfter
				}
			}
		}
	}
	return wait
}

func (c *Client) backoffDuration(attempt int) time.Duration {
	// 指数退避：base * 2^attempt + 随机抖动（0..base）
	base := time.Duration(c.backoffBase) * time.Millisecond
	shift := uint(attempt)
	if shift > maxBackoffShift {
		shift = maxBackoffShift // 上限 ~6.4s @ base=100ms
	}
	backoff := base << shift
	jitter := time.Duration(rand.Intn(c.backoffBase)) * time.Millisecond
	return backoff + jitter
}

func shouldRetry(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable
}

// ReadAll 读取并关闭响应体，返回字节切片。
// 失败时仍确保 Body 关闭，便于调用方错误分支处理。
func ReadAll(resp *http.Response) ([]byte, error) {
	return ReadAllLimit(resp, 0)
}

// ReadAllLimit 读取并关闭响应体，最多 limit 字节（0=不限）；超限返回错误而非截断。
// 用于网络边界防御超大/恶意响应耗尽内存。
func ReadAllLimit(resp *http.Response, limit int64) ([]byte, error) {
	defer func() { _ = resp.Body.Close() }()
	if limit <= 0 {
		return io.ReadAll(resp.Body)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("响应体超过上限 %d 字节", limit)
	}
	return data, nil
}
