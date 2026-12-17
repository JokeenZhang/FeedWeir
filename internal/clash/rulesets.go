package clash

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/httputil"
)

type cnRuleAsset struct {
	fileName string
	urls     []string
}

func defaultCNRuleAssets() []cnRuleAsset {
	return []cnRuleAsset{
		{fileName: "geosite-cn.mrs", urls: []string{cnDomainRulePrimaryURL, cnDomainRuleBackupURL}},
		{fileName: "geoip-cn.mrs", urls: []string{cnIPRulePrimaryURL, cnIPRuleBackupURL}},
	}
}

func (s *Service) rulesDir() string {
	return filepath.Join(s.workDir, "rules")
}

func (s *Service) seedDirPath() string {
	if strings.TrimSpace(s.cnSeedDir) != "" {
		return s.cnSeedDir
	}
	return cnRulesSeedDir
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

func uniqueProxyCandidates(candidates []string, allowDirectFallback bool) []string {
	out := make([]string, 0, len(candidates)+1)
	seen := make(map[string]bool)
	for _, c := range candidates {
		p := strings.TrimSpace(c)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	if allowDirectFallback {
		out = append(out, "")
	}
	return out
}

func (s *Service) downloadRuleAsset(ctx context.Context, asset cnRuleAsset, rulesDir, dstPath string, proxies []string) bool {
	allowPrivate := s.allowInsecureCNForTest
	for _, proxyURL := range proxies {
		if ctx.Err() != nil {
			return false
		}
		client, err := httputil.NewClient(httputil.ClientOptions{
			ProxyURL:       proxyURL,
			Timeout:        5 * time.Second,
			AllowPrivateIP: allowPrivate,
		})
		if err != nil {
			continue
		}
		for _, dlURL := range asset.urls {
			if ctx.Err() != nil {
				return false
			}
			reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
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
					return true
				}
			}
			_ = os.Remove(tmpPath)
		}
	}
	return false
}

// ensureCNRulesets makes sure CN .mrs rule files exist on disk, copying seeded container files
// or fetching via proxyCandidates (with direct fallback) using a tight overall deadline.
func (s *Service) ensureCNRulesets(ctx context.Context, proxyCandidates []string) bool {
	rulesDir := s.rulesDir()
	if err := os.MkdirAll(rulesDir, 0o700); err != nil {
		return false
	}

	assets := s.cnRuleAssets
	if len(assets) == 0 {
		assets = defaultCNRuleAssets()
	}
	seedDir := s.seedDirPath()
	proxies := uniqueProxyCandidates(proxyCandidates, true)

	dlCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	for _, asset := range assets {
		dstPath := filepath.Join(rulesDir, asset.fileName)
		if info, err := os.Stat(dstPath); err == nil && !info.IsDir() && info.Size() > 100 {
			continue
		}
		if copySeededFile(filepath.Join(seedDir, asset.fileName), rulesDir, asset.fileName) {
			continue
		}
		_ = s.downloadRuleAsset(dlCtx, asset, rulesDir, dstPath, proxies)
	}
	return s.hasCNRulesetsOnDisk()
}
