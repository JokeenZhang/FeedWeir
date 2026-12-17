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

	defaultIntervalHours = 12
	minIntervalHours     = 1
	maxIntervalHours     = 168
	defaultDelayTestURL  = "https://cp.cloudflare.com/generate_204"
	maxUnexpectedRetries = 3
)

// Config represents persisted built-in Clash settings.
type Config struct {
	Enabled             bool
	SubscriptionURL     string
	UpdateIntervalHours int
	SelectedNode        string
}

// ConfigPatch holds partial configuration updates from the admin API.
type ConfigPatch struct {
	Enabled             *bool   `json:"enabled"`
	SubscriptionURL     *string `json:"subscription_url"`
	UpdateIntervalHours *int    `json:"update_interval_hours"`
	SelectedNode        *string `json:"selected_node"`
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

// LoadConfig reads persisted Clash settings from the internal settings store.
func (s *Service) LoadConfig(ctx context.Context) Config {
	enabled := strings.EqualFold(strings.TrimSpace(s.store.GetSetting(ctx, SettingClashEnabled)), "true")
	subURL := strings.TrimSpace(s.store.GetSetting(ctx, SettingClashSubURL))
	intervalHours, _ := strconv.Atoi(strings.TrimSpace(s.store.GetSetting(ctx, SettingClashIntervalHours)))
	selectedNode := strings.TrimSpace(s.store.GetSetting(ctx, SettingClashSelectedNode))
	return Config{
		Enabled:             enabled,
		SubscriptionURL:     subURL,
		UpdateIntervalHours: clampIntervalHours(intervalHours),
		SelectedNode:        selectedNode,
	}
}

// ActiveProxyURL returns the active loopback HTTP proxy URL when built-in Clash is running, or "".
func (s *Service) ActiveProxyURL() string {
	s.activeMu.RLock()
	defer s.activeMu.RUnlock()
	return s.activeProxyURL
}

func (s *Service) setActiveProxyURL(u string) {
	s.activeMu.Lock()
	s.activeProxyURL = u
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

func renderConfigYAML(mixedPort, apiPort int, secret, subURL string, intervalHours int) (string, error) {
	cleanURL, err := ValidateSubscriptionURL(subURL)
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
	b.WriteString("mode: rule\n")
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
	b.WriteString("  - name: PROXY\n")
	b.WriteString("    type: select\n")
	b.WriteString("    proxies:\n")
	b.WriteString("      - AUTO\n")
	b.WriteString("      - DIRECT\n")
	b.WriteString("    use:\n")
	b.WriteString("      - sub\n")
	b.WriteString("rules:\n")
	b.WriteString("  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve\n")
	b.WriteString("  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve\n")
	b.WriteString("  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve\n")
	b.WriteString("  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve\n")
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
	s.setActiveProxyURL("")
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
	yamlStr, err := renderConfigYAML(mixedPort, apiPort, secret, cfg.SubscriptionURL, cfg.UpdateIntervalHours)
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
	s.setActiveProxyURL(fmt.Sprintf("http://127.0.0.1:%d", mixedPort))
	s.mu.Unlock()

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
	s.setActiveProxyURL("")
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

func (s *Service) callSelectProxy(ctx context.Context, apiPort int, secret, node string) error {
	sCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.doControllerJSON(sCtx, apiPort, secret, http.MethodPut, "/proxies/PROXY", map[string]string{"name": node}, nil)
}

// GetStatus returns current Clash configuration, runtime state, and nodes (when running).
func (s *Service) GetStatus(ctx context.Context) Status {
	s.mu.Lock()
	cfg := s.LoadConfig(ctx)
	bin := s.ResolveBinaryPath()
	ver := s.queryBinaryVersion(ctx, bin)
	status := Status{
		Enabled:             cfg.Enabled,
		Running:             s.running,
		BinaryFound:         bin != "",
		BinaryPath:          bin,
		Version:             ver,
		SubscriptionURL:     cfg.SubscriptionURL,
		UpdateIntervalHours: cfg.UpdateIntervalHours,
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
		next.UpdateIntervalHours = *patch.UpdateIntervalHours
	}
	if patch.SelectedNode != nil {
		next.SelectedNode = strings.TrimSpace(*patch.SelectedNode)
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

	s.mu.Lock()
	needStart := !s.running || s.apiPort == 0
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
