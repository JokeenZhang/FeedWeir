package httputil

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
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
