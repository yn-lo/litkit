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

type privateTargetKey struct{}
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
		if err := validateTarget(req, allowed, resolver); err != nil {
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
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("SSRF 防护：非法拨号地址: %w", err)
		}
		trustedPrivate, _ := ctx.Value(privateTargetKey{}).(bool)
		trustedProxy, _ := ctx.Value(proxyHostKey{}).(string)
		if !trustedPrivate && canonicalHost(host) != trustedProxy {
			if err := validateResolvedHost(host); err != nil {
				return nil, err
			}
		}
		return dial(ctx, network, address)
	}
	return tr
}

func (t *secureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := validateTarget(req, t.allowed, t.resolver); err != nil {
		return nil, err
	}
	trustedPrivate := t.allowed[canonicalHost(req.URL.Hostname())]
	ctx := context.WithValue(req.Context(), privateTargetKey{}, trustedPrivate)
	if tr, ok := t.base.(*http.Transport); ok {
		if proxy, err := tr.Proxy(req); err == nil && proxy != nil {
			ctx = context.WithValue(ctx, proxyHostKey{}, canonicalHost(proxy.Hostname()))
		}
	}
	return t.base.RoundTrip(req.WithContext(ctx))
}

func validateTarget(req *http.Request, allowed map[string]bool, resolver hostResolver) error {
	if req.URL == nil {
		return fmt.Errorf("SSRF 防护：请求缺少 URL")
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return fmt.Errorf("SSRF 防护：仅允许 http/https，got %q", req.URL.Scheme)
	}
	if req.URL.User != nil {
		return fmt.Errorf("SSRF 防护：URL 不得包含用户凭据")
	}
	host := canonicalHost(req.URL.Hostname())
	if host == "" {
		return fmt.Errorf("SSRF 防护：URL 缺少主机名")
	}
	if allowed[host] {
		return nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return validateIP(ip)
	}
	ips, err := resolver.LookupNetIP(req.Context(), "ip", host)
	if err != nil {
		return fmt.Errorf("SSRF 防护：解析主机 %s 失败: %w", host, err)
	}
	if len(ips) == 0 {
		return fmt.Errorf("SSRF 防护：主机 %s 未解析出 IP", host)
	}
	for _, ip := range ips {
		if err := validateIP(ip); err != nil {
			return err
		}
	}
	return nil
}

func validateResolvedHost(host string) error {
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("SSRF 防护：拨号地址不是 IP 字面量: %s", host)
	}
	return validateIP(ip)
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
