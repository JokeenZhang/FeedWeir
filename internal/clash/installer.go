package clash

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/httputil"
)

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

	proxyToUse := strings.TrimSpace(fallbackProxyURL)
	if proxyToUse == "" {
		proxyToUse = s.listenProxyURLSnapshot()
	}
	if proxyToUse == "" {
		proxyToUse = s.defaultProxyURL
	}

	client, err := httputil.NewClient(httputil.ClientOptions{
		ProxyURL:       proxyToUse,
		Timeout:        60 * time.Second,
		AllowPrivateIP: s.allowInsecureInstallerForTest,
	})
	if err != nil {
		return Status{}, err
	}

	releaseURL := s.releaseAPIURL
	if strings.TrimSpace(releaseURL) == "" {
		releaseURL = defaultReleaseLatestURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseURL, nil)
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
		if err != nil || parsedURL.Host == "" {
			continue
		}
		if !strings.EqualFold(parsedURL.Scheme, "https") && !(s.allowInsecureInstallerForTest && strings.EqualFold(parsedURL.Scheme, "http")) {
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
	// Allow extra headroom under heavy parallel test or NAS CPU load.
	vCtx, vCancel := context.WithTimeout(ctx, 5*time.Second)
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
	shouldStart := !s.running && !s.closing
	if shouldStart {
		s.retryCount = 0
	}
	s.mu.Unlock()

	if shouldStart {
		cfg := s.LoadConfig(ctx)
		if cfg.Enabled && cfg.SubscriptionURL != "" {
			if err := s.startProcess(cfg); err != nil {
				msg := applog.RedactError(err)
				s.mu.Lock()
				s.lastError = msg
				s.mu.Unlock()
			}
		}
	}
	return s.GetStatus(ctx), nil
}
