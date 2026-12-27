package clash

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

func TestValidateSubscriptionURL(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"https://sub.example.com/clash?token=abc&flag=1", "https://sub.example.com/clash?token=abc&flag=1", false},
		{"  http://192.168.1.10:25500/sub  ", "http://192.168.1.10:25500/sub", false},
		{"", "", true},
		{"file:///etc/passwd", "", true},
		{"ftp://example.com/sub", "", true},
		{"https://sub.example.com/a\nb", "", true},
		{"https:///nohost", "", true},
	}
	for _, tc := range cases {
		got, err := ValidateSubscriptionURL(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ValidateSubscriptionURL(%q) expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("ValidateSubscriptionURL(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestRenderConfigYAMLEscaping(t *testing.T) {
	subURL := `https://sub.example.com/api/v1/client/subscribe?token=abc&flag=clash#my"sub`
	secret := `s3cr3t"key`
	yamlOut, err := renderConfigYAML(renderConfigParams{
		mixedPort:      17890,
		ep:             controllerEndpoint{apiPort: 19090, secret: secret},
		subURL:         subURL,
		intervalHours:  24,
		mode:           ModeRule,
		directRules:    []string{"cn.example.com", "1.2.3.0/24"},
		proxyRules:     []string{"blog.example.org"},
		includeCNRules: true,
	})
	if err != nil {
		t.Fatalf("renderConfigYAML error: %v", err)
	}
	if !strings.Contains(yamlOut, "mixed-port: 17890") || !strings.Contains(yamlOut, "external-controller: 127.0.0.1:19090") {
		t.Fatalf("missing expected ports in rendered yaml:\n%s", yamlOut)
	}
	if !strings.Contains(yamlOut, "mode: rule\n") || !strings.Contains(yamlOut, "name: FALLBACK\n") || !strings.Contains(yamlOut, "- FALLBACK\n") {
		t.Fatalf("expected rule mode and FALLBACK group in rendered yaml:\n%s", yamlOut)
	}
	if !strings.Contains(yamlOut, "cn_domain:\n") || !strings.Contains(yamlOut, "cn_ip:\n") || !strings.Contains(yamlOut, "format: mrs\n") {
		t.Fatalf("expected CN mrs rule-providers in rendered yaml:\n%s", yamlOut)
	}
	if strings.Contains(yamlOut, "GEOIP,") {
		t.Fatalf("rendered yaml must not depend on legacy MMDB GEOIP rules:\n%s", yamlOut)
	}
	if !strings.Contains(yamlOut, `interval: 86400`) {
		t.Fatalf("expected interval 86400, got:\n%s", yamlOut)
	}
	if !strings.Contains(yamlOut, `token=abc\u0026flag=clash#my\"sub`) && !strings.Contains(yamlOut, `token=abc&flag=clash#my\"sub`) {
		t.Fatalf("expected properly quoted url in yaml:\n%s", yamlOut)
	}
	// Verify rule precedence: custom direct -> custom proxy -> private CIDR -> CN ruleset -> MATCH,PROXY.
	idxDirect := strings.Index(yamlOut, "DOMAIN-SUFFIX,cn.example.com,DIRECT")
	idxProxy := strings.Index(yamlOut, "DOMAIN-SUFFIX,blog.example.org,PROXY")
	idxPrivate := strings.Index(yamlOut, "IP-CIDR,127.0.0.0/8,DIRECT,no-resolve")
	idxCNDom := strings.Index(yamlOut, "RULE-SET,cn_domain,DIRECT")
	idxCNIP := strings.Index(yamlOut, "RULE-SET,cn_ip,DIRECT")
	idxMatch := strings.Index(yamlOut, "MATCH,PROXY")
	if idxDirect < 0 || idxProxy <= idxDirect || idxPrivate <= idxProxy || idxCNDom <= idxPrivate || idxCNIP <= idxCNDom || idxMatch <= idxCNIP {
		t.Fatalf("unexpected rule precedence order:\n%s", yamlOut)
	}
}

func TestNormalizeModeAndCustomRules(t *testing.T) {
	for _, tc := range []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", ModeRule, false},
		{"RULE", ModeRule, false},
		{"global", ModeGlobal, false},
		{"Direct", ModeDirect, false},
		{"script", "", true},
	} {
		got, err := NormalizeMode(tc.in)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Fatalf("NormalizeMode(%q) = (%q, %v), want (%q, err=%v)", tc.in, got, err, tc.want, tc.wantErr)
		}
	}

	norm, tokens, err := NormalizeCustomRules("# comment\n  .SubStack.COM \n1.2.3.4\n10.20.0.0/16\n2001:db8::/32\nsubstack.com\n")
	if err != nil {
		t.Fatalf("NormalizeCustomRules valid failed: %v", err)
	}
	wantTokens := []string{"substack.com", "1.2.3.4/32", "10.20.0.0/16", "2001:db8::/32"}
	if strings.Join(tokens, ",") != strings.Join(wantTokens, ",") {
		t.Fatalf("got tokens %v, want %v (norm=%q)", tokens, wantTokens, norm)
	}

	for _, bad := range []string{
		"bad domain",
		"example.com,DIRECT",
		"example.com:443",
		"localhost",
		"-bad.com",
		"foo\n\"injected",
	} {
		if bad == "foo\n\"injected" {
			// Ensure quote injection fails line validation.
			if _, _, err := NormalizeCustomRules(bad); err == nil {
				t.Fatalf("expected error for invalid rule %q", bad)
			}
			continue
		}
		if _, _, err := NormalizeCustomRules(bad); err == nil {
			t.Fatalf("expected error for invalid rule %q", bad)
		}
	}
}

func TestInternalClashKeysIsolatedFromSettings(t *testing.T) {
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	if err := store.SetInternalSetting(ctx, SettingClashEnabled, "true"); err != nil {
		t.Fatalf("SetInternalSetting enabled: %v", err)
	}
	if err := store.SetInternalSetting(ctx, SettingClashSubURL, "https://secret-sub.example.com/token"); err != nil {
		t.Fatalf("SetInternalSetting sub url: %v", err)
	}
	if err := store.SetInternalSetting(ctx, SettingClashMode, ModeRule); err != nil {
		t.Fatalf("SetInternalSetting mode: %v", err)
	}
	if err := store.SetInternalSetting(ctx, SettingClashDirectRules, "example.cn"); err != nil {
		t.Fatalf("SetInternalSetting direct rules: %v", err)
	}

	userSettings, err := store.GetEffectiveSettings(ctx, 1, false)
	if err != nil {
		t.Fatalf("GetEffectiveSettings non-admin: %v", err)
	}
	adminSettings, err := store.GetEffectiveSettings(ctx, 1, true)
	if err != nil {
		t.Fatalf("GetEffectiveSettings admin: %v", err)
	}
	for _, m := range []map[string]string{userSettings, adminSettings} {
		for _, k := range []string{SettingClashSubURL, SettingClashEnabled, SettingClashMode, SettingClashDirectRules} {
			if _, ok := m[k]; ok {
				t.Fatalf("internal clash key %q leaked into GetEffectiveSettings", k)
			}
		}
		if _, ok := m[SettingClashEnabled]; ok {
			t.Fatalf("internal clash_enabled leaked into GetEffectiveSettings")
		}
	}
}

func TestServiceLifecycleWithMockControllerAndWrapper(t *testing.T) {
	var mu sync.Mutex
	selected := "AUTO"
	refreshedCount := 0
	delayTested := false

	ctrlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/version":
			_, _ = w.Write([]byte(`{"version":"v1.19.35"}`))
		case r.Method == http.MethodPut && r.URL.Path == "/providers/proxies/sub":
			refreshedCount++
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/proxies/PROXY":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "PROXY",
				"now":  selected,
				"all":  []string{"AUTO", "HK-01", "JP-01", "DIRECT"},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/proxies/PROXY":
			var body struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			selected = body.Name
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/proxies":
			hkDelay := 0
			jpDelay := 0
			if delayTested {
				hkDelay = 62
				jpDelay = 115
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxies": map[string]any{
					"AUTO":  map[string]any{"name": "AUTO", "type": "URLTest", "history": []any{}},
					"HK-01": map[string]any{"name": "HK-01", "type": "Trojan", "history": []map[string]int{{"delay": hkDelay}}},
					"JP-01": map[string]any{"name": "JP-01", "type": "Vless", "history": []map[string]int{{"delay": jpDelay}}},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/group/PROXY/delay":
			delayTested = true
			_ = json.NewEncoder(w).Encode(map[string]int{"HK-01": 62, "JP-01": 115})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ctrlSrv.Close()

	var ctrlPort int
	if _, err := fmt.Sscanf(ctrlSrv.Listener.Addr().String(), "127.0.0.1:%d", &ctrlPort); err != nil {
		t.Fatalf("parse mock controller port: %v", err)
	}

	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Create a tiny shell script pretending to be mihomo -v / -d <dir> -f <config>.
	fakeBin := filepath.Join(t.TempDir(), "fake-mihomo")
	script := `#!/bin/sh
if [ "$1" = "-v" ]; then
  echo "Mihomo Meta v1.19.35 test"
  exit 0
fi
trap 'exit 0' TERM INT
while true; do sleep 1; done
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake mihomo: %v", err)
	}
	t.Setenv("FEEDWEIR_MIHOMO_BIN", fakeBin)

	svc := NewService(store, dataDir)
	defer func() { _ = svc.Close() }()

	// Point internal controller calls after start to mock controller via direct status test helper,
	// and verify waitForReady rejects when mock script doesn't bind the random apiPort OR succeed when bound.
	// Here let's verify binary resolution & version & disabled config update cleanly first:
	ctx := context.Background()
	st := svc.GetStatus(ctx)
	if !st.BinaryFound || !strings.Contains(st.Version, "Mihomo Meta v1.19.35") {
		t.Fatalf("expected binary resolved, got %+v", st)
	}

	enabled := false
	subURL := "https://sub.example.com/clash"
	st, err = svc.UpdateConfig(ctx, ConfigPatch{Enabled: &enabled, SubscriptionURL: &subURL})
	if err != nil {
		t.Fatalf("UpdateConfig disabled failed: %v", err)
	}
	if st.Enabled || st.Running || svc.ActiveProxyURL() != "" {
		t.Fatalf("expected disabled/stopped state, got %+v proxy=%q", st, svc.ActiveProxyURL())
	}

	// Test node population & delay/select directly against ctrlSrv
	svc.mu.Lock()
	svc.running = true
	svc.ep = controllerEndpoint{apiPort: ctrlPort}
	svc.mixedPort = 17890
	svc.setRuntimeRoutingState("http://127.0.0.1:17890", ModeRule, true)
	svc.mu.Unlock()

	if svc.ActiveProxyURL() != "http://127.0.0.1:17890" {
		t.Fatalf("expected ActiveProxyURL http://127.0.0.1:17890, got %q", svc.ActiveProxyURL())
	}

	st, err = svc.TestDelays(ctx)
	if err != nil {
		t.Fatalf("TestDelays failed: %v", err)
	}
	if len(st.Nodes) != 3 || st.Nodes[1].Delay != 62 {
		t.Fatalf("expected nodes with delays, got %+v", st.Nodes)
	}

	st, err = svc.SelectNode(ctx, "JP-01")
	if err != nil {
		t.Fatalf("SelectNode failed: %v", err)
	}
	if st.SelectedNode != "JP-01" || st.ActiveNode != "JP-01" {
		t.Fatalf("expected JP-01 active/selected, got %+v", st)
	}
}

func TestLimitedBufferLargeWrite(t *testing.T) {
	buf := &limitedBuffer{max: 8192}
	payload := strings.Repeat("x", 12288)
	n, err := buf.Write([]byte(payload))
	if err != nil {
		t.Fatalf("limitedBuffer.Write error: %v", err)
	}
	if n != len(payload) {
		t.Fatalf("limitedBuffer.Write returned %d, want full %d to satisfy io.Writer contract", n, len(payload))
	}
	if gotLen := len(buf.String()); gotLen != 8192 {
		t.Fatalf("expected retained buffer len 8192, got %d", gotLen)
	}
	// Also test io.Copy draining a >8KB chunk without triggering io.ErrShortWrite.
	if _, err := io.Copy(buf, strings.NewReader(strings.Repeat("y", 10000))); err != nil {
		t.Fatalf("io.Copy into limitedBuffer failed: %v", err)
	}
}

func TestHelperMihomoProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_MIHOMO") != "1" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "-v" {
			fmt.Println("Mihomo Meta v1.19.35 helper")
			os.Exit(0)
		}
		if a == "-f" && i+1 < len(args) {
			raw, err := os.ReadFile(args[i+1])
			if err != nil {
				os.Exit(2)
			}
			var ctrlAddr, secret string
			for _, line := range strings.Split(string(raw), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "external-controller:") {
					ctrlAddr = strings.TrimSpace(strings.TrimPrefix(line, "external-controller:"))
				} else if strings.HasPrefix(line, "secret:") {
					_ = json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "secret:"))), &secret)
				}
			}
			if ctrlAddr == "" {
				os.Exit(3)
			}
			ln, err := net.Listen("tcp", ctrlAddr)
			if err != nil {
				os.Exit(4)
			}
			var mu sync.Mutex
			selected := "AUTO"
			globalSelected := "DIRECT"
			curMode := ModeRule
			mux := http.NewServeMux()
			authWrap := func(next http.HandlerFunc) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					if secret != "" && r.Header.Get("Authorization") != "Bearer "+secret {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					next(w, r)
				}
			}
			mux.HandleFunc("/version", authWrap(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"version":"v1.19.35"}`))
			}))
			mux.HandleFunc("/configs", authWrap(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method == http.MethodPatch {
					var body struct {
						Mode string `json:"mode"`
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					curMode = body.Mode
					w.WriteHeader(http.StatusNoContent)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"mode": curMode})
			}))
			mux.HandleFunc("/providers/proxies/sub", authWrap(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))
			mux.HandleFunc("/proxies/GLOBAL", authWrap(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method == http.MethodPut {
					var body struct {
						Name string `json:"name"`
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					globalSelected = body.Name
					w.WriteHeader(http.StatusNoContent)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"name": "GLOBAL", "now": globalSelected})
			}))
			mux.HandleFunc("/proxies/PROXY", authWrap(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method == http.MethodPut {
					var body struct {
						Name string `json:"name"`
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					selected = body.Name
					w.WriteHeader(http.StatusNoContent)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"name": "PROXY",
					"now":  selected,
					"all":  []string{"AUTO", "HK-01", "JP-01", "DIRECT"},
				})
			}))
			mux.HandleFunc("/proxies", authWrap(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"proxies": map[string]any{
						"AUTO":  map[string]any{"name": "AUTO", "type": "URLTest", "history": []any{}},
						"HK-01": map[string]any{"name": "HK-01", "type": "Trojan", "history": []map[string]int{{"delay": 55}}},
						"JP-01": map[string]any{"name": "JP-01", "type": "Vless", "history": []map[string]int{{"delay": 102}}},
					},
				})
			}))
			mux.HandleFunc("/group/PROXY/delay", authWrap(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]int{"HK-01": 55, "JP-01": 102})
			}))
			srv := &http.Server{Handler: mux}
			go func() { _ = srv.Serve(ln) }()

			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
			<-sigCh
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx)
			os.Exit(0)
		}
	}
	os.Exit(1)
}

func TestRealSubprocessLifecycle(t *testing.T) {
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	wrapperBin := filepath.Join(t.TempDir(), "mihomo-helper")
	wrapperScript := fmt.Sprintf("#!/bin/sh\nGO_WANT_HELPER_MIHOMO=1 exec %q -test.run=^TestHelperMihomoProcess$ -- \"$@\"\n", os.Args[0])
	if err := os.WriteFile(wrapperBin, []byte(wrapperScript), 0o755); err != nil {
		t.Fatalf("write helper wrapper: %v", err)
	}
	t.Setenv("FEEDWEIR_MIHOMO_BIN", wrapperBin)

	// Pre-seed dummy CN ruleset files so TestRealSubprocessLifecycle runs deterministically offline.
	rulesDir := filepath.Join(dataDir, "mihomo", "rules")
	if err := os.MkdirAll(rulesDir, 0o700); err != nil {
		t.Fatalf("mkdir rules dir: %v", err)
	}
	dummyMRS := []byte(strings.Repeat("M", 256))
	for _, fn := range []string{"geosite-cn.mrs", "geoip-cn.mrs"} {
		if err := os.WriteFile(filepath.Join(rulesDir, fn), dummyMRS, 0o600); err != nil {
			t.Fatalf("seed dummy rule %s: %v", fn, err)
		}
	}

	svc := NewService(store, dataDir)
	defer func() { _ = svc.Close() }()

	ctx := context.Background()
	enabled := true
	subURL := "https://sub.example.com/clash?token=helper"
	hours := 8
	st, err := svc.UpdateConfig(ctx, ConfigPatch{
		Enabled:             &enabled,
		SubscriptionURL:     &subURL,
		UpdateIntervalHours: &hours,
	})
	if err != nil {
		t.Fatalf("UpdateConfig enabled failed: %v", err)
	}
	if !st.Running || svc.ActiveProxyURL() == "" || !strings.HasPrefix(st.ProxyURL, "http://127.0.0.1:") {
		t.Fatalf("expected running clash with proxy_url, got %+v active=%q", st, svc.ActiveProxyURL())
	}
	if st.Mode != ModeRule || !st.RouteAll || !st.CNRulesReady || !svc.ShouldRouteAll() {
		t.Fatalf("expected default rule mode & ShouldRouteAll=true & CNRulesReady=true, got %+v routeAll=%v", st, svc.ShouldRouteAll())
	}
	if len(st.Nodes) != 3 || st.LastUpdatedAt == "" {
		t.Fatalf("expected populated nodes and LastUpdatedAt, got %+v", st)
	}

	// Capture child PID to assert mode hot-switching does NOT restart the subprocess.
	svc.mu.Lock()
	initialPID := svc.cmd.Process.Pid
	svc.mu.Unlock()

	globalMode := ModeGlobal
	st, err = svc.UpdateConfig(ctx, ConfigPatch{Mode: &globalMode})
	if err != nil || st.Mode != ModeGlobal || !svc.ShouldRouteAll() {
		t.Fatalf("hot switch to global failed: %v %+v", err, st)
	}
	svc.mu.Lock()
	if svc.cmd == nil || svc.cmd.Process.Pid != initialPID {
		svc.mu.Unlock()
		t.Fatalf("expected mode hot-switch to keep child PID %d without restart", initialPID)
	}
	svc.mu.Unlock()

	directMode := ModeDirect
	st, err = svc.UpdateConfig(ctx, ConfigPatch{Mode: &directMode})
	if err != nil || st.Mode != ModeDirect || svc.ShouldRouteAll() || svc.ActiveProxyURL() != "" || !svc.IsDirectOverride() || st.ProxyURL == "" {
		t.Fatalf("hot switch to direct failed: err=%v st=%+v active=%q routeAll=%v direct=%v", err, st, svc.ActiveProxyURL(), svc.ShouldRouteAll(), svc.IsDirectOverride())
	}
	ruleMode := ModeRule
	st, err = svc.UpdateConfig(ctx, ConfigPatch{Mode: &ruleMode})
	if err != nil || st.Mode != ModeRule || !svc.ShouldRouteAll() || svc.IsDirectOverride() {
		t.Fatalf("hot switch back to rule failed: %v %+v", err, st)
	}

	// Verify UpdateConfig(selected_node) while running hot-selects the node via controller API.
	jpNode := "JP-01"
	st, err = svc.UpdateConfig(ctx, ConfigPatch{SelectedNode: &jpNode})
	if err != nil || st.ActiveNode != "JP-01" || st.SelectedNode != "JP-01" {
		t.Fatalf("UpdateConfig(SelectedNode=JP-01) failed: err=%v st=%+v", err, st)
	}

	st, err = svc.SelectNode(ctx, "HK-01")
	if err != nil || st.ActiveNode != "HK-01" || st.SelectedNode != "HK-01" {
		t.Fatalf("SelectNode HK-01 failed: %v %+v", err, st)
	}
	if got := store.GetSetting(ctx, SettingClashSelectedNode); got != "HK-01" {
		t.Fatalf("expected persisted selected node HK-01, got %q", got)
	}

	st, err = svc.TestDelays(ctx)
	if err != nil || st.Nodes[1].Delay != 55 {
		t.Fatalf("TestDelays failed: %v %+v", err, st)
	}

	// Verify disabling & clearing subscription removes config.yaml & providers/sub.yaml and resets last_updated_at.
	subYAML := filepath.Join(dataDir, "mihomo", "providers", "sub.yaml")
	_ = os.WriteFile(subYAML, []byte("proxies: []\n"), 0o600)
	disabled := false
	emptySub := ""
	st, err = svc.UpdateConfig(ctx, ConfigPatch{Enabled: &disabled, SubscriptionURL: &emptySub})
	if err != nil || st.Running || st.LastUpdatedAt != "" {
		t.Fatalf("expected clean stop & cleared LastUpdatedAt, got err=%v st=%+v", err, st)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "mihomo", "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("expected config.yaml to be deleted when cleared/disabled, got err=%v", err)
	}
	if _, err := os.Stat(subYAML); !os.IsNotExist(err) {
		t.Fatalf("expected providers/sub.yaml to be deleted on sub clear, got err=%v", err)
	}

	// Verify Close cleanly stops subprocess and clears active proxy URL.
	if err := svc.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if svc.ActiveProxyURL() != "" || svc.IsDirectOverride() {
		t.Fatalf("expected empty ActiveProxyURL and false IsDirectOverride after Close, got %q / %v", svc.ActiveProxyURL(), svc.IsDirectOverride())
	}
	_ = strconv.Itoa(1)
}

func TestStartupCrashDoesNotCascadeRestart(t *testing.T) {
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	countFile := filepath.Join(t.TempDir(), "launches.txt")
	fakeBin := filepath.Join(t.TempDir(), "crash-mihomo")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = \"-v\" ]; then\n  echo \"Mihomo Meta test\"\n  exit 0\nfi\necho 1 >> %q\nexit 1\n", countFile)
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatalf("write crashing binary: %v", err)
	}
	t.Setenv("FEEDWEIR_MIHOMO_BIN", fakeBin)

	svc := NewService(store, dataDir)
	defer func() { _ = svc.Close() }()

	// Seed rules so ensureCNRulesets doesn't do network lookups.
	rulesDir := svc.rulesDir()
	_ = os.MkdirAll(rulesDir, 0o700)
	dummy := []byte(strings.Repeat("M", 256))
	_ = os.WriteFile(filepath.Join(rulesDir, "geosite-cn.mrs"), dummy, 0o600)
	_ = os.WriteFile(filepath.Join(rulesDir, "geoip-cn.mrs"), dummy, 0o600)

	enabled := true
	subURL := "https://sub.example.com/clash"
	if _, err := svc.UpdateConfig(context.Background(), ConfigPatch{Enabled: &enabled, SubscriptionURL: &subURL}); err == nil {
		t.Fatalf("expected startup crash error from UpdateConfig")
	}

	// Wait a short window and verify watchProcess did NOT schedule background cascade restarts.
	time.Sleep(250 * time.Millisecond)
	raw, _ := os.ReadFile(countFile)
	launches := strings.Count(string(raw), "\n")
	if launches != 1 {
		t.Fatalf("expected exactly 1 launch on immediate startup crash (no cascade retry), got %d", launches)
	}
}

func TestModeGlobalErrorAndMemoryEnv(t *testing.T) {
	ctrlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/proxies/GLOBAL":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer ctrlSrv.Close()

	var ctrlPort int
	_, _ = fmt.Sscanf(ctrlSrv.Listener.Addr().String(), "127.0.0.1:%d", &ctrlPort)

	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	svc := NewService(store, dataDir)
	defer func() { _ = svc.Close() }()

	if err := svc.callSelectGroup(context.Background(), controllerEndpoint{apiPort: ctrlPort}, "GLOBAL", "PROXY"); err == nil {
		t.Fatalf("expected callSelectGroup to return error on HTTP 500")
	}

	t.Setenv("GOMEMLIMIT", "380MiB")
	t.Setenv("FEEDWEIR_MIHOMO_GOMEMLIMIT", "")
	t.Setenv("FEEDWEIR_MIHOMO_GOGC", "")
	env := childMihomoEnv()
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "GOMEMLIMIT=48MiB") || strings.Contains(joined, "GOMEMLIMIT=380MiB") {
		t.Fatalf("expected childMihomoEnv to override GOMEMLIMIT=48MiB, got %v", env)
	}
	if !strings.Contains(joined, "GOGC=25") {
		t.Fatalf("expected childMihomoEnv to set GOGC=25, got %v", env)
	}

	t.Setenv("FEEDWEIR_MIHOMO_GOMEMLIMIT", "64MiB")
	t.Setenv("FEEDWEIR_MIHOMO_GOGC", "40")
	customEnv := strings.Join(childMihomoEnv(), "\n")
	if !strings.Contains(customEnv, "GOMEMLIMIT=64MiB") || !strings.Contains(customEnv, "GOGC=40") {
		t.Fatalf("expected custom Mihomo env overrides, got %s", customEnv)
	}

	rendered, err := renderConfigYAML(renderConfigParams{
		mixedPort:     7890,
		ep:            controllerEndpoint{apiPort: 9090, secret: "test-secret"},
		subURL:        "https://example.com/sub.yaml",
		intervalHours: 12,
		mode:          ModeRule,
	})
	if err != nil {
		t.Fatalf("renderConfigYAML: %v", err)
	}
	for _, want := range []string{
		"find-process-mode: off",
		"store-selected: false",
		"store-fake-ip: false",
		"lazy: true",
		"interval: 1800",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("expected rendered mihomo config to contain %q, got:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "interval: 300") {
		t.Fatalf("did not expect interval: 300 in rendered mihomo config:\n%s", rendered)
	}
}

func TestCNRulesetSyncAndInstallBinaryVerification(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// 1. Test ensureCNRulesets download via proxy & offline failure fallback.
	mrsPayload := []byte(strings.Repeat("R", 512))
	var proxyHits atomic.Int32
	ruleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		switch r.URL.Path {
		case "/geosite-cn.mrs", "/geoip-cn.mrs":
			_, _ = w.Write(mrsPayload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ruleSrv.Close()

	svc := NewService(store, dataDir)
	defer func() { _ = svc.Close() }()
	svc.allowInsecureCNForTest = true
	svc.cnSeedDir = filepath.Join(t.TempDir(), "nonexistent-seed")
	svc.cnRuleAssets = []cnRuleAsset{
		{fileName: "geosite-cn.mrs", urls: []string{ruleSrv.URL + "/geosite-cn.mrs"}},
		{fileName: "geoip-cn.mrs", urls: []string{ruleSrv.URL + "/geoip-cn.mrs"}},
	}

	if ok := svc.ensureCNRulesets(ctx, []string{ruleSrv.URL}); !ok || proxyHits.Load() == 0 {
		t.Fatalf("expected ensureCNRulesets to succeed via mock proxy/server, ok=%v hits=%d", ok, proxyHits.Load())
	}

	// 2. Test InstallBinary asset selection, valid SHA256 + `-v` execution check, and bad SHA256 rejection.
	validScript := []byte("#!/bin/sh\necho \"Mihomo Meta v1.19.35\"\n")
	var gzValid bytes.Buffer
	zw := gzip.NewWriter(&gzValid)
	_, _ = zw.Write(validScript)
	_ = zw.Close()
	sumValid := sha256.Sum256(gzValid.Bytes())
	digestValid := "sha256:" + hex.EncodeToString(sumValid[:])

	var serveDigest string
	var dlPath atomic.Value
	assetName := fmt.Sprintf("mihomo-%s-%s-v1.19.35.gz", runtime.GOOS, runtime.GOARCH)
	instSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.19.35",
				"assets": []map[string]string{
					{"name": fmt.Sprintf("mihomo-%s-%s-v3-v1.19.35.gz", runtime.GOOS, runtime.GOARCH), "browser_download_url": "http://" + r.Host + "/dl/v3.gz", "digest": serveDigest},
					{"name": assetName, "browser_download_url": "http://" + r.Host + "/dl/base.gz", "digest": serveDigest},
				},
			})
		case "/dl/base.gz", "/dl/v3.gz":
			dlPath.Store(r.URL.Path)
			_, _ = w.Write(gzValid.Bytes())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer instSrv.Close()

	svc.allowInsecureInstallerForTest = true
	svc.releaseAPIURL = instSrv.URL + "/releases/latest"

	// Bad SHA256 must fail cleanly and leave zero binaries or .tmp leftovers.
	serveDigest = "sha256:" + strings.Repeat("0", 64)
	if _, err := svc.InstallBinary(ctx, ""); err == nil || !strings.Contains(err.Error(), "SHA256") {
		t.Fatalf("expected SHA256 mismatch error, got %v", err)
	}
	if entries, _ := os.ReadDir(svc.binDir); len(entries) != 0 {
		t.Fatalf("expected no binary or temp file left after failed SHA256, got %v", entries)
	}

	// Valid SHA256 picks base asset (not -v3) and passes `-v` check.
	serveDigest = digestValid
	st, err := svc.InstallBinary(ctx, "")
	if err != nil {
		t.Fatalf("InstallBinary valid failed: %v", err)
	}
	if dlPath.Load() != "/dl/base.gz" || !st.BinaryFound || !strings.Contains(st.Version, "Mihomo Meta v1.19.35") {
		t.Fatalf("unexpected InstallBinary result: dl=%v st=%+v", dlPath.Load(), st)
	}
}

func TestServiceCircuitBreakerStopsFastCrashLoop(t *testing.T) {
	if os.Getenv("FEEDWEIR_CLASH_FAKE_CRASH_HELPER") == "1" {
		countFile := os.Getenv("FEEDWEIR_CLASH_COUNT_FILE")
		var args []string
		afterSep := false
		for _, a := range os.Args[1:] {
			if !afterSep {
				if a == "--" {
					afterSep = true
				}
				continue
			}
			args = append(args, a)
		}
		if len(args) == 1 && args[0] == "-v" {
			fmt.Println("Mihomo Meta v1.19.35 fake-crash")
			os.Exit(0)
		}
		if countFile != "" {
			f, err := os.OpenFile(countFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err == nil {
				_, _ = f.WriteString("1\n")
				_ = f.Close()
			}
		}
		cfgPath := ""
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "-f" {
				cfgPath = args[i+1]
				break
			}
		}
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			os.Exit(2)
		}
		apiAddr := ""
		for _, line := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "external-controller:") {
				apiAddr = strings.TrimSpace(strings.TrimPrefix(trimmed, "external-controller:"))
				break
			}
		}
		ln, err := net.Listen("tcp", apiAddr)
		if err != nil {
			os.Exit(3)
		}
		versionHit := make(chan struct{}, 1)
		mux := http.NewServeMux()
		mux.HandleFunc("/version", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"version":"v1.19.35"}`))
			select {
			case versionHit <- struct{}{}:
			default:
			}
		})
		mux.HandleFunc("/providers/proxies/sub", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})
		srv := &http.Server{Handler: mux}
		go func() {
			_ = srv.Serve(ln)
		}()
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
		// Wait until waitForReady observes /version (or fallback timeout) so tests never flap under CPU contention.
		select {
		case <-versionHit:
		case <-time.After(8 * time.Second):
		case <-sigCh:
			_ = srv.Close()
			os.Exit(0)
		}
		select {
		case <-time.After(120 * time.Millisecond):
			fmt.Fprintln(os.Stderr, "simulated post-ready crash")
			_ = srv.Close()
			os.Exit(1)
		case <-sigCh:
			_ = srv.Close()
			os.Exit(0)
		}
	}

	dataDir := t.TempDir()
	store, err := db.Open(dataDir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	countFile := filepath.Join(t.TempDir(), "launches.log")
	wrapper := filepath.Join(t.TempDir(), "fake-crash-mihomo")
	script := fmt.Sprintf("#!/bin/sh\nFEEDWEIR_CLASH_FAKE_CRASH_HELPER=1 FEEDWEIR_CLASH_COUNT_FILE=%s exec %s -test.run=^TestServiceCircuitBreakerStopsFastCrashLoop$ -- \"$@\"\n",
		strconv.Quote(countFile), strconv.Quote(os.Args[0]))
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatalf("write wrapper: %v", err)
	}
	t.Setenv("FEEDWEIR_MIHOMO_BIN", wrapper)

	svc := NewService(store, dataDir)
	svc.stableUptimeForTest = 5 * time.Second
	svc.retryBackoffForTest = 20 * time.Millisecond
	svc.cnSeedDir = t.TempDir()
	defer func() { _ = svc.Close() }()

	ctx := context.Background()
	enabled := true
	subURL := "https://sub.example.com/clash"
	if _, err := svc.UpdateConfig(ctx, ConfigPatch{Enabled: &enabled, SubscriptionURL: &subURL}); err != nil {
		t.Fatalf("UpdateConfig enabled failed: %v", err)
	}

	wantLaunches := 1 + maxUnexpectedRetries
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(countFile)
		lines := strings.Fields(string(raw))
		if len(lines) >= wantLaunches && !svc.GetStatus(ctx).Running {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	// Wait extra window to confirm automatic restarts actually stopped.
	time.Sleep(350 * time.Millisecond)

	raw, _ := os.ReadFile(countFile)
	gotLaunches := len(strings.Fields(string(raw)))
	if gotLaunches != wantLaunches {
		t.Fatalf("expected circuit breaker to stop at %d launches, got %d", wantLaunches, gotLaunches)
	}
	st := svc.GetStatus(ctx)
	if st.Running {
		t.Fatalf("expected service stopped after circuit breaker trip, got running=true")
	}
	if strings.TrimSpace(st.LastError) == "" {
		t.Fatalf("expected non-empty LastError after post-ready crashes")
	}

	// Verify explicit manual start (RefreshSubscription) resets retryCount and launches cleanly again.
	beforeRecovery := gotLaunches
	if _, err := svc.RefreshSubscription(ctx); err != nil {
		t.Fatalf("RefreshSubscription recovery after circuit breaker failed: %v", err)
	}
	// Wait for the recovered run + retries to finish tripping again (1 + maxUnexpectedRetries).
	deadline2 := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline2) {
		raw2, _ := os.ReadFile(countFile)
		if len(strings.Fields(string(raw2))) >= beforeRecovery+wantLaunches && !svc.GetStatus(ctx).Running {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	time.Sleep(350 * time.Millisecond)
	raw2, _ := os.ReadFile(countFile)
	gotAfterRecovery := len(strings.Fields(string(raw2))) - beforeRecovery
	if gotAfterRecovery != wantLaunches {
		t.Fatalf("expected recovery run to reset retryCount and allow %d launches, got %d", wantLaunches, gotAfterRecovery)
	}
}
