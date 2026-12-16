package applog

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestRedactURL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "   ", want: ""},
		{name: "proxy with credentials", in: "http://alice:s3cr3t@10.0.0.2:7890", want: "http://10.0.0.2:7890"},
		{name: "feed url with token query and path", in: "https://rsshub.example.com/twitter/user/foo?key=secret123&limit=20#frag", want: "https://rsshub.example.com"},
		{name: "socks5h proxy with userinfo", in: "socks5h://user:pass@proxy.local:1080/", want: "socks5h://proxy.local:1080"},
		{name: "malformed userinfo with @", in: "http://u:p@ss@proxy.local:7890/v1/scrape?api_key=xyz", want: "http://proxy.local:7890"},
		{name: "host port without scheme", in: "192.168.1.2:7890", want: "http://192.168.1.2:7890"},
		{name: "invalid string", in: "not a url", want: "[redacted-url]"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactURL(tc.in); got != tc.want {
				t.Fatalf("RedactURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRedactErrorAndString(t *testing.T) {
	err := errors.New(`Get "https://secret.example.com/private/feed.xml?token=SUPERSECRET&sig=999": proxyconnect tcp: http://alice:MyPass123@10.0.0.5:7890: dial tcp 10.0.0.5:7890: i/o timeout`)
	got := RedactError(err)

	for _, forbidden := range []string{"SUPERSECRET", "999", "alice", "MyPass123", "/private/feed.xml"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("redacted error still contains %q: %s", forbidden, got)
		}
	}
	if !strings.Contains(got, "https://secret.example.com") {
		t.Fatalf("expected scheme://host preserved in %q", got)
	}
	if !strings.Contains(got, "http://10.0.0.5:7890") {
		t.Fatalf("expected proxy host preserved in %q", got)
	}

	headerLeak := `Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig; Cookie: a=1; feedweir_session=sess12345; renderer_token=rtok999; api_key=abc999; Basic dXNlcjpwYXNz; {"password":"json-pw","username":"json-user","rawQuery":"x=1&y=2"}; password="quoted-pw" token='quoted-tok' request_cookie="c1=v1; c2=v2" username=free-alice raw_query=a=1&b=2&sig=xyz rawquery=foo=bar&token=baz`
	clean := RedactString(headerLeak)
	for _, forbidden := range []string{"eyJhbGciOiJIUzI1NiJ9", "a=1", "sess12345", "rtok999", "abc999", "dXNlcjpwYXNz", "json-pw", "json-user", "x=1", "y=2", "quoted-pw", "quoted-tok", "c1=v1", "c2=v2", "free-alice", "b=2", "sig=xyz", "foo=bar", "baz"} {
		if strings.Contains(clean, forbidden) {
			t.Fatalf("RedactString leaked %q in %q", forbidden, clean)
		}
	}

	ipv6Err := RedactString("connect tcp http://[2001:db8::1] failed")
	if !strings.Contains(ipv6Err, "http://[2001:db8::1]") {
		t.Fatalf("expected bare IPv6 URL preserved, got %q", ipv6Err)
	}

	longStack := strings.Repeat("frame\n", 250)
	redactedStack := RedactStack(longStack)
	if len(redactedStack) <= 600 || len(redactedStack) > 2100 {
		t.Fatalf("expected RedactStack to preserve >512 bytes up to ~2048, got len=%d", len(redactedStack))
	}

	longInput := strings.Repeat("x", 700)
	truncated := RedactString(longInput)
	if !strings.HasSuffix(truncated, "...(truncated)") || len(truncated) > 540 {
		t.Fatalf("unexpected truncation result: len=%d suffix=%v", len(truncated), strings.HasSuffix(truncated, "...(truncated)"))
	}
}

func TestRedactIP(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "192.168.1.45:52311", want: "192.168.1.*"},
		{in: "10.0.2.8", want: "10.0.2.*"},
		{in: "[::ffff:172.16.0.9]:8080", want: "172.16.0.*"},
		{in: "[2001:db8:85a3::8a2e:370:7334]:443", want: "2001:0db8::*"},
		{in: "bad-ip", want: "[redacted-ip]"},
		{in: "", want: ""},
	}
	for _, tc := range cases {
		if got := RedactIP(tc.in); got != tc.want {
			t.Fatalf("RedactIP(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLoggerReplaceAttrAndFormats(t *testing.T) {
	var buf bytes.Buffer
	logger := Init("info", "json", &buf)

	logger.Debug("hidden debug message", "detail", "skip")
	if buf.Len() != 0 {
		t.Fatalf("expected debug message to be filtered at info level, got %s", buf.String())
	}

	logger.Warn("login failed",
		"username", "alice",
		"password", "hunter2",
		"token", "raw-tok",
		"renderer_token", "rtok",
		"request_cookie", "rcook",
		"raw_query", []byte("token=byte-secret"),
		"RawQuery", "a=1&token=rawq-secret",
		"secret", map[string]string{"k": "map-secret"},
		"has_cookie", true,
		"error", `Get "https://sub.example.com/feed?token=secret": EOF`,
		"raw_err", errors.New(`dial https://raw.example.com/p?sig=rawsig`),
		"stack", strings.Repeat("goroutine 1 [running]:\n", 45),
	)

	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatalf("invalid json log line: %v (%s)", err, buf.String())
	}
	for _, k := range []string{"username", "password", "token", "renderer_token", "request_cookie", "raw_query", "RawQuery", "secret"} {
		if record[k] != "[REDACTED]" {
			t.Fatalf("expected %s=[REDACTED], got %v", k, record[k])
		}
	}
	if stackStr, _ := record["stack"].(string); len(stackStr) <= 512 {
		t.Fatalf("expected stack attr >512 bytes when under 2048, got len=%d", len(stackStr))
	}
	if record["has_cookie"] != true {
		t.Fatalf("expected boolean has_cookie=true preserved, got %v", record["has_cookie"])
	}
	errStr, _ := record["error"].(string)
	if strings.Contains(errStr, "secret") || !strings.Contains(errStr, "https://sub.example.com") {
		t.Fatalf("unexpected error redaction: %q", errStr)
	}
	rawErrStr, _ := record["raw_err"].(string)
	if strings.Contains(rawErrStr, "rawsig") || !strings.Contains(rawErrStr, "https://raw.example.com") {
		t.Fatalf("unexpected raw error redaction: %q", rawErrStr)
	}

	buf.Reset()
	stdLog := StdErrorLogger("http")
	stdLog.Printf("http: error serving https://proxy.example.com/secret?token=abc")
	if strings.Contains(buf.String(), "token=abc") || strings.Contains(buf.String(), "/secret") {
		t.Fatalf("StdErrorLogger leaked sensitive msg: %s", buf.String())
	}

	buf.Reset()
	textLogger := Init("info", "text", &buf)
	textLogger.Info("text check", "username", "text-alice", "host", "https://feed.example.com")
	textOut := buf.String()
	if strings.Contains(textOut, "text-alice") || !strings.Contains(textOut, "username=[REDACTED]") {
		t.Fatalf("unexpected text format output: %s", textOut)
	}
}
