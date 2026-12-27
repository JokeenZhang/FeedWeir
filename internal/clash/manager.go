package clash

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
)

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
	store           *db.Store
	dataDir         string
	workDir         string
	binDir          string
	defaultProxyURL string
	baseCtx         context.Context
	baseCancel      context.CancelFunc

	// Test seams (default zero/empty in production).
	cnSeedDir                     string
	cnRuleAssets                  []cnRuleAsset
	releaseAPIURL                 string
	allowInsecureCNForTest        bool
	allowInsecureInstallerForTest bool
	stableUptimeForTest           time.Duration
	retryBackoffForTest           time.Duration

	// opMu serializes lifecycle transitions (start, stop, update config, select node, install binary, close).
	// Lock ordering invariant: always acquire opMu before mu; never acquire opMu while holding mu.
	opMu sync.Mutex

	mu            sync.Mutex
	cmd           *exec.Cmd
	doneCh        chan struct{}
	procEpoch     uint64
	mixedPort     int
	ep            controllerEndpoint
	running       bool
	procReady     bool
	closing       bool
	retryCount    int
	startedAt     time.Time
	lastUpdatedAt string
	lastError     string
	cachedBin     string
	cachedVersion string
	localHTTP     *http.Client

	activeMu       sync.RWMutex
	listenProxyURL string
	activeProxyURL string
	activeRouteAll bool
	directOverride bool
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

// SetDefaultProxy registers the static fallback proxy URL (e.g. FEEDWEIR_PROXY_URL).
func (s *Service) SetDefaultProxy(proxyURL string) {
	s.defaultProxyURL = strings.TrimSpace(proxyURL)
}

func (s *Service) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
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

// ActiveProxyURL returns the active loopback HTTP proxy URL when built-in Clash is running
// in rule or global mode, or "" when stopped or in direct override mode.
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

// IsDirectOverride reports whether built-in Clash is running in explicit `direct` mode,
// disabling fallback to stale external proxy settings.
func (s *Service) IsDirectOverride() bool {
	s.activeMu.RLock()
	defer s.activeMu.RUnlock()
	return s.directOverride
}

func (s *Service) listenProxyURLSnapshot() string {
	s.activeMu.RLock()
	defer s.activeMu.RUnlock()
	return s.listenProxyURL
}

func (s *Service) setRuntimeRoutingState(listenURL, mode string, routeAll bool) {
	s.activeMu.Lock()
	s.listenProxyURL = listenURL
	if listenURL == "" {
		s.activeProxyURL = ""
		s.activeRouteAll = false
		s.directOverride = false
	} else if mode == ModeDirect {
		s.activeProxyURL = ""
		s.activeRouteAll = false
		s.directOverride = true
	} else {
		s.activeProxyURL = listenURL
		s.activeRouteAll = routeAll
		s.directOverride = false
	}
	s.activeMu.Unlock()
}

func (s *Service) clearRuntimeRoutingState() {
	s.setRuntimeRoutingState("", ModeRule, false)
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
	s.mu.Lock()
	if bin == s.cachedBin && s.cachedVersion != "" {
		v := s.cachedVersion
		s.mu.Unlock()
		return v
	}
	s.mu.Unlock()

	// Allow extra headroom under heavy parallel test or NAS CPU load.
	tCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tCtx, bin, "-v").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	if line != "" {
		s.mu.Lock()
		s.cachedBin = bin
		s.cachedVersion = line
		s.mu.Unlock()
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

func childMihomoEnv() []string {
	memLimit := strings.TrimSpace(os.Getenv("FEEDWEIR_MIHOMO_GOMEMLIMIT"))
	if memLimit == "" {
		memLimit = "48MiB"
	}
	gogc := strings.TrimSpace(os.Getenv("FEEDWEIR_MIHOMO_GOGC"))
	if gogc == "" {
		gogc = "25"
	}
	base := os.Environ()
	out := make([]string, 0, len(base)+2)
	for _, kv := range base {
		if strings.HasPrefix(kv, "GOMEMLIMIT=") || strings.HasPrefix(kv, "GOGC=") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GOMEMLIMIT="+memLimit, "GOGC="+gogc)
	return out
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
	s.mu.Lock()
	s.retryCount = 0
	s.mu.Unlock()
	if err := s.startProcess(cfg); err != nil && !errors.Is(err, ErrServiceClosed) {
		msg := applog.RedactError(err)
		s.mu.Lock()
		s.lastError = msg
		s.mu.Unlock()
		applog.L("clash").Warn("failed to start built-in mihomo on boot", "error", msg)
	} else if !errors.Is(err, ErrServiceClosed) {
		applog.L("clash").Info("built-in mihomo started on boot", "mode", cfg.Mode, "route_all", cfg.RouteAll)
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
	s.procReady = false
	s.startedAt = time.Time{}
	s.mixedPort = 0
	s.ep = controllerEndpoint{}
	s.clearRuntimeRoutingState()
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

func (s *Service) preStartProxies(ctx context.Context) []string {
	return []string{
		strings.TrimSpace(s.store.GetSetting(ctx, "proxy_url")),
		s.defaultProxyURL,
	}
}

// startProcess starts (or restarts) the Mihomo subprocess using s.baseCtx. Caller must hold s.opMu and NOT s.mu.
func (s *Service) startProcess(cfg Config) error {
	return s.startProcessInternal(cfg, true)
}

func (s *Service) startProcessInternal(cfg Config, allowPostReadyCNRetry bool) error {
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
	ep := controllerEndpoint{apiPort: apiPort, secret: randomHexSecret()}
	_, directTokens, err := NormalizeCustomRules(cfg.DirectRules)
	if err != nil {
		return err
	}
	_, proxyTokens, err := NormalizeCustomRules(cfg.ProxyRules)
	if err != nil {
		return err
	}
	includeCNRules := s.ensureCNRulesets(s.baseCtx, s.preStartProxies(s.baseCtx))
	yamlStr, err := renderConfigYAML(renderConfigParams{
		mixedPort:      mixedPort,
		ep:             ep,
		subURL:         cfg.SubscriptionURL,
		intervalHours:  cfg.UpdateIntervalHours,
		mode:           cfg.Mode,
		directRules:    directTokens,
		proxyRules:     proxyTokens,
		includeCNRules: includeCNRules,
	})
	if err != nil {
		return err
	}
	configPath := filepath.Join(s.workDir, "config.yaml")
	if err := os.WriteFile(configPath, []byte(yamlStr), 0o600); err != nil {
		return fmt.Errorf("写入 mihomo 配置失败: %w", err)
	}

	outBuf := &limitedBuffer{max: 8192}
	cmd := exec.Command(bin, "-d", s.workDir, "-f", configPath)
	cmd.Env = childMihomoEnv()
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
	s.ep = ep
	s.running = false
	s.procReady = false
	s.lastError = ""
	s.mu.Unlock()

	go s.watchProcess(cmd, doneCh, outBuf, epoch)

	if err := s.waitForReady(s.baseCtx, ep, doneCh, outBuf); err != nil {
		s.stopProcess()
		return err
	}

	listenURL := fmt.Sprintf("http://127.0.0.1:%d", mixedPort)
	s.mu.Lock()
	if s.closing || s.procEpoch != epoch || s.baseCtx.Err() != nil {
		s.mu.Unlock()
		s.stopProcess()
		return ErrServiceClosed
	}
	s.running = true
	s.procReady = true
	s.startedAt = time.Now()
	s.setRuntimeRoutingState(listenURL, cfg.Mode, cfg.RouteAll)
	s.mu.Unlock()

	if cfg.Mode == ModeGlobal {
		if err := s.callSelectGroup(s.baseCtx, ep, "GLOBAL", "PROXY"); err != nil {
			s.stopProcess()
			return fmt.Errorf("切换全局代理组失败: %w", err)
		}
	}

	// Force immediate provider fetch; ignore non-fatal transient errors here if already cached,
	// while recording any failure for UI inspection.
	if err := s.callProviderRefresh(s.baseCtx, ep); err != nil {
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
		_ = s.callSelectProxy(s.baseCtx, ep, cfg.SelectedNode)
	}

	// If CN rulesets could not be downloaded prior to launch (e.g. direct GFW block), try once
	// via the newly running Mihomo proxy and restart once with CN rules enabled.
	if allowPostReadyCNRetry && !includeCNRules && cfg.Mode != ModeDirect {
		if s.ensureCNRulesets(s.baseCtx, []string{listenURL}) {
			return s.startProcessInternal(cfg, false)
		}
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
	wasReady := s.procReady
	startedAt := s.startedAt
	stableWindow := s.stableUptimeForTest
	if stableWindow <= 0 {
		stableWindow = 60 * time.Second
	}
	retryBackoffOverride := s.retryBackoffForTest
	s.cmd = nil
	s.doneCh = nil
	s.running = false
	s.procReady = false
	s.startedAt = time.Time{}
	s.clearRuntimeRoutingState()
	stderrHint := outBuf.String()
	if waitErr != nil {
		if stderrHint != "" {
			s.lastError = applog.RedactError(fmt.Errorf("%v: %s", waitErr, stderrHint))
		} else {
			s.lastError = applog.RedactError(waitErr)
		}
	}
	if !wasReady {
		// Synchronous startup failures already return an error to the caller; do not trigger cascade retries.
		s.mu.Unlock()
		return
	}
	// Reset backoff counter only after a sustained healthy run so fast crash loops trip the breaker.
	if !startedAt.IsZero() && time.Since(startedAt) >= stableWindow {
		s.retryCount = 0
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
	if retryBackoffOverride > 0 {
		backoff = retryBackoffOverride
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
	if s.closing || s.running || s.cmd != nil || s.procEpoch != epoch || s.baseCtx.Err() != nil {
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

func (s *Service) waitForReady(ctx context.Context, ep controllerEndpoint, doneCh <-chan struct{}, outBuf *limitedBuffer) error {
	deadline := time.Now().Add(10 * time.Second)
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
		reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		err := s.doControllerJSON(reqCtx, ep, http.MethodGet, "/version", nil, nil)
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

func (s *Service) doControllerJSON(ctx context.Context, ep controllerEndpoint, method, reqPath string, bodyPayload any, dst any) error {
	var bodyReader io.Reader
	if bodyPayload != nil {
		raw, err := json.Marshal(bodyPayload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	reqURL := fmt.Sprintf("http://127.0.0.1:%d%s", ep.apiPort, reqPath)
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return err
	}
	if ep.secret != "" {
		req.Header.Set("Authorization", "Bearer "+ep.secret)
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
		return fmt.Errorf("mihomo API %s %s failed: %s", method, reqPath, msg)
	}
	if dst != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, dst); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) callProviderRefresh(ctx context.Context, ep controllerEndpoint) error {
	rCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return s.doControllerJSON(rCtx, ep, http.MethodPut, "/providers/proxies/sub", nil, nil)
}

func (s *Service) callSelectGroup(ctx context.Context, ep controllerEndpoint, group, node string) error {
	sCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.doControllerJSON(sCtx, ep, http.MethodPut, "/proxies/"+url.PathEscape(group), map[string]string{"name": node}, nil)
}

func (s *Service) callSelectProxy(ctx context.Context, ep controllerEndpoint, node string) error {
	return s.callSelectGroup(ctx, ep, "PROXY", node)
}

func (s *Service) callSetMode(ctx context.Context, ep controllerEndpoint, mode string) error {
	mCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.doControllerJSON(mCtx, ep, http.MethodPatch, "/configs", map[string]string{"mode": mode}, nil)
}

// GetStatus returns current Clash configuration, runtime state, and nodes (when running).
func (s *Service) GetStatus(ctx context.Context) Status {
	cfg := s.LoadConfig(ctx)
	bin := s.ResolveBinaryPath()
	ver := s.queryBinaryVersion(ctx, bin)
	cnReady := s.hasCNRulesetsOnDisk()

	s.mu.Lock()
	isRunning := s.running
	ep := s.ep
	lastUpdatedAt := s.lastUpdatedAt
	lastError := s.lastError
	s.mu.Unlock()

	status := Status{
		Enabled:             cfg.Enabled,
		Running:             isRunning,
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
		ProxyURL:            s.listenProxyURLSnapshot(),
		SelectedNode:        cfg.SelectedNode,
		Nodes:               []NodeInfo{},
		LastUpdatedAt:       lastUpdatedAt,
		LastError:           lastError,
	}

	if isRunning && ep.apiPort > 0 {
		s.populateRuntimeNodes(ctx, ep, &status)
	}
	return status
}

func (s *Service) populateRuntimeNodes(ctx context.Context, ep controllerEndpoint, status *Status) {
	var groupResp struct {
		Name string   `json:"name"`
		Now  string   `json:"now"`
		All  []string `json:"all"`
	}
	qCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := s.doControllerJSON(qCtx, ep, http.MethodGet, "/proxies/PROXY", nil, &groupResp); err != nil {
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
	if err := s.doControllerJSON(qCtx, ep, http.MethodGet, "/proxies", nil, &proxiesResp); err != nil {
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

// UpdateConfig validates, persists, and starts/stops/hot-switches built-in Mihomo cleanly.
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

	if subChanged {
		next.SelectedNode = ""
	}
	dbUpdates := map[string]string{
		SettingClashEnabled:       strconv.FormatBool(next.Enabled),
		SettingClashSubURL:        next.SubscriptionURL,
		SettingClashIntervalHours: strconv.Itoa(next.UpdateIntervalHours),
		SettingClashMode:          next.Mode,
		SettingClashRouteAll:      strconv.FormatBool(next.RouteAll),
		SettingClashDirectRules:   next.DirectRules,
		SettingClashProxyRules:    next.ProxyRules,
	}
	if subChanged || patch.SelectedNode != nil {
		dbUpdates[SettingClashSelectedNode] = next.SelectedNode
	}
	if err := s.store.SetInternalSettings(ctx, dbUpdates); err != nil {
		return Status{}, err
	}

	if subChanged {
		_ = os.Remove(filepath.Join(s.workDir, "providers", "sub.yaml"))
		s.mu.Lock()
		s.lastUpdatedAt = ""
		s.mu.Unlock()
	}

	if !next.Enabled || next.SubscriptionURL == "" {
		_ = os.Remove(filepath.Join(s.workDir, "config.yaml"))
	}
	if !next.Enabled {
		s.stopProcess()
		s.mu.Lock()
		s.retryCount = 0
		s.lastError = ""
		s.mu.Unlock()
		return s.GetStatus(s.baseCtx), nil
	}

	s.mu.Lock()
	wasRunning := s.running && s.ep.apiPort > 0
	mixedPort := s.mixedPort
	ep := s.ep
	epoch := s.procEpoch
	s.mu.Unlock()

	needsRestart := !wasRunning || subChanged || intervalChanged || directRulesChanged || proxyRulesChanged
	if !needsRestart {
		if modeChanged {
			if err := s.callSetMode(s.baseCtx, ep, next.Mode); err != nil {
				needsRestart = true
			} else if next.Mode == ModeGlobal {
				if err := s.callSelectGroup(s.baseCtx, ep, "GLOBAL", "PROXY"); err != nil {
					needsRestart = true
				}
			}
		}
		if !needsRestart && patch.SelectedNode != nil && next.SelectedNode != "" {
			if err := s.callSelectProxy(s.baseCtx, ep, next.SelectedNode); err != nil {
				needsRestart = true
			}
		}
		if !needsRestart {
			listenURL := fmt.Sprintf("http://127.0.0.1:%d", mixedPort)
			s.mu.Lock()
			if s.running && !s.closing && s.procEpoch == epoch && s.mixedPort == mixedPort {
				s.setRuntimeRoutingState(listenURL, next.Mode, next.RouteAll)
				s.lastError = ""
				s.mu.Unlock()
				return s.GetStatus(s.baseCtx), nil
			}
			s.mu.Unlock()
		}
	}

	s.mu.Lock()
	s.retryCount = 0
	s.mu.Unlock()
	if err := s.startProcess(next); err != nil {
		msg := applog.RedactError(err)
		s.mu.Lock()
		s.lastError = msg
		s.mu.Unlock()
		applog.L("clash").Warn("clash config update failed to start mihomo", "mode", next.Mode, "error", msg)
		return s.GetStatus(s.baseCtx), err
	}
	applog.L("clash").Info("clash config applied", "enabled", next.Enabled, "mode", next.Mode, "route_all", next.RouteAll, "sub_host", applog.RedactURL(next.SubscriptionURL))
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
	needStart := !s.running || s.ep.apiPort == 0
	ep := s.ep
	epoch := s.procEpoch
	s.mu.Unlock()

	if !needStart && !s.hasCNRulesetsOnDisk() {
		proxies := append([]string{s.listenProxyURLSnapshot()}, s.preStartProxies(ctx)...)
		if s.ensureCNRulesets(ctx, proxies) {
			needStart = true
		}
	}

	if needStart {
		// Reset retry counter for explicit manual refresh starts.
		s.mu.Lock()
		s.retryCount = 0
		s.mu.Unlock()
		// startProcess runs callProviderRefresh immediately after controller readiness, avoiding double upstream fetches.
		if err := s.startProcessInternal(cfg, false); err != nil {
			msg := applog.RedactError(err)
			s.mu.Lock()
			s.lastError = msg
			s.mu.Unlock()
			return s.GetStatus(s.baseCtx), err
		}
		return s.GetStatus(ctx), nil
	}

	if err := s.callProviderRefresh(ctx, ep); err != nil {
		msg := applog.RedactError(err)
		s.mu.Lock()
		if s.procEpoch == epoch {
			s.lastError = msg
		}
		s.mu.Unlock()
		applog.L("clash").Warn("clash subscription refresh failed", "error", msg)
		return s.GetStatus(s.baseCtx), err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	if s.procEpoch == epoch {
		s.lastUpdatedAt = now
		s.lastError = ""
	}
	s.mu.Unlock()
	applog.L("clash").Info("clash subscription refreshed")
	return s.GetStatus(ctx), nil
}

// SelectNode switches the active outbound node inside group PROXY and persists the selection.
func (s *Service) SelectNode(ctx context.Context, node string) (Status, error) {
	clean := strings.TrimSpace(node)
	if clean == "" {
		return Status{}, wrapSentinel(ErrInvalidConfig, "节点名称不能为空")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.Lock()
	if !s.running || s.ep.apiPort == 0 {
		s.mu.Unlock()
		return Status{}, wrapSentinel(ErrNotRunning, "内置 Clash 未运行")
	}
	ep := s.ep
	epoch := s.procEpoch
	s.mu.Unlock()

	if err := s.callSelectProxy(ctx, ep, clean); err != nil {
		return Status{}, err
	}

	s.mu.Lock()
	stillValid := s.running && !s.closing && s.procEpoch == epoch
	s.mu.Unlock()
	if !stillValid {
		return Status{}, wrapSentinel(ErrNotRunning, "内置 Clash 状态已变更，请重试切换节点")
	}
	if err := s.store.SetInternalSetting(ctx, SettingClashSelectedNode, clean); err != nil {
		return Status{}, err
	}
	applog.L("clash").Info("clash outbound node selected", "node", clean)
	return s.GetStatus(ctx), nil
}

// TestDelays triggers a Mihomo delay test across all nodes in group PROXY and returns updated latencies.
func (s *Service) TestDelays(ctx context.Context) (Status, error) {
	s.mu.Lock()
	if !s.running || s.ep.apiPort == 0 {
		s.mu.Unlock()
		return Status{}, wrapSentinel(ErrNotRunning, "内置 Clash 未运行")
	}
	ep := s.ep
	s.mu.Unlock()

	tCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	testPath := fmt.Sprintf("/group/PROXY/delay?url=%s&timeout=5000", url.QueryEscape(defaultDelayTestURL))
	if err := s.doControllerJSON(tCtx, ep, http.MethodGet, testPath, nil, nil); err != nil {
		applog.L("clash").Warn("clash delay test failed", "error", applog.RedactError(err))
		return s.GetStatus(ctx), err
	}
	return s.GetStatus(ctx), nil
}
