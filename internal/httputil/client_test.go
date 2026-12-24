package httputil

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidateURLAndRedirectBlocksPrivateIPs(t *testing.T) {
	for _, bad := range []string{
		"http://127.0.0.1/a",
		"http://localhost/a",
		"http://10.0.0.1/a",
		"http://172.16.0.1/a",
		"http://192.168.1.1/a",
		"http://100.64.0.1/a",
		"http://0.1.2.3/a",
		"http://169.254.169.254/a",
		"http://198.18.1.177/feed",
		"ftp://example.com/a",
	} {
		if _, err := ValidateURL(bad, false); err == nil {
			t.Fatalf("expected ValidateURL to reject %s", bad)
		}
	}

	if _, err := ValidateURL("https://93.184.216.34/feed.xml", false); err != nil {
		t.Fatalf("expected public IP allowed, got %v", err)
	}

	// Verify CheckRedirect blocks redirect to loopback
	client, err := NewClient(ClientOptions{AllowPrivateIP: false})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8080/internal", nil)
	viaReq, _ := http.NewRequest(http.MethodGet, "https://93.184.216.34/start", nil)
	if err := client.CheckRedirect(req, []*http.Request{viaReq}); err == nil {
		t.Fatalf("expected CheckRedirect to block redirect to 127.0.0.1")
	}

	// Verify SafeExternalURL rejects javascript/data schemes
	if SafeExternalURL("javascript:alert(1)") != "" || SafeExternalURL("data:text/html,<script>") != "" {
		t.Fatalf("expected dangerous scheme rejected")
	}
	if SafeExternalURL("https://example.com/post") == "" {
		t.Fatalf("expected valid https URL preserved")
	}
	_ = httptest.NewRecorder()
}

func TestIsBlockedResolvedIPAllowsFakeIPOnly(t *testing.T) {
	if isBlockedResolvedIP(net.ParseIP("198.18.1.177")) {
		t.Fatalf("expected DNS-resolved Fake-IP 198.18.1.177 to be allowed")
	}
	for _, blocked := range []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.1",
		"169.254.169.254",
		"100.64.0.1",
		"fc00::1",
	} {
		if !isBlockedResolvedIP(net.ParseIP(blocked)) {
			t.Fatalf("expected %s to remain blocked even when DNS-resolved", blocked)
		}
	}
}

func TestValidateURLForProxy(t *testing.T) {
	origLookup := lookupIPFunc
	t.Cleanup(func() { lookupIPFunc = origLookup })

	lookupIPFunc = func(host string) ([]net.IP, error) {
		switch host {
		case "blocked-dns.example.com":
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		case "resolves-loopback.example.com":
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		case "resolves-ula.example.com":
			return []net.IP{net.ParseIP("fc00::1")}, nil
		default:
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		}
	}

	for _, bad := range []string{
		"http://localhost/feed.xml",
		"http://sub.localhost/feed.xml",
		"http://nas.local/feed.xml",
		"http://host.docker.internal/feed.xml",
		"http://test.home.arpa/feed.xml",
		"http://rsshub/feed.xml",
		"http://127.0.0.1/feed.xml",
		"http://127.0.0.1./feed.xml",
		"http://192.168.1.1/feed.xml",
		"http://169.254.169.254/latest/meta-data",
		"http://169.254.169.254./latest/meta-data",
		"http://localhost./feed.xml",
		"http://0177.0.0.1/feed.xml",
		"http://127.1/feed.xml",
		"http://0x7f.0.0.1/feed.xml",
		"http://[::1]/feed.xml",
		"http://[fe80::1%25en0]/feed.xml",
		"http://198.18.1.177/feed.xml",
		"https://resolves-loopback.example.com/feed.xml",
		"https://resolves-ula.example.com/feed.xml",
		"ftp://example.com/feed.xml",
	} {
		if _, err := ValidateURLForProxy(bad, false); err == nil {
			t.Fatalf("expected ValidateURLForProxy to reject %s", bad)
		}
	}

	if _, err := ValidateURLForProxy("https://blocked-dns.example.com/feed.xml", false); err != nil {
		t.Fatalf("expected unresolvable public FQDN to be allowed for proxy, got %v", err)
	}
	if _, err := ValidateURLForProxy("https://93.184.216.34/feed.xml", false); err != nil {
		t.Fatalf("expected public IP literal to be allowed for proxy, got %v", err)
	}
	for _, badDirect := range []string{"http://127.0.0.1./a", "http://localhost./a"} {
		if _, err := ValidateURL(badDirect, false); !errors.Is(err, ErrBlockedHost) {
			t.Fatalf("expected ValidateURL to reject %s with ErrBlockedHost, got %v", badDirect, err)
		}
	}
}

func TestProxyCheckRedirectAndSOCKS5FailClosed(t *testing.T) {
	origLookup := lookupIPFunc
	t.Cleanup(func() { lookupIPFunc = origLookup })
	lookupIPFunc = func(host string) ([]net.IP, error) {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}

	proxyClient, err := NewClient(ClientOptions{
		ProxyURL:       "http://127.0.0.1:7890",
		AllowPrivateIP: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	viaReq, _ := http.NewRequest(http.MethodGet, "https://example.com/start", nil)
	for _, badTarget := range []string{"http://127.0.0.1./internal", "http://rsshub/internal"} {
		req, _ := http.NewRequest(http.MethodGet, badTarget, nil)
		if err := proxyClient.CheckRedirect(req, []*http.Request{viaReq}); !errors.Is(err, ErrBlockedHost) {
			t.Fatalf("expected proxy CheckRedirect to block %s, got %v", badTarget, err)
		}
	}
	okReq, _ := http.NewRequest(http.MethodGet, "https://blocked-dns.example.com/next", nil)
	if err := proxyClient.CheckRedirect(okReq, []*http.Request{viaReq}); err != nil {
		t.Fatalf("expected proxy CheckRedirect to allow unresolvable public FQDN, got %v", err)
	}

	socksTr, err := getOrCreateTransport(ClientOptions{
		ProxyURL:       "socks5h://127.0.0.1:1080",
		AllowPrivateIP: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, badAddr := range []string{"127.0.0.1:80", "127.0.0.1.:80", "rsshub:1200"} {
		if _, err := socksTr.DialContext(context.Background(), "tcp", badAddr); !errors.Is(err, ErrBlockedHost) {
			t.Fatalf("expected socks5 DialContext to reject %s with ErrBlockedHost, got %v", badAddr, err)
		}
	}
	if _, err := socksTr.DialContext(context.Background(), "tcp", "invalid-no-port"); err == nil {
		t.Fatalf("expected socks5 DialContext to fail closed on malformed addr")
	}

	// Internal/container/metadata hosts must be blocked for proxy mode even without local DNS resolution.
	for _, internalHost := range []string{
		"http://host.docker.internal/api",
		"http://gateway.docker.internal/api",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://nas.lan/secret",
		"http://service.cluster.local/metrics",
		"http://169.254.169.254/latest/meta-data/",
	} {
		if _, err := ValidateURLForProxy(internalHost, false); !errors.Is(err, ErrBlockedHost) {
			t.Fatalf("expected ValidateURLForProxy to block %s, got %v", internalHost, err)
		}
		if _, err := proxyClient.Get(internalHost); !errors.Is(err, ErrBlockedHost) {
			t.Fatalf("expected proxied NewClient initial hop to block %s, got %v", internalHost, err)
		}
	}
}

func TestSafeDialContextPreservesErrorAndBlocksLoopback(t *testing.T) {
	origLookupAddr := lookupIPAddrFunc
	t.Cleanup(func() { lookupIPAddrFunc = origLookupAddr })

	lookupIPAddrFunc = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "loopback.example.com":
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		case "unreachable.example.com":
			return []net.IPAddr{{IP: net.ParseIP("198.18.1.177")}}, nil
		default:
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
	}

	dial := safeDialContext(&net.Dialer{Timeout: 50 * time.Millisecond})

	if _, err := dial(context.Background(), "tcp", "loopback.example.com:80"); !errors.Is(err, ErrBlockedHost) {
		t.Fatalf("expected ErrBlockedHost for resolved loopback, got %v", err)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := dial(canceledCtx, "tcp", "unreachable.example.com:443")
	if err == nil {
		t.Fatalf("expected dial error on canceled context")
	}
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "failed to connect to unreachable.example.com:443") {
		t.Fatalf("expected wrapped underlying dial error, got %v", err)
	}
}

func TestNormalizeProxyURL(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "", want: ""},
		{in: "   ", want: ""},
		{in: "192.168.1.2:7890", want: "http://192.168.1.2:7890"},
		{in: "http://127.0.0.1:7890", want: "http://127.0.0.1:7890"},
		{in: "HTTPS://proxy.example.com:8443", want: "https://proxy.example.com:8443"},
		{in: "socks5://user:pass@127.0.0.1:1080", want: "socks5://user:pass@127.0.0.1:1080"},
		{in: "socks5h://mihomo:7891", want: "socks5h://mihomo:7891"},
		{in: "ftp://127.0.0.1:21", wantErr: true},
		{in: "http://127.0.0.1:99999", wantErr: true},
		{in: "http://:7890", wantErr: true},
		{in: "http://127.0.0.1:7890\r\nX-Inject: 1", wantErr: true},
		{in: strings.Repeat("a", 520), wantErr: true},
	}
	for _, tc := range cases {
		got, err := NormalizeProxyURL(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("expected error for %q, got %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("NormalizeProxyURL(%q) unexpected err: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeProxyURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTransportCacheBounded(t *testing.T) {
	transportMu.Lock()
	for k, tr := range transportCache {
		tr.CloseIdleConnections()
		delete(transportCache, k)
	}
	transportMu.Unlock()

	for i := 0; i < maxCachedTransports+10; i++ {
		_, err := getOrCreateTransport(ClientOptions{
			ProxyURL:       fmt.Sprintf("http://127.0.0.1:%d", 18000+i),
			AllowPrivateIP: false,
		})
		if err != nil {
			t.Fatalf("getOrCreateTransport(%d): %v", i, err)
		}
	}

	transportMu.Lock()
	size := len(transportCache)
	transportMu.Unlock()
	if size > maxCachedTransports {
		t.Fatalf("expected transportCache len <= %d, got %d", maxCachedTransports, size)
	}
}

func TestCloseIdleConnections(t *testing.T) {
	transportMu.Lock()
	for k, tr := range transportCache {
		tr.CloseIdleConnections()
		delete(transportCache, k)
	}
	transportMu.Unlock()

	// Safe when transport cache is empty.
	CloseIdleConnections()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	client, err := NewClient(ClientOptions{AllowPrivateIP: true, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	_ = resp.Body.Close()

	CloseIdleConnections()
}
