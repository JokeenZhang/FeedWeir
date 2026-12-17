package clash

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
	yamlOut, err := renderConfigYAML(17890, 19090, secret, subURL, 24)
	if err != nil {
		t.Fatalf("renderConfigYAML error: %v", err)
	}
	if !strings.Contains(yamlOut, "mixed-port: 17890") || !strings.Contains(yamlOut, "external-controller: 127.0.0.1:19090") {
		t.Fatalf("missing expected ports in rendered yaml:\n%s", yamlOut)
	}
	if strings.Contains(yamlOut, "GEOIP") {
		t.Fatalf("rendered yaml must not depend on GeoIP MMDB:\n%s", yamlOut)
	}
	if !strings.Contains(yamlOut, `interval: 86400`) {
		t.Fatalf("expected interval 86400, got:\n%s", yamlOut)
	}
	if !strings.Contains(yamlOut, `token=abc\u0026flag=clash#my\"sub`) && !strings.Contains(yamlOut, `token=abc&flag=clash#my\"sub`) {
		t.Fatalf("expected properly quoted url in yaml:\n%s", yamlOut)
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

	userSettings, err := store.GetEffectiveSettings(ctx, 1, false)
	if err != nil {
		t.Fatalf("GetEffectiveSettings non-admin: %v", err)
	}
	adminSettings, err := store.GetEffectiveSettings(ctx, 1, true)
	if err != nil {
		t.Fatalf("GetEffectiveSettings admin: %v", err)
	}
	for _, m := range []map[string]string{userSettings, adminSettings} {
		if _, ok := m[SettingClashSubURL]; ok {
			t.Fatalf("internal clash key leaked into GetEffectiveSettings")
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
	svc.apiPort = ctrlPort
	svc.mixedPort = 17890
	svc.setActiveProxyURL("http://127.0.0.1:17890")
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
			mux.HandleFunc("/providers/proxies/sub", authWrap(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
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
	if len(st.Nodes) != 3 || st.LastUpdatedAt == "" {
		t.Fatalf("expected populated nodes and LastUpdatedAt, got %+v", st)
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

	// Verify Close cleanly stops subprocess and clears active proxy URL.
	if err := svc.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if svc.ActiveProxyURL() != "" {
		t.Fatalf("expected empty ActiveProxyURL after Close, got %q", svc.ActiveProxyURL())
	}
	_ = strconv.Itoa(1)
}
