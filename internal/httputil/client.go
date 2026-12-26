package httputil

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

const maxCachedTransports = 16

var ErrBlockedHost = errors.New("access to private or loopback network address is blocked")

type transportKey struct {
	proxyURL       string
	allowPrivateIP bool
}

var (
	transportMu      sync.Mutex
	transportCache   = make(map[transportKey]*http.Transport)
	lookupIPFunc     = net.LookupIP
	lookupIPAddrFunc = net.DefaultResolver.LookupIPAddr
)

// ClientOptions controls safe outbound HTTP client behavior.
type ClientOptions struct {
	ProxyURL       string
	Timeout        time.Duration
	AllowPrivateIP bool
}

// NormalizeProxyURL validates and normalizes a proxy URL string (prepending http:// if scheme is omitted).
func NormalizeProxyURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 512 || strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", errors.New("proxy url format invalid or too long")
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "http://" + trimmed
	}
	pu, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid proxy url: %w", err)
	}
	scheme := strings.ToLower(pu.Scheme)
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return "", fmt.Errorf("unsupported proxy scheme %q", pu.Scheme)
	}
	if pu.Host == "" || pu.Hostname() == "" {
		return "", errors.New("proxy url missing host")
	}
	if portStr := pu.Port(); portStr != "" {
		port, pErr := strconv.Atoi(portStr)
		if pErr != nil || port < 1 || port > 65535 {
			return "", fmt.Errorf("invalid proxy port %q", portStr)
		}
	}
	pu.Scheme = scheme
	return pu.String(), nil
}

func getOrCreateTransport(opts ClientOptions) (*http.Transport, error) {
	rawProxy, err := NormalizeProxyURL(opts.ProxyURL)
	if err != nil {
		return nil, err
	}
	key := transportKey{proxyURL: rawProxy, allowPrivateIP: opts.AllowPrivateIP}

	transportMu.Lock()
	defer transportMu.Unlock()
	if tr, ok := transportCache[key]; ok {
		return tr, nil
	}

	baseDialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	var dialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	if opts.AllowPrivateIP {
		dialContext = baseDialer.DialContext
	} else {
		dialContext = safeDialContext(baseDialer)
	}

	transport := &http.Transport{
		DialContext:           dialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   6,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	if rawProxy != "" {
		pu, err := url.Parse(rawProxy)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy url: %w", err)
		}
		switch strings.ToLower(pu.Scheme) {
		case "http", "https":
			// Allow dialing the admin-configured LAN/local proxy itself; target URLs are still checked by ValidateURL & CheckRedirect.
			transport.Proxy = http.ProxyURL(pu)
			transport.DialContext = baseDialer.DialContext
		case "socks5", "socks5h":
			var auth *proxy.Auth
			if pu.User != nil {
				pwd, _ := pu.User.Password()
				auth = &proxy.Auth{
					User:     pu.User.Username(),
					Password: pwd,
				}
			}
			socksDialer, err := proxy.SOCKS5("tcp", pu.Host, auth, baseDialer)
			if err != nil {
				return nil, fmt.Errorf("socks5 dialer: %w", err)
			}
			dialWithProxy := func(ctx context.Context, network, addr string) (net.Conn, error) {
				if !opts.AllowPrivateIP {
					host, _, splitErr := net.SplitHostPort(addr)
					if splitErr != nil {
						return nil, splitErr
					}
					if vErr := validateHostForProxy(host); vErr != nil {
						return nil, vErr
					}
				}
				if ctxDialer, ok := socksDialer.(proxy.ContextDialer); ok {
					return ctxDialer.DialContext(ctx, network, addr)
				}
				return socksDialer.Dial(network, addr)
			}
			transport.DialContext = dialWithProxy
		default:
			return nil, fmt.Errorf("unsupported proxy scheme %q", pu.Scheme)
		}
	}

	if len(transportCache) >= maxCachedTransports {
		for k, tr := range transportCache {
			tr.CloseIdleConnections()
			delete(transportCache, k)
			if len(transportCache) < maxCachedTransports {
				break
			}
		}
	}
	transportCache[key] = transport
	return transport, nil
}

// CloseIdleConnections closes idle HTTP/TLS connections across all cached outbound transports.
func CloseIdleConnections() {
	transportMu.Lock()
	snapshot := make([]*http.Transport, 0, len(transportCache))
	for _, tr := range transportCache {
		snapshot = append(snapshot, tr)
	}
	transportMu.Unlock()
	for _, tr := range snapshot {
		tr.CloseIdleConnections()
	}
}

type proxyHostCheckRoundTripper struct {
	base http.RoundTripper
}

func (rt proxyHostCheckRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("missing request url")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("unsupported url scheme %q", scheme)
	}
	if err := validateHostForProxy(req.URL.Hostname()); err != nil {
		return nil, err
	}
	return rt.base.RoundTrip(req)
}

// NewClient builds an HTTP client supporting HTTP/HTTPS/SOCKS5 proxies and SSRF IP filtering, reusing pooled transports.
func NewClient(opts ClientOptions) (*http.Client, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 25 * time.Second
	}
	transport, err := getOrCreateTransport(opts)
	if err != nil {
		return nil, err
	}

	var rt http.RoundTripper = transport
	if !opts.AllowPrivateIP && strings.TrimSpace(opts.ProxyURL) != "" {
		// Validate the initial hop as well so proxied callers cannot bypass SSRF checks before redirects.
		rt = proxyHostCheckRoundTripper{base: transport}
	}

	client := &http.Client{
		Transport: rt,
		Timeout:   opts.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 8 {
				return errors.New("stopped after 8 redirects")
			}
			scheme := strings.ToLower(req.URL.Scheme)
			if scheme != "http" && scheme != "https" {
				return fmt.Errorf("unsupported redirect scheme %q", scheme)
			}
			if !opts.AllowPrivateIP {
				if strings.TrimSpace(opts.ProxyURL) != "" {
					return validateHostForProxy(req.URL.Hostname())
				}
				return ValidateHost(req.URL.Hostname(), false)
			}
			return nil
		},
	}
	return client, nil
}

// ValidateURL checks scheme and resolves host to block private/loopback IPs when allowPrivate is false.
func ValidateURL(rawURL string, allowPrivate bool) (*url.URL, error) {
	return parseAndValidateURL(rawURL, allowPrivate, false)
}

// IsPublicStaticURL reports whether rawURL is an http/https URL whose host passes static private/internal blocking without DNS lookup.
func IsPublicStaticURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	return validateHostStatic(u.Hostname()) == nil
}

// ValidateURLForProxy checks scheme and blocks private/loopback/internal hosts when allowPrivate is false,
// allowing public FQDNs whose local DNS resolution fails to be resolved remotely by a configured proxy.
func ValidateURLForProxy(rawURL string, allowPrivate bool) (*url.URL, error) {
	return parseAndValidateURL(rawURL, allowPrivate, true)
}

func parseAndValidateURL(rawURL string, allowPrivate, forProxy bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("unsupported url scheme %q", u.Scheme)
	}
	if u.Hostname() == "" {
		return nil, errors.New("missing host")
	}
	if !allowPrivate {
		var hErr error
		if forProxy {
			hErr = validateHostForProxy(u.Hostname())
		} else {
			hErr = ValidateHost(u.Hostname(), false)
		}
		if hErr != nil {
			return nil, hErr
		}
	}
	return u, nil
}

func normalizeHost(host string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
}

func isAllNumericLabels(h string) bool {
	parts := strings.Split(h, ".")
	if len(parts) == 0 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		if _, err := strconv.ParseUint(part, 0, 64); err != nil {
			return false
		}
	}
	return true
}

func validateHostStatic(host string) error {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return errors.New("empty host")
	}
	if strings.Contains(trimmed, "%") {
		return ErrBlockedHost
	}
	h := normalizeHost(trimmed)
	if h == "" || h == "localhost" ||
		h == "metadata" ||
		h == "metadata.google.internal" ||
		h == "host.docker.internal" ||
		h == "gateway.docker.internal" ||
		strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".localdomain") ||
		strings.HasSuffix(h, ".internal") ||
		strings.HasSuffix(h, ".home.arpa") ||
		strings.HasSuffix(h, ".lan") ||
		strings.HasSuffix(h, ".home") ||
		strings.HasSuffix(h, ".corp") ||
		strings.HasSuffix(h, ".intranet") ||
		strings.HasSuffix(h, ".svc") ||
		strings.HasSuffix(h, ".cluster.local") {
		return ErrBlockedHost
	}
	if ip := net.ParseIP(h); ip != nil {
		if isPrivateOrSpecialIP(ip) {
			return ErrBlockedHost
		}
		return nil
	}
	if !strings.Contains(h, ".") || isAllNumericLabels(h) {
		return ErrBlockedHost
	}
	return nil
}

func validateHostForProxy(host string) error {
	if err := validateHostStatic(host); err != nil {
		return err
	}
	h := normalizeHost(host)
	if net.ParseIP(h) != nil {
		return nil
	}
	ips, err := lookupIPFunc(h)
	if err != nil {
		// Local DNS may fail or be poisoned in container environments; defer resolution to the proxy.
		return nil
	}
	for _, ip := range ips {
		if isBlockedResolvedIP(ip) {
			return ErrBlockedHost
		}
	}
	return nil
}

// ValidateHost resolves a hostname/IP and rejects private/loopback/link-local addresses.
func ValidateHost(host string, allowPrivate bool) error {
	if allowPrivate {
		return nil
	}
	if err := validateHostStatic(host); err != nil {
		return err
	}
	h := normalizeHost(host)
	if net.ParseIP(h) != nil {
		return nil
	}
	ips, err := lookupIPFunc(h)
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return errors.New("no ip resolved")
	}
	for _, ip := range ips {
		if isBlockedResolvedIP(ip) {
			return ErrBlockedHost
		}
	}
	return nil
}

func safeDialContext(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip := net.ParseIP(host); ip != nil {
			if isPrivateOrSpecialIP(ip) {
				return nil, ErrBlockedHost
			}
			return dialer.DialContext(ctx, network, addr)
		}
		ips, err := lookupIPAddrFunc(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, ipAddr := range ips {
			if isBlockedResolvedIP(ipAddr.IP) {
				return nil, ErrBlockedHost
			}
		}
		var lastErr error
		for _, ipAddr := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, fmt.Errorf("failed to connect to %s: %w", addr, lastErr)
		}
		return nil, fmt.Errorf("failed to connect to %s", addr)
	}
}

var (
	_, fakeIPv4CIDR, _ = net.ParseCIDR("198.18.0.0/15")
	blockedCIDRs       = mustParseCIDRs(
		"0.0.0.0/8",
		"100.64.0.0/10",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"64:ff9b::/96",
		"2001:db8::/32",
		"2002::/16",
	)
)

// isBlockedResolvedIP allows RFC 2544 benchmarking space (198.18.0.0/15) only when returned
// by DNS resolution for a hostname, so transparent proxies (Fake-IP TUN) work while direct
// IP literals in that block remain rejected by isPrivateOrSpecialIP.
func isBlockedResolvedIP(ip net.IP) bool {
	if ip != nil {
		if ip4 := ip.To4(); ip4 != nil && fakeIPv4CIDR != nil && fakeIPv4CIDR.Contains(ip4) {
			return false
		}
	}
	return isPrivateOrSpecialIP(ip)
}

func mustParseCIDRs(cidrs ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		_, ipNet, err := net.ParseCIDR(c)
		if err == nil {
			out = append(out, ipNet)
		}
	}
	return out
}

func isPrivateOrSpecialIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if !ip.IsGlobalUnicast() {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, cidr := range blockedCIDRs {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

// SafeExternalURL returns rawURL only if it parses as a valid http/https URL, otherwise empty string.
func SafeExternalURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	s := strings.ToLower(u.Scheme)
	if (s != "http" && s != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}
