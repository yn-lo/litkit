package httpclient

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// blockedPrefixes 保留地址、私网、链路本地、云元数据常见地址及不可路由文档/测试网段。
// IPv4-mapped IPv6 先 Unmap，避免绕过 IPv4 规则。
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("fec0::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

type targetIPsKey struct{}
type proxyHostKey struct{}

type hostResolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

const maxRedirects = 10

// WithSSRFProtection 返回启用目标地址校验的客户端副本，不修改原客户端。
// allowedPrivateHosts 是精确主机名/IP 白名单，仅用于显式信任的本地测试或内网镜像；
// 不支持通配符。校验覆盖首次请求、DNS 解析结果、实际拨号地址和每一次重定向。
//
// 已知限制：拨号地址校验（防 DNS rebinding）挂在底层 *http.Transport 的 DialContext 上。
// 若原客户端使用自定义 RoundTripper，无法接管其拨号，此时仅剩请求 URL、DNS 解析结果
// 与重定向校验；需要完整的拨号期防护时请使用 *http.Transport。
func (c *Client) WithSSRFProtection(allowedPrivateHosts ...string) *Client {
	return c.withSSRFProtection(allowedPrivateHosts, net.DefaultResolver)
}

func (c *Client) withSSRFProtection(allowedPrivateHosts []string, resolver hostResolver) *Client {
	if _, blocked := c.http.Transport.(blockedTransport); blocked {
		return c
	}
	allowed := make(map[string]bool, len(allowedPrivateHosts))
	for _, host := range allowedPrivateHosts {
		if host = canonicalHost(host); host != "" {
			allowed[host] = true
		}
	}
	clone := *c
	hc := *c.http
	base := http.DefaultTransport
	if hc.Transport != nil {
		base = hc.Transport
	}
	// 只有 *http.Transport 的拨号可被接管；自定义 RoundTripper 保持原样，
	// 仍由 secureTransport.RoundTrip 做 URL/DNS 校验。
	if tr, ok := base.(*http.Transport); ok {
		base = protectTransportDial(tr)
	}
	hc.Transport = &secureTransport{base: base, allowed: allowed, resolver: resolver}
	previousRedirect := hc.CheckRedirect
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if _, err := validateTarget(req, allowed, resolver); err != nil {
			return err
		}
		if previousRedirect != nil {
			return previousRedirect(req, via)
		}
		return nil
	}
	clone.http = &hc
	return &clone
}

type secureTransport struct {
	base     http.RoundTripper
	allowed  map[string]bool
	resolver hostResolver
}

func protectTransportDial(tr *http.Transport) *http.Transport {
	tr = tr.Clone()
	dial := tr.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("SSRF 防护：非法拨号地址: %w", err)
		}
		trustedProxy, _ := ctx.Value(proxyHostKey{}).(string)
		if trustedProxy != "" && canonicalHost(host) == trustedProxy {
			return dial(ctx, network, address)
		}
		ips, ok := ctx.Value(targetIPsKey{}).([]netip.Addr)
		if !ok {
			return nil, fmt.Errorf("SSRF 防护：缺少目标地址校验结果")
		}
		if len(ips) == 0 { // 仅显式信任的主机可直接拨号。
			return dial(ctx, network, address)
		}
		// DialContext 收到的是域名。固定到已校验的 IP，避免再次解析，保留原请求的 Host 和 TLS SNI。
		for _, ip := range ips {
			var conn net.Conn
			conn, err = dial(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil || ctx.Err() != nil {
				return conn, err
			}
		}
		return nil, err
	}
	return tr
}

func (t *secureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ips, err := validateTarget(req, t.allowed, t.resolver)
	if err != nil {
		return nil, err
	}
	ctx := context.WithValue(req.Context(), targetIPsKey{}, ips)
	if tr, ok := t.base.(*http.Transport); ok && tr.Proxy != nil {
		if proxy, err := tr.Proxy(req); err == nil && proxy != nil {
			ctx = context.WithValue(ctx, proxyHostKey{}, canonicalHost(proxy.Hostname()))
		}
	}
	return t.base.RoundTrip(req.WithContext(ctx))
}

func validateTarget(req *http.Request, allowed map[string]bool, resolver hostResolver) ([]netip.Addr, error) {
	if req.URL == nil {
		return nil, fmt.Errorf("SSRF 防护：请求缺少 URL")
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, fmt.Errorf("SSRF 防护：仅允许 http/https，got %q", req.URL.Scheme)
	}
	if req.URL.User != nil {
		return nil, fmt.Errorf("SSRF 防护：URL 不得包含用户凭据")
	}
	host := canonicalHost(req.URL.Hostname())
	if host == "" {
		return nil, fmt.Errorf("SSRF 防护：URL 缺少主机名")
	}
	if allowed[host] {
		return nil, nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, validateIP(ip)
	}
	ips, err := resolver.LookupNetIP(req.Context(), "ip", host)
	if err != nil {
		return nil, fmt.Errorf("SSRF 防护：解析主机 %s 失败: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("SSRF 防护：主机 %s 未解析出 IP", host)
	}
	for _, ip := range ips {
		if err := validateIP(ip); err != nil {
			return nil, err
		}
	}
	return ips, nil
}

func validateIP(ip netip.Addr) error {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() {
		return fmt.Errorf("SSRF 防护：拒绝非全局单播地址 %s", ip)
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(ip) {
			return fmt.Errorf("SSRF 防护：拒绝保留或私网地址 %s", ip)
		}
	}
	return nil
}

func canonicalHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}
