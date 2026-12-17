package clash

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
)

const (
	SettingClashEnabled       = "clash_enabled"
	SettingClashSubURL        = "clash_subscription_url"
	SettingClashIntervalHours = "clash_update_interval_hours"
	SettingClashSelectedNode  = "clash_selected_node"
	SettingClashMode          = "clash_mode"
	SettingClashRouteAll      = "clash_route_all"
	SettingClashDirectRules   = "clash_direct_rules"
	SettingClashProxyRules    = "clash_proxy_rules"

	ModeRule   = "rule"
	ModeGlobal = "global"
	ModeDirect = "direct"

	defaultIntervalHours = 12
	minIntervalHours     = 1
	maxIntervalHours     = 168
	maxCustomRules       = 200
	defaultDelayTestURL  = "https://cp.cloudflare.com/generate_204"
	maxUnexpectedRetries = 3

	cnRulesSeedDir         = "/usr/local/share/feedweir/rules"
	cnDomainRulePrimaryURL = "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo/geosite/cn.mrs"
	cnDomainRuleBackupURL  = "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/cn.mrs"
	cnIPRulePrimaryURL     = "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo/geoip/cn.mrs"
	cnIPRuleBackupURL      = "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geoip/cn.mrs"
)

// Config represents persisted built-in Clash settings.
type Config struct {
	Enabled             bool
	SubscriptionURL     string
	UpdateIntervalHours int
	SelectedNode        string
	Mode                string
	RouteAll            bool
	DirectRules         string
	ProxyRules          string
}

// ConfigPatch holds partial configuration updates from the admin API.
type ConfigPatch struct {
	Enabled             *bool   `json:"enabled"`
	SubscriptionURL     *string `json:"subscription_url"`
	UpdateIntervalHours *int    `json:"update_interval_hours"`
	SelectedNode        *string `json:"selected_node"`
	Mode                *string `json:"mode"`
	RouteAll            *bool   `json:"route_all"`
	DirectRules         *string `json:"direct_rules"`
	ProxyRules          *string `json:"proxy_rules"`
}

// NodeInfo describes a proxy node reported by the Mihomo controller API.
type NodeInfo struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Delay int    `json:"delay"`
}

// Status describes runtime state, binary detection, and node inventory for built-in Clash.
type Status struct {
	Enabled             bool       `json:"enabled"`
	Running             bool       `json:"running"`
	BinaryFound         bool       `json:"binary_found"`
	BinaryPath          string     `json:"binary_path,omitempty"`
	Version             string     `json:"version,omitempty"`
	SubscriptionURL     string     `json:"subscription_url"`
	UpdateIntervalHours int        `json:"update_interval_hours"`
	Mode                string     `json:"mode"`
	RouteAll            bool       `json:"route_all"`
	DirectRules         string     `json:"direct_rules"`
	ProxyRules          string     `json:"proxy_rules"`
	CNRulesReady        bool       `json:"cn_rules_ready"`
	ProxyURL            string     `json:"proxy_url,omitempty"`
	SelectedNode        string     `json:"selected_node"`
	ActiveNode          string     `json:"active_node,omitempty"`
	Nodes               []NodeInfo `json:"nodes"`
	LastUpdatedAt       string     `json:"last_updated_at,omitempty"`
	LastError           string     `json:"last_error,omitempty"`
}

var (
	// ErrInvalidConfig indicates caller-supplied Clash settings failed validation.
	ErrInvalidConfig = errors.New("invalid clash configuration")
	// ErrNotRunning indicates an operation requires built-in Clash to be enabled and running.
	ErrNotRunning = errors.New("clash service is not running")
	// ErrUnsupportedPlatform indicates automatic Mihomo binary install is unavailable for this OS/arch.
	ErrUnsupportedPlatform = errors.New("unsupported platform for automatic binary installation")
	// ErrServiceClosed indicates the Clash service is shutting down.
	ErrServiceClosed = errors.New("clash service is closed")
)

type sentinelError struct {
	sentinel error
	msg      string
}

func (e *sentinelError) Error() string { return e.msg }
func (e *sentinelError) Unwrap() error { return e.sentinel }

func wrapSentinel(sentinel error, msg string) error {
	return &sentinelError{sentinel: sentinel, msg: msg}
}

type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	if origLen == 0 {
		return 0, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if origLen >= b.max {
		b.buf.Reset()
		if _, err := b.buf.Write(p[origLen-b.max:]); err != nil {
			return 0, err
		}
		return origLen, nil
	}
	if b.buf.Len()+origLen > b.max {
		overflow := b.buf.Len() + origLen - b.max
		cur := b.buf.Bytes()
		b.buf.Reset()
		b.buf.Write(cur[overflow:])
	}
	if _, err := b.buf.Write(p); err != nil {
		return 0, err
	}
	return origLen, nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

// Service manages an isolated loopback Mihomo (Clash Meta) core subprocess and its configuration.
type Service struct {
	store      *db.Store
	dataDir    string
	workDir    string
	binDir     string
	baseCtx    context.Context
	baseCancel context.CancelFunc

	// opMu serializes lifecycle transitions (start, stop, update config, install binary, close).
	// Lock ordering invariant: always acquire opMu before mu; never acquire opMu while holding mu.
	opMu sync.Mutex

	mu            sync.Mutex
	cmd           *exec.Cmd
	doneCh        chan struct{}
	procEpoch     uint64
	mixedPort     int
	apiPort       int
	secret        string
	running       bool
	closing       bool
	retryCount    int
	lastUpdatedAt string
	lastError     string
	cachedBin     string
	cachedVersion string
	localHTTP     *http.Client

	activeMu       sync.RWMutex
	activeProxyURL string
	activeRouteAll bool
}

// NewService constructs a Clash/Mihomo lifecycle service backed by store and dataDir.
func NewService(store *db.Store, dataDir string) *Service {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "./data"
	}
	workDir := filepath.Join(dataDir, "mihomo")
	baseCtx, baseCancel := context.WithCancel(context.Background())
	return &Service{
		store:      store,
		dataDir:    dataDir,
		workDir:    workDir,
		binDir:     filepath.Join(workDir, "bin"),
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
		localHTTP: &http.Client{
			Timeout:   0,
			Transport: &http.Transport{Proxy: nil},
		},
	}
}

func (s *Service) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

// ValidateSubscriptionURL checks that raw is a valid http:// or https:// URL without control characters.
func ValidateSubscriptionURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", wrapSentinel(ErrInvalidConfig, "订阅链接不能为空")
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", wrapSentinel(ErrInvalidConfig, "订阅链接包含非法控制字符")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", &sentinelError{sentinel: ErrInvalidConfig, msg: fmt.Sprintf("订阅链接格式无效: %v", err)}
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", wrapSentinel(ErrInvalidConfig, "订阅链接仅支持 http:// 或 https://")
	}
	if strings.TrimSpace(parsed.Host) == "" {
		return "", wrapSentinel(ErrInvalidConfig, "订阅链接缺少域名或主机")
	}
	return trimmed, nil
}

func clampIntervalHours(h int) int {
	if h <= 0 {
		return defaultIntervalHours
	}
	if h < minIntervalHours {
		return minIntervalHours
	}
	if h > maxIntervalHours {
		return maxIntervalHours
	}
	return h
}

// NormalizeMode validates and normalizes built-in Clash routing mode (`rule`, `global`, or `direct`).
func NormalizeMode(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return ModeRule, nil
	}
	switch trimmed {
	case ModeRule, ModeGlobal, ModeDirect:
		return trimmed, nil
	default:
		return "", wrapSentinel(ErrInvalidConfig, "代理模式仅支持 rule / global / direct")
	}
}

func isValidRuleDomain(d string) bool {
	if len(d) == 0 || len(d) > 253 || !strings.Contains(d, ".") {
		return false
	}
	labels := strings.Split(d, ".")
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return false
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}

// NormalizeCustomRules validates and normalizes newline-separated domains, IPs, or CIDRs.
func NormalizeCustomRules(raw string) (string, []string, error) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	tokens := make([]string, 0, len(lines))
	seen := make(map[string]bool)
	for _, line := range lines {
		entry := strings.TrimSpace(line)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		if len(tokens) >= maxCustomRules {
			return "", nil, wrapSentinel(ErrInvalidConfig, fmt.Sprintf("自定义分流规则最多支持 %d 条", maxCustomRules))
		}
		if strings.ContainsAny(entry, " \t\r\n\x00'\",\\;") {
			return "", nil, wrapSentinel(ErrInvalidConfig, fmt.Sprintf("自定义分流规则格式无效: %s", entry))
		}
		var norm string
		if _, ipNet, err := net.ParseCIDR(entry); err == nil && ipNet != nil {
			norm = ipNet.String()
		} else if ip := net.ParseIP(entry); ip != nil {
			if v4 := ip.To4(); v4 != nil {
				norm = v4.String() + "/32"
			} else {
				norm = ip.String() + "/128"
			}
		} else {
			if strings.Contains(entry, ":") {
				return "", nil, wrapSentinel(ErrInvalidConfig, fmt.Sprintf("自定义分流规则格式无效: %s", entry))
			}
			dom := strings.ToLower(strings.TrimPrefix(entry, "."))
			if !isValidRuleDomain(dom) {
				return "", nil, wrapSentinel(ErrInvalidConfig, fmt.Sprintf("自定义分流规则格式无效: %s", entry))
			}
			norm = dom
		}
		if seen[norm] {
			continue
		}
		seen[norm] = true
		tokens = append(tokens, norm)
	}
	return strings.Join(tokens, "\n"), tokens, nil
}

// LoadConfig reads persisted Clash settings from the internal settings store.
func (s *Service) LoadConfig(ctx context.Context) Config {
	enabled := strings.EqualFold(strings.TrimSpace(s.store.GetSetting(ctx, SettingClashEnabled)), "true")
	subURL := strings.TrimSpace(s.store.GetSetting(ctx, SettingClashSubURL))
	intervalHours, _ := strconv.Atoi(strings.TrimSpace(s.store.GetSetting(ctx, SettingClashIntervalHours)))
	selectedNode := strings.TrimSpace(s.store.GetSetting(ctx, SettingClashSelectedNode))
	mode, err := NormalizeMode(s.store.GetSetting(ctx, SettingClashMode))
	if err != nil {
		mode = ModeRule
	}
	routeAll := !strings.EqualFold(strings.TrimSpace(s.store.GetSetting(ctx, SettingClashRouteAll)), "false")
	directNorm, _, dErr := NormalizeCustomRules(s.store.GetSetting(ctx, SettingClashDirectRules))
	if dErr != nil {
		directNorm = ""
	}
	proxyNorm, _, pErr := NormalizeCustomRules(s.store.GetSetting(ctx, SettingClashProxyRules))
	if pErr != nil {
		proxyNorm = ""
	}
	return Config{
		Enabled:             enabled,
		SubscriptionURL:     subURL,
		UpdateIntervalHours: clampIntervalHours(intervalHours),
		SelectedNode:        selectedNode,
		Mode:                mode,
		RouteAll:            routeAll,
		DirectRules:         directNorm,
		ProxyRules:          proxyNorm,
	}
}

// ActiveProxyURL returns the active loopback HTTP proxy URL when built-in Clash is running, or "".
func (s *Service) ActiveProxyURL() string {
	s.activeMu.RLock()
	defer s.activeMu.RUnlock()
	return s.activeProxyURL
}

// ShouldRouteAll reports whether FeedWeir should route requests directly through built-in Clash rules.
func (s *Service) ShouldRouteAll() bool {
	s.activeMu.RLock()
	defer s.activeMu.RUnlock()
	return s.activeProxyURL != "" && s.activeRouteAll
}

func (s *Service) setActiveProxyState(u string, routeAll bool) {
	s.activeMu.Lock()
	s.activeProxyURL = u
	s.activeRouteAll = u != "" && routeAll
	s.activeMu.Unlock()
}

// ResolveBinaryPath locates an executable Mihomo binary on the host or container.
func (s *Service) ResolveBinaryPath() string {
	binName := "mihomo"
	if runtime.GOOS == "windows" {
		binName = "mihomo.exe"
	}
	candidates := []string{
		strings.TrimSpace(os.Getenv("FEEDWEIR_MIHOMO_BIN")),
		filepath.Join(s.binDir, binName),
		"/usr/local/bin/mihomo",
	}
	if p, err := exec.LookPath("mihomo"); err == nil && p != "" {
		candidates = append(candidates, p)
	}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates, "/Applications/Clash Verge.app/Contents/MacOS/verge-mihomo")
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		info, err := os.Stat(c)
		if err != nil || info.IsDir() {
			continue
		}
		if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
			continue
		}
		return c
	}
	return ""
}

func (s *Service) queryBinaryVersion(ctx context.Context, bin string) string {
	if bin == "" {
		return ""
	}
	if bin == s.cachedBin && s.cachedVersion != "" {
		return s.cachedVersion
	}
	tCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tCtx, bin, "-v").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	if line != "" {
		s.cachedBin = bin
		s.cachedVersion = line
	}
	return line
}

func allocateLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || addr.Port <= 0 {
		return 0, errors.New("failed to allocate loopback port")
	}
	return addr.Port, nil
}

func randomHexSecret() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("fw_%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func formatCustomRuleLine(tok, target string) string {
	if _, ipNet, err := net.ParseCIDR(tok); err == nil && ipNet != nil {
		if ipNet.IP.To4() != nil {
			return fmt.Sprintf("  - IP-CIDR,%s,%s,no-resolve\n", ipNet.String(), target)
		}
		return fmt.Sprintf("  - IP-CIDR6,%s,%s,no-resolve\n", ipNet.String(), target)
	}
	return fmt.Sprintf("  - DOMAIN-SUFFIX,%s,%s\n", tok, target)
}

func (s *Service) rulesDir() string {
	return filepath.Join(s.workDir, "rules")
}

func (s *Service) hasCNRulesetsOnDisk() bool {
	for _, name := range []string{"geosite-cn.mrs", "geoip-cn.mrs"} {
		info, err := os.Stat(filepath.Join(s.rulesDir(), name))
		if err != nil || info.IsDir() || info.Size() <= 100 {
			return false
		}
	}
	return true
}

func copySeededFile(srcPath, dstDir, dstName string) bool {
	info, err := os.Stat(srcPath)
	if err != nil || info.IsDir() || info.Size() <= 100 || info.Size() > 32*1024*1024 {
		return false
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return false
	}
	defer src.Close()
	tmp, err := os.CreateTemp(dstDir, dstName+".*.tmp")
	if err != nil {
		return false
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	n, err := io.Copy(tmp, io.LimitReader(src, 32*1024*1024))
	closeErr := tmp.Close()
	if err != nil || closeErr != nil || n <= 100 {
		return false
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		return false
	}
	return os.Rename(tmpPath, filepath.Join(dstDir, dstName)) == nil
}

func (s *Service) ensureCNRulesets(ctx context.Context) bool {
	rulesDir := s.rulesDir()
	if err := os.MkdirAll(rulesDir, 0o700); err != nil {
		return false
	}

	type ruleAsset struct {
		fileName string
		urls     []string
	}
	assets := []ruleAsset{
		{fileName: "geosite-cn.mrs", urls: []string{cnDomainRulePrimaryURL, cnDomainRuleBackupURL}},
		{fileName: "geoip-cn.mrs", urls: []string{cnIPRulePrimaryURL, cnIPRuleBackupURL}},
	}

	fallbackProxy := strings.TrimSpace(s.store.GetSetting(ctx, "proxy_url"))
	var dlClient *http.Client
	getClient := func() *http.Client {
		if dlClient != nil {
			return dlClient
		}
		c, err := httputil.NewClient(httputil.ClientOptions{
			ProxyURL: fallbackProxy,
			Timeout:  8 * time.Second,
		})
		if err == nil {
			dlClient = c
		}
		return dlClient
	}

	for _, asset := range assets {
		dstPath := filepath.Join(rulesDir, asset.fileName)
		if info, err := os.Stat(dstPath); err == nil && !info.IsDir() && info.Size() > 100 {
			continue
		}
		if copySeededFile(filepath.Join(cnRulesSeedDir, asset.fileName), rulesDir, asset.fileName) {
			continue
		}
		client := getClient()
		if client == nil {
			continue
		}
		for _, dlURL := range asset.urls {
			reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, dlURL, nil)
			if err != nil {
				cancel()
				continue
			}
			req.Header.Set("User-Agent", "FeedWeir-Ruleset-Sync/1.0")
			resp, err := client.Do(req)
			if err != nil {
				cancel()
				continue
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				cancel()
				continue
			}
			tmp, tErr := os.CreateTemp(rulesDir, asset.fileName+".*.tmp")
			if tErr != nil {
				resp.Body.Close()
				cancel()
				continue
			}
			tmpPath := tmp.Name()
			const maxRuleBytes = 16 * 1024 * 1024
			n, copyErr := io.Copy(tmp, io.LimitReader(resp.Body, maxRuleBytes+1))
			closeErr := tmp.Close()
			resp.Body.Close()
			cancel()
			if copyErr == nil && closeErr == nil && n > 100 && n <= maxRuleBytes {
				_ = os.Chmod(tmpPath, 0o600)
				if os.Rename(tmpPath, dstPath) == nil {
					break
				}
			}
			_ = os.Remove(tmpPath)
		}
	}
	return s.hasCNRulesetsOnDisk()
}

func renderConfigYAML(mixedPort, apiPort int, secret, subURL string, intervalHours int, mode string, directRules, proxyRules []string, includeCNRules bool) (string, error) {
	cleanURL, err := ValidateSubscriptionURL(subURL)
	if err != nil {
		return "", err
	}
	normMode, err := NormalizeMode(mode)
	if err != nil {
		return "", err
	}
	intervalSec := clampIntervalHours(intervalHours) * 3600
	urlJSON, err := json.Marshal(cleanURL)
	if err != nil {
		return "", err
	}
	secretJSON, err := json.Marshal(secret)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "mixed-port: %d\n", mixedPort)
	b.WriteString("allow-lan: false\n")
	b.WriteString("bind-address: 127.0.0.1\n")
	fmt.Fprintf(&b, "mode: %s\n", normMode)
	b.WriteString("log-level: warning\n")
	b.WriteString("ipv6: false\n")
	fmt.Fprintf(&b, "external-controller: 127.0.0.1:%d\n", apiPort)
	fmt.Fprintf(&b, "secret: %s\n", string(secretJSON))
	b.WriteString("proxy-providers:\n")
	b.WriteString("  sub:\n")
	b.WriteString("    type: http\n")
	fmt.Fprintf(&b, "    url: %s\n", string(urlJSON))
	fmt.Fprintf(&b, "    interval: %d\n", intervalSec)
	b.WriteString("    path: ./providers/sub.yaml\n")
	b.WriteString("    header:\n")
	b.WriteString("      User-Agent:\n")
	b.WriteString("        - \"clash-verge/v2.2.3\"\n")
	b.WriteString("    health-check:\n")
	b.WriteString("      enable: true\n")
	fmt.Fprintf(&b, "      url: %q\n", defaultDelayTestURL)
	b.WriteString("      interval: 300\n")
	b.WriteString("proxy-groups:\n")
	b.WriteString("  - name: AUTO\n")
	b.WriteString("    type: url-test\n")
	b.WriteString("    use:\n")
	b.WriteString("      - sub\n")
	fmt.Fprintf(&b, "    url: %q\n", defaultDelayTestURL)
	b.WriteString("    interval: 300\n")
	b.WriteString("    tolerance: 50\n")
	b.WriteString("  - name: FALLBACK\n")
	b.WriteString("    type: fallback\n")
	b.WriteString("    use:\n")
	b.WriteString("      - sub\n")
	fmt.Fprintf(&b, "    url: %q\n", defaultDelayTestURL)
	b.WriteString("    interval: 300\n")
	b.WriteString("  - name: PROXY\n")
	b.WriteString("    type: select\n")
	b.WriteString("    proxies:\n")
	b.WriteString("      - AUTO\n")
	b.WriteString("      - FALLBACK\n")
	b.WriteString("      - DIRECT\n")
	b.WriteString("    use:\n")
	b.WriteString("      - sub\n")
	if includeCNRules {
		b.WriteString("rule-providers:\n")
		b.WriteString("  cn_domain:\n")
		b.WriteString("    type: http\n")
		b.WriteString("    behavior: domain\n")
		b.WriteString("    format: mrs\n")
		fmt.Fprintf(&b, "    url: %q\n", cnDomainRulePrimaryURL)
		b.WriteString("    path: ./rules/geosite-cn.mrs\n")
		b.WriteString("    interval: 86400\n")
		b.WriteString("  cn_ip:\n")
		b.WriteString("    type: http\n")
		b.WriteString("    behavior: ipcidr\n")
		b.WriteString("    format: mrs\n")
		fmt.Fprintf(&b, "    url: %q\n", cnIPRulePrimaryURL)
		b.WriteString("    path: ./rules/geoip-cn.mrs\n")
		b.WriteString("    interval: 86400\n")
	}
	b.WriteString("rules:\n")
	for _, tok := range directRules {
		b.WriteString(formatCustomRuleLine(tok, "DIRECT"))
	}
	for _, tok := range proxyRules {
		b.WriteString(formatCustomRuleLine(tok, "PROXY"))
	}
	b.WriteString("  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve\n")
	b.WriteString("  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve\n")
	b.WriteString("  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve\n")
	b.WriteString("  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve\n")
	if includeCNRules {
		b.WriteString("  - RULE-SET,cn_domain,DIRECT\n")
		b.WriteString("  - RULE-SET,cn_ip,DIRECT\n")
	}
	b.WriteString("  - MATCH,PROXY\n")
	return b.String(), nil
}

// StartFromConfig initializes and starts Mihomo on boot when enabled in DB settings.
func (s *Service) StartFromConfig(ctx context.Context) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	if s.isClosing() || ctx.Err() != nil {
		return
	}
	cfg := s.LoadConfig(ctx)
	if !cfg.Enabled || cfg.SubscriptionURL == "" {
		return
	}
	if err := s.startProcess(cfg); err != nil && !errors.Is(err, ErrServiceClosed) {
		msg := applog.RedactError(err)
		s.mu.Lock()
		s.lastError = msg
		s.mu.Unlock()
		applog.L("clash").Warn("failed to start built-in mihomo on boot", "error", msg)
	}
}

// Close gracefully terminates the managed Mihomo subprocess if running.
func (s *Service) Close() error {
	s.mu.Lock()
	s.closing = true
	s.baseCancel()
	s.mu.Unlock()

	s.opMu.Lock()
	s.stopProcess()
	s.opMu.Unlock()
	return nil
}

// stopProcess stops any running Mihomo subprocess. Caller must hold s.opMu and NOT s.mu.
func (s *Service) stopProcess() {
	s.mu.Lock()
	cmd := s.cmd
	doneCh := s.doneCh
	s.procEpoch += 1
	s.cmd = nil
	s.doneCh = nil
	s.running = false
	s.mixedPort = 0
	s.apiPort = 0
	s.secret = ""
	s.setActiveProxyState("", false)
	s.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	if doneCh != nil {
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		select {
		case <-doneCh:
		case <-timer.C:
			_ = cmd.Process.Kill()
			<-doneCh
		}
		return
	}
	_ = cmd.Process.Kill()
}

// startProcess starts (or restarts) the Mihomo subprocess using s.baseCtx. Caller must hold s.opMu and NOT s.mu.
func (s *Service) startProcess(cfg Config) error {
	s.stopProcess()
	if s.isClosing() || s.baseCtx.Err() != nil {
		return ErrServiceClosed
	}

	bin := s.ResolveBinaryPath()
	if bin == "" {
		return errors.New("未找到 Mihomo 内核二进制文件，请先点击「自动下载内核」或启用容器内置镜像")
	}
	if err := os.MkdirAll(filepath.Join(s.workDir, "providers"), 0o700); err != nil {
		return err
	}
	mixedPort, err := allocateLoopbackPort()
	if err != nil {
		return fmt.Errorf("分配代理端口失败: %w", err)
	}
	apiPort, err := allocateLoopbackPort()
	if err != nil {
		return fmt.Errorf("分配控制端口失败: %w", err)
	}
	secret := randomHexSecret()
	_, directTokens, err := NormalizeCustomRules(cfg.DirectRules)
	if err != nil {
		return err
	}
	_, proxyTokens, err := NormalizeCustomRules(cfg.ProxyRules)
	if err != nil {
		return err
	}
	includeCNRules := s.ensureCNRulesets(s.baseCtx)
	yamlStr, err := renderConfigYAML(mixedPort, apiPort, secret, cfg.SubscriptionURL, cfg.UpdateIntervalHours, cfg.Mode, directTokens, proxyTokens, includeCNRules)
	if err != nil {
		return err
	}
	configPath := filepath.Join(s.workDir, "config.yaml")
	if err := os.WriteFile(configPath, []byte(yamlStr), 0o600); err != nil {
		return fmt.Errorf("写入 mihomo 配置失败: %w", err)
	}

	outBuf := &limitedBuffer{max: 8192}
	cmd := exec.Command(bin, "-d", s.workDir, "-f", configPath)
	cmd.Stdout = outBuf
	cmd.Stderr = outBuf

	s.mu.Lock()
	if s.closing || s.baseCtx.Err() != nil {
		s.mu.Unlock()
		return ErrServiceClosed
	}
	if err := cmd.Start(); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("启动 mihomo 失败: %w", err)
	}
	doneCh := make(chan struct{})
	s.procEpoch += 1
	epoch := s.procEpoch
	s.cmd = cmd
	s.doneCh = doneCh
	s.mixedPort = mixedPort
	s.apiPort = apiPort
	s.secret = secret
	s.running = false
	s.lastError = ""
	s.mu.Unlock()

	go s.watchProcess(cmd, doneCh, outBuf, epoch)

	if err := s.waitForReady(s.baseCtx, apiPort, secret, doneCh, outBuf); err != nil {
		s.stopProcess()
		return err
	}

	s.mu.Lock()
	if s.closing || s.procEpoch != epoch || s.baseCtx.Err() != nil {
		s.mu.Unlock()
		s.stopProcess()
		return ErrServiceClosed
	}
	s.running = true
	s.retryCount = 0
	s.setActiveProxyState(fmt.Sprintf("http://127.0.0.1:%d", mixedPort), cfg.RouteAll && cfg.Mode != ModeDirect)
	s.mu.Unlock()

	if cfg.Mode == ModeGlobal {
		_ = s.callSelectGroup(s.baseCtx, apiPort, secret, "GLOBAL", "PROXY")
	}

	// Force immediate provider fetch; ignore non-fatal transient errors here if already cached,
	// while recording any failure for UI inspection.
	if err := s.callProviderRefresh(s.baseCtx, apiPort, secret); err != nil {
		msg := applog.RedactError(err)
		s.mu.Lock()
		if !s.closing && s.procEpoch == epoch {
			s.lastError = msg
		}
		s.mu.Unlock()
	} else {
		now := time.Now().UTC().Format(time.RFC3339)
		s.mu.Lock()
		if !s.closing && s.procEpoch == epoch {
			s.lastUpdatedAt = now
			s.lastError = ""
		}
		s.mu.Unlock()
	}
	if cfg.SelectedNode != "" {
		_ = s.callSelectProxy(s.baseCtx, apiPort, secret, cfg.SelectedNode)
	}
	return nil
}

func (s *Service) watchProcess(cmd *exec.Cmd, doneCh chan struct{}, outBuf *limitedBuffer, epoch uint64) {
	waitErr := cmd.Wait()
	close(doneCh)

	s.mu.Lock()
	if s.closing || s.procEpoch != epoch {
		s.mu.Unlock()
		return
	}
	s.cmd = nil
	s.doneCh = nil
	s.running = false
	s.setActiveProxyState("", false)
	stderrHint := outBuf.String()
	if waitErr != nil {
		if stderrHint != "" {
			s.lastError = applog.RedactError(fmt.Errorf("%v: %s", waitErr, stderrHint))
		} else {
			s.lastError = applog.RedactError(waitErr)
		}
	}
	retryIdx := s.retryCount
	s.retryCount += 1
	s.mu.Unlock()

	if retryIdx >= maxUnexpectedRetries {
		applog.L("clash").Error("mihomo exited repeatedly; stopping automatic restarts", "retries", retryIdx)
		return
	}

	backoff := time.Duration(2*(1<<retryIdx)) * time.Second
	if backoff > 15*time.Second {
		backoff = 15 * time.Second
	}
	applog.L("clash").Warn("mihomo exited unexpectedly; scheduling restart", "backoff_s", backoff.Seconds())
	timer := time.NewTimer(backoff)
	select {
	case <-timer.C:
	case <-s.baseCtx.Done():
		timer.Stop()
		return
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.Lock()
	if s.closing || s.running || s.cmd != nil || s.baseCtx.Err() != nil {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	cfg := s.LoadConfig(s.baseCtx)
	if !cfg.Enabled || cfg.SubscriptionURL == "" {
		return
	}
	if err := s.startProcess(cfg); err != nil && !errors.Is(err, ErrServiceClosed) {
		msg := applog.RedactError(err)
		s.mu.Lock()
		s.lastError = msg
		s.mu.Unlock()
	}
}

func (s *Service) waitForReady(ctx context.Context, apiPort int, secret string, doneCh <-chan struct{}, outBuf *limitedBuffer) error {
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-doneCh:
			hint := outBuf.String()
			if hint != "" {
				return fmt.Errorf("mihomo 启动后立即退出: %s", hint)
			}
			return errors.New("mihomo 启动后立即退出")
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		reqCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
		err := s.doControllerJSON(reqCtx, apiPort, secret, http.MethodGet, "/version", nil, nil)
		cancel()
		if err == nil {
			return nil
		}
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-doneCh:
			timer.Stop()
			hint := outBuf.String()
			if hint != "" {
				return fmt.Errorf("mihomo 启动后立即退出: %s", hint)
			}
			return errors.New("mihomo 启动后立即退出")
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return errors.New("等待 mihomo 控制端口就绪超时")
}

func (s *Service) doControllerJSON(ctx context.Context, apiPort int, secret, method, path string, bodyPayload any, dst any) error {
	var bodyReader io.Reader
	if bodyPayload != nil {
		raw, err := json.Marshal(bodyPayload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	reqURL := fmt.Sprintf("http://127.0.0.1:%d%s", apiPort, path)
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	if bodyPayload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.localHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBytes))
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("mihomo API %s %s failed: %s", method, path, msg)
	}
	if dst != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, dst); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) callProviderRefresh(ctx context.Context, apiPort int, secret string) error {
	rCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return s.doControllerJSON(rCtx, apiPort, secret, http.MethodPut, "/providers/proxies/sub", nil, nil)
}

func (s *Service) callSelectGroup(ctx context.Context, apiPort int, secret, group, node string) error {
	sCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.doControllerJSON(sCtx, apiPort, secret, http.MethodPut, "/proxies/"+url.PathEscape(group), map[string]string{"name": node}, nil)
}

func (s *Service) callSelectProxy(ctx context.Context, apiPort int, secret, node string) error {
	return s.callSelectGroup(ctx, apiPort, secret, "PROXY", node)
}

func (s *Service) callSetMode(ctx context.Context, apiPort int, secret, mode string) error {
	mCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.doControllerJSON(mCtx, apiPort, secret, http.MethodPatch, "/configs", map[string]string{"mode": mode}, nil)
}

// GetStatus returns current Clash configuration, runtime state, and nodes (when running).
func (s *Service) GetStatus(ctx context.Context) Status {
	s.mu.Lock()
	cfg := s.LoadConfig(ctx)
	bin := s.ResolveBinaryPath()
	ver := s.queryBinaryVersion(ctx, bin)
	cnReady := s.hasCNRulesetsOnDisk()
	status := Status{
		Enabled:             cfg.Enabled,
		Running:             s.running,
		BinaryFound:         bin != "",
		BinaryPath:          bin,
		Version:             ver,
		SubscriptionURL:     cfg.SubscriptionURL,
		UpdateIntervalHours: cfg.UpdateIntervalHours,
		Mode:                cfg.Mode,
		RouteAll:            cfg.RouteAll,
		DirectRules:         cfg.DirectRules,
		ProxyRules:          cfg.ProxyRules,
		CNRulesReady:        cnReady,
		ProxyURL:            s.ActiveProxyURL(),
		SelectedNode:        cfg.SelectedNode,
		Nodes:               []NodeInfo{},
		LastUpdatedAt:       s.lastUpdatedAt,
		LastError:           s.lastError,
	}
	apiPort := s.apiPort
	secret := s.secret
	isRunning := s.running
	s.mu.Unlock()

	if isRunning && apiPort > 0 {
		s.populateRuntimeNodes(ctx, apiPort, secret, &status)
	}
	return status
}

func (s *Service) populateRuntimeNodes(ctx context.Context, apiPort int, secret string, status *Status) {
	var groupResp struct {
		Name    string   `json:"name"`
		Now     string   `json:"now"`
		All     []string `json:"all"`
	}
	qCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := s.doControllerJSON(qCtx, apiPort, secret, http.MethodGet, "/proxies/PROXY", nil, &groupResp); err != nil {
		return
	}
	status.ActiveNode = groupResp.Now

	var proxiesResp struct {
		Proxies map[string]struct {
			Name    string `json:"name"`
			Type    string `json:"type"`
			History []struct {
				Delay int `json:"delay"`
			} `json:"history"`
		} `json:"proxies"`
	}
	if err := s.doControllerJSON(qCtx, apiPort, secret, http.MethodGet, "/proxies", nil, &proxiesResp); err != nil {
		return
	}

	nodes := make([]NodeInfo, 0, len(groupResp.All))
	for _, name := range groupResp.All {
		if name == "DIRECT" || name == "REJECT" {
			continue
		}
		meta, ok := proxiesResp.Proxies[name]
		nodeType := ""
		delay := 0
		if ok {
			nodeType = meta.Type
			if len(meta.History) > 0 {
				delay = meta.History[len(meta.History)-1].Delay
			}
		}
		nodes = append(nodes, NodeInfo{
			Name:  name,
			Type:  nodeType,
			Delay: delay,
		})
	}
	status.Nodes = nodes
}

// UpdateConfig validates, persists, and starts/stops/restarts built-in Mihomo cleanly.
func (s *Service) UpdateConfig(ctx context.Context, patch ConfigPatch) (Status, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	if s.isClosing() {
		return s.GetStatus(s.baseCtx), ErrServiceClosed
	}

	cur := s.LoadConfig(ctx)
	next := cur
	subChanged := false
	intervalChanged := false
	modeChanged := false
	directRulesChanged := false
	proxyRulesChanged := false

	if patch.Enabled != nil {
		next.Enabled = *patch.Enabled
	}
	if patch.SubscriptionURL != nil {
		trimmed := strings.TrimSpace(*patch.SubscriptionURL)
		if trimmed != "" || next.Enabled {
			norm, err := ValidateSubscriptionURL(trimmed)
			if err != nil {
				return Status{}, err
			}
			if norm != cur.SubscriptionURL {
				subChanged = true
			}
			next.SubscriptionURL = norm
		} else {
			if cur.SubscriptionURL != "" {
				subChanged = true
			}
			next.SubscriptionURL = ""
		}
	} else if next.Enabled {
		if _, err := ValidateSubscriptionURL(next.SubscriptionURL); err != nil {
			return Status{}, err
		}
	}

	if patch.UpdateIntervalHours != nil {
		if *patch.UpdateIntervalHours < minIntervalHours || *patch.UpdateIntervalHours > maxIntervalHours {
			return Status{}, wrapSentinel(ErrInvalidConfig, fmt.Sprintf("更新间隔须在 %d~%d 小时之间", minIntervalHours, maxIntervalHours))
		}
		if *patch.UpdateIntervalHours != cur.UpdateIntervalHours {
			intervalChanged = true
		}
		next.UpdateIntervalHours = *patch.UpdateIntervalHours
	}
	if patch.SelectedNode != nil {
		next.SelectedNode = strings.TrimSpace(*patch.SelectedNode)
	}
	if patch.Mode != nil {
		normMode, err := NormalizeMode(*patch.Mode)
		if err != nil {
			return Status{}, err
		}
		if normMode != cur.Mode {
			modeChanged = true
		}
		next.Mode = normMode
	}
	if patch.RouteAll != nil {
		next.RouteAll = *patch.RouteAll
	}
	if patch.DirectRules != nil {
		normDirect, _, err := NormalizeCustomRules(*patch.DirectRules)
		if err != nil {
			return Status{}, err
		}
		if normDirect != cur.DirectRules {
			directRulesChanged = true
		}
		next.DirectRules = normDirect
	}
	if patch.ProxyRules != nil {
		normProxy, _, err := NormalizeCustomRules(*patch.ProxyRules)
		if err != nil {
			return Status{}, err
		}
		if normProxy != cur.ProxyRules {
			proxyRulesChanged = true
		}
		next.ProxyRules = normProxy
	}

	if err := s.store.SetInternalSetting(ctx, SettingClashEnabled, strconv.FormatBool(next.Enabled)); err != nil {
		return Status{}, err
	}
	if err := s.store.SetInternalSetting(ctx, SettingClashSubURL, next.SubscriptionURL); err != nil {
		return Status{}, err
	}
	if err := s.store.SetInternalSetting(ctx, SettingClashIntervalHours, strconv.Itoa(next.UpdateIntervalHours)); err != nil {
		return Status{}, err
	}
	if err := s.store.SetInternalSetting(ctx, SettingClashMode, next.Mode); err != nil {
		return Status{}, err
	}
	if err := s.store.SetInternalSetting(ctx, SettingClashRouteAll, strconv.FormatBool(next.RouteAll)); err != nil {
		return Status{}, err
	}
	if err := s.store.SetInternalSetting(ctx, SettingClashDirectRules, next.DirectRules); err != nil {
		return Status{}, err
	}
	if err := s.store.SetInternalSetting(ctx, SettingClashProxyRules, next.ProxyRules); err != nil {
		return Status{}, err
	}
	if subChanged {
		next.SelectedNode = ""
		_ = s.store.SetInternalSetting(ctx, SettingClashSelectedNode, "")
		_ = os.Remove(filepath.Join(s.workDir, "providers", "sub.yaml"))
	} else if patch.SelectedNode != nil {
		_ = s.store.SetInternalSetting(ctx, SettingClashSelectedNode, next.SelectedNode)
	}

	if !next.Enabled {
		s.stopProcess()
		s.mu.Lock()
		s.lastError = ""
		s.mu.Unlock()
		return s.GetStatus(s.baseCtx), nil
	}

	s.mu.Lock()
	wasRunning := s.running && s.apiPort > 0
	mixedPort := s.mixedPort
	apiPort := s.apiPort
	secret := s.secret
	s.mu.Unlock()

	needsRestart := !wasRunning || subChanged || intervalChanged || directRulesChanged || proxyRulesChanged
	if !needsRestart {
		if modeChanged {
			if err := s.callSetMode(s.baseCtx, apiPort, secret, next.Mode); err != nil {
				needsRestart = true
			} else if next.Mode == ModeGlobal {
				if err := s.callSelectGroup(s.baseCtx, apiPort, secret, "GLOBAL", "PROXY"); err != nil {
					needsRestart = true
				}
			}
		}
		if !needsRestart {
			s.mu.Lock()
			if s.running && !s.closing && s.mixedPort == mixedPort {
				s.setActiveProxyState(fmt.Sprintf("http://127.0.0.1:%d", mixedPort), next.RouteAll && next.Mode != ModeDirect)
				s.lastError = ""
				s.mu.Unlock()
				return s.GetStatus(s.baseCtx), nil
			}
			s.mu.Unlock()
		}
	}

	if err := s.startProcess(next); err != nil {
		msg := applog.RedactError(err)
		s.mu.Lock()
		s.lastError = msg
		s.mu.Unlock()
		return s.GetStatus(s.baseCtx), err
	}
	return s.GetStatus(s.baseCtx), nil
}

// RefreshSubscription triggers a fresh download of the configured Clash subscription provider.
func (s *Service) RefreshSubscription(ctx context.Context) (Status, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	if s.isClosing() {
		return s.GetStatus(s.baseCtx), ErrServiceClosed
	}

	cfg := s.LoadConfig(ctx)
	if !cfg.Enabled || cfg.SubscriptionURL == "" {
		return Status{}, wrapSentinel(ErrNotRunning, "请先开启内置 Clash 代理并填写订阅链接")
	}

	cnAdded := false
	if !s.hasCNRulesetsOnDisk() {
		cnAdded = s.ensureCNRulesets(ctx)
	}

	s.mu.Lock()
	needStart := !s.running || s.apiPort == 0 || cnAdded
	s.mu.Unlock()
	if needStart {
		if err := s.startProcess(cfg); err != nil {
			msg := applog.RedactError(err)
			s.mu.Lock()
			s.lastError = msg
			s.mu.Unlock()
			return s.GetStatus(s.baseCtx), err
		}
	}

	s.mu.Lock()
	apiPort := s.apiPort
	secret := s.secret
	epoch := s.procEpoch
	s.mu.Unlock()

	if err := s.callProviderRefresh(ctx, apiPort, secret); err != nil {
		msg := applog.RedactError(err)
		s.mu.Lock()
		if s.procEpoch == epoch {
			s.lastError = msg
		}
		s.mu.Unlock()
		return s.GetStatus(s.baseCtx), err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	if s.procEpoch == epoch {
		s.lastUpdatedAt = now
		s.lastError = ""
	}
	s.mu.Unlock()
	return s.GetStatus(ctx), nil
}

// SelectNode switches the active outbound node inside group PROXY and persists the selection.
func (s *Service) SelectNode(ctx context.Context, node string) (Status, error) {
	clean := strings.TrimSpace(node)
	if clean == "" {
		return Status{}, wrapSentinel(ErrInvalidConfig, "节点名称不能为空")
	}
	s.mu.Lock()
	if !s.running || s.apiPort == 0 {
		s.mu.Unlock()
		return Status{}, wrapSentinel(ErrNotRunning, "内置 Clash 未运行")
	}
	apiPort := s.apiPort
	secret := s.secret
	s.mu.Unlock()

	if err := s.callSelectProxy(ctx, apiPort, secret, clean); err != nil {
		return Status{}, err
	}
	if err := s.store.SetInternalSetting(ctx, SettingClashSelectedNode, clean); err != nil {
		return Status{}, err
	}
	return s.GetStatus(ctx), nil
}

// TestDelays triggers a Mihomo delay test across all nodes in group PROXY and returns updated latencies.
func (s *Service) TestDelays(ctx context.Context) (Status, error) {
	s.mu.Lock()
	if !s.running || s.apiPort == 0 {
		s.mu.Unlock()
		return Status{}, wrapSentinel(ErrNotRunning, "内置 Clash 未运行")
	}
	apiPort := s.apiPort
	secret := s.secret
	s.mu.Unlock()

	tCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	testPath := fmt.Sprintf("/group/PROXY/delay?url=%s&timeout=5000", url.QueryEscape(defaultDelayTestURL))
	if err := s.doControllerJSON(tCtx, apiPort, secret, http.MethodGet, testPath, nil, nil); err != nil {
		return s.GetStatus(ctx), err
	}
	return s.GetStatus(ctx), nil
}

// InstallBinary downloads the official MetaCubeX/mihomo binary for the current OS/arch into <dataDir>/mihomo/bin.
func (s *Service) InstallBinary(ctx context.Context, fallbackProxyURL string) (Status, error) {
	goos := runtime.GOOS
	arch := runtime.GOARCH
	if (goos != "linux" && goos != "darwin") || (arch != "amd64" && arch != "arm64") {
		return Status{}, wrapSentinel(ErrUnsupportedPlatform, fmt.Sprintf("暂不支持自动下载 %s/%s 架构，请手动配置 FEEDWEIR_MIHOMO_BIN", goos, arch))
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	if s.isClosing() {
		return s.GetStatus(s.baseCtx), ErrServiceClosed
	}

	client, err := httputil.NewClient(httputil.ClientOptions{
		ProxyURL: fallbackProxyURL,
		Timeout:  60 * time.Second,
	})
	if err != nil {
		return Status{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest", nil)
	if err != nil {
		return Status{}, err
	}
	req.Header.Set("User-Agent", "FeedWeir-Mihomo-Installer/1.0")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return Status{}, fmt.Errorf("获取 Mihomo 最新发布信息失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Status{}, fmt.Errorf("获取 Mihomo 发布信息返回 HTTP %d", resp.StatusCode)
	}

	var release struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Digest             string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&release); err != nil {
		return Status{}, fmt.Errorf("解析 Mihomo 发布清单失败: %w", err)
	}

	prefix := fmt.Sprintf("mihomo-%s-%s-", goos, arch)
	type candidateAsset struct {
		name   string
		url    string
		digest string
	}
	var candidates []candidateAsset
	for _, asset := range release.Assets {
		name := asset.Name
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".gz") {
			continue
		}
		if strings.Contains(name, "compatible") || strings.Contains(name, "go120") || strings.Contains(name, "go122") {
			continue
		}
		parsedURL, err := url.Parse(strings.TrimSpace(asset.BrowserDownloadURL))
		if err != nil || !strings.EqualFold(parsedURL.Scheme, "https") || parsedURL.Host == "" {
			continue
		}
		candidates = append(candidates, candidateAsset{
			name:   path.Base(parsedURL.Path),
			url:    parsedURL.String(),
			digest: strings.TrimSpace(asset.Digest),
		})
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].url < candidates[j].url })
	var chosen candidateAsset
	// Prefer base asset over -v1/-v2/-v3 ISA suffixes when present.
	for _, c := range candidates {
		if strings.HasPrefix(c.name, prefix+"v") && strings.Count(c.name, "-") <= 3 {
			chosen = c
			break
		}
	}
	if chosen.url == "" && len(candidates) > 0 {
		chosen = candidates[0]
	}
	if chosen.url == "" {
		return Status{}, fmt.Errorf("未在发布版本 %s 中找到匹配的 %s/%s 二进制包", release.TagName, goos, arch)
	}

	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, chosen.url, nil)
	if err != nil {
		return Status{}, err
	}
	dlReq.Header.Set("User-Agent", "FeedWeir-Mihomo-Installer/1.0")
	dlResp, err := client.Do(dlReq)
	if err != nil {
		return Status{}, fmt.Errorf("下载 Mihomo 二进制包失败: %w", err)
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK {
		return Status{}, fmt.Errorf("下载 Mihomo 二进制包返回 HTTP %d", dlResp.StatusCode)
	}

	const maxCompressed = 80 * 1024 * 1024
	const maxUncompressed = 128 * 1024 * 1024
	var expectedSHA256 string
	var bodyHasher hash.Hash
	var compressedStream io.Reader = io.LimitReader(dlResp.Body, maxCompressed+1)
	if strings.HasPrefix(chosen.digest, "sha256:") {
		expectedSHA256 = strings.ToLower(strings.TrimPrefix(chosen.digest, "sha256:"))
		bodyHasher = sha256.New()
		compressedStream = io.TeeReader(compressedStream, bodyHasher)
	}

	gzReader, err := gzip.NewReader(compressedStream)
	if err != nil {
		return Status{}, fmt.Errorf("解压 Mihomo 安装包失败: %w", err)
	}
	defer gzReader.Close()

	if err := os.MkdirAll(s.binDir, 0o755); err != nil {
		return Status{}, err
	}
	binName := "mihomo"
	if runtime.GOOS == "windows" {
		binName = "mihomo.exe"
	}
	targetPath := filepath.Join(s.binDir, binName)
	tmpFile, err := os.CreateTemp(s.binDir, "mihomo-*.tmp")
	if err != nil {
		return Status{}, err
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()

	written, copyErr := io.Copy(tmpFile, io.LimitReader(gzReader, maxUncompressed+1))
	closeErr := tmpFile.Close()
	if copyErr != nil {
		return Status{}, fmt.Errorf("写入 Mihomo 二进制失败: %w", copyErr)
	}
	if written > maxUncompressed {
		return Status{}, errors.New("解压后的 Mihomo 二进制体积超出安全上限")
	}
	if closeErr != nil {
		return Status{}, closeErr
	}
	if err := gzReader.Close(); err != nil {
		return Status{}, fmt.Errorf("校验 Mihomo 压缩流失败: %w", err)
	}
	if bodyHasher != nil {
		_, _ = io.Copy(io.Discard, compressedStream)
		gotSHA256 := hex.EncodeToString(bodyHasher.Sum(nil))
		if gotSHA256 != expectedSHA256 {
			return Status{}, fmt.Errorf("Mihomo 安装包 SHA256 校验失败: got %s want %s", gotSHA256, expectedSHA256)
		}
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return Status{}, err
	}
	vCtx, vCancel := context.WithTimeout(ctx, 3*time.Second)
	vErr := exec.CommandContext(vCtx, tmpPath, "-v").Run()
	vCancel()
	if vErr != nil {
		return Status{}, fmt.Errorf("下载的 Mihomo 二进制无法执行: %w", vErr)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return Status{}, err
	}

	s.mu.Lock()
	s.cachedBin = ""
	s.cachedVersion = ""
	shouldStart := false
	cfg := s.LoadConfig(ctx)
	if cfg.Enabled && cfg.SubscriptionURL != "" && !s.running && !s.closing {
		shouldStart = true
	}
	s.mu.Unlock()

	if shouldStart {
		if err := s.startProcess(cfg); err != nil {
			msg := applog.RedactError(err)
			s.mu.Lock()
			s.lastError = msg
			s.mu.Unlock()
		}
	}
	return s.GetStatus(ctx), nil
}
