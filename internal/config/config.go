package config

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/feedweir/feedweir/internal/applog"
)

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	Addr              string
	DataDir           string
	StorageDir        string
	AssetsDir         string
	BackupsDir        string
	ExportsDir        string
	SQLiteCacheMB     int
	SQLiteMmapMB      int
	SQLiteReadConns   int
	ThumbCacheMB      int
	ProxyURL          string
	RendererURL       string
	RendererToken     string
	CORSOrigins       []string
	TrustedProxies    []netip.Prefix
	SecureCookie      bool
	AllowPrivateFeeds bool
	LogLevel          string
	LogFormat         string
	LogsDir           string
	LogMaxSizeMB      int
	LogMaxFiles       int
	Warnings          []string
}

func resolveDirEnv(envKey, fallback string) (string, error) {
	raw := strings.TrimSpace(os.Getenv(envKey))
	if raw == "" {
		raw = fallback
	}
	return filepath.Abs(raw)
}

func parseIntEnvClamped(envKey string, def, minVal, maxVal int) int {
	raw := strings.TrimSpace(os.Getenv(envKey))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	if n < minVal {
		return minVal
	}
	if n > maxVal {
		return maxVal
	}
	return n
}

func parseCORSOrigins(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, part := range strings.Split(raw, ",") {
		origin := strings.TrimRight(strings.TrimSpace(part), "/")
		if origin == "" || origin == "*" || strings.EqualFold(origin, "null") {
			continue
		}
		if _, ok := seen[origin]; ok {
			continue
		}
		seen[origin] = struct{}{}
		out = append(out, origin)
	}
	return out
}

func parseTrustedProxies(raw string) ([]netip.Prefix, []string) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	seen := make(map[netip.Prefix]struct{})
	var out []netip.Prefix
	var warnings []string
	for _, part := range strings.Split(raw, ",") {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		var prefix netip.Prefix
		if strings.Contains(item, "/") {
			p, err := netip.ParsePrefix(item)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("FEEDWEIR_TRUSTED_PROXIES ignored invalid CIDR entry %q", item))
				continue
			}
			if p.Addr().Is4In6() && p.Bits() >= 96 {
				prefix = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96).Masked()
			} else {
				prefix = p.Masked()
			}
		} else {
			addr, err := netip.ParseAddr(item)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("FEEDWEIR_TRUSTED_PROXIES ignored invalid IP entry %q", item))
				continue
			}
			addr = addr.Unmap()
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if _, ok := seen[prefix]; ok {
			continue
		}
		seen[prefix] = struct{}{}
		out = append(out, prefix)
	}
	return out, warnings
}

func resolveProxyURLFromEnv() string {
	for _, key := range []string{
		"FEEDWEIR_PROXY_URL",
		"HTTPS_PROXY",
		"https_proxy",
		"HTTP_PROXY",
		"http_proxy",
		"ALL_PROXY",
		"all_proxy",
	} {
		if val := strings.TrimSpace(os.Getenv(key)); val != "" {
			if !strings.Contains(val, "://") {
				return "http://" + val
			}
			return val
		}
	}
	return ""
}

var (
	containerDataDir = "/data"
	// Dockerfile MUST NOT pre-create /storage or declare VOLUME ["/storage"];
	// /storage is auto-detected at runtime only when explicitly mounted.
	containerStorageDir = "/storage"
	containerEnvMarkers = []string{"/.dockerenv", "/run/.containerenv"}
)

func isContainerRuntime() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("FEEDWEIR_IN_CONTAINER")), "true") {
		return true
	}
	for _, marker := range containerEnvMarkers {
		if _, err := os.Stat(marker); err == nil {
			return true
		}
	}
	return false
}

func resolveStorageRoot(absDataDir string) (string, error) {
	if raw := strings.TrimSpace(os.Getenv("FEEDWEIR_STORAGE_DIR")); raw != "" {
		return filepath.Abs(raw)
	}
	if isContainerRuntime() && absDataDir == containerDataDir {
		info, err := os.Stat(containerStorageDir)
		if err == nil {
			if !info.IsDir() {
				return "", fmt.Errorf("container storage path %q exists but is not a directory", containerStorageDir)
			}
			return containerStorageDir, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("stat container storage path %q: %w", containerStorageDir, err)
		}
	}
	return absDataDir, nil
}

func isPathWithin(baseDir, targetDir string) bool {
	rel, err := filepath.Rel(baseDir, targetDir)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// Load reads environment variables and ensures required data directories exist.
func Load() (*Config, error) {
	addr := strings.TrimSpace(os.Getenv("FEEDWEIR_ADDR"))
	if addr == "" {
		addr = ":8080"
	}
	absDataDir, err := resolveDirEnv("FEEDWEIR_DATA_DIR", "./data")
	if err != nil {
		return nil, err
	}
	storageDir, err := resolveStorageRoot(absDataDir)
	if err != nil {
		return nil, err
	}
	assetsDir, err := resolveDirEnv("FEEDWEIR_ASSETS_DIR", filepath.Join(storageDir, "assets"))
	if err != nil {
		return nil, err
	}
	backupsDir, err := resolveDirEnv("FEEDWEIR_BACKUPS_DIR", filepath.Join(storageDir, "backups"))
	if err != nil {
		return nil, err
	}
	exportsDir, err := resolveDirEnv("FEEDWEIR_EXPORTS_DIR", filepath.Join(storageDir, "exports"))
	if err != nil {
		return nil, err
	}
	logsDir, err := resolveDirEnv("FEEDWEIR_LOGS_DIR", filepath.Join(absDataDir, "logs"))
	if err != nil {
		return nil, err
	}

	secureCookie := strings.EqualFold(strings.TrimSpace(os.Getenv("FEEDWEIR_SECURE_COOKIE")), "true")
	allowPrivate := strings.EqualFold(strings.TrimSpace(os.Getenv("FEEDWEIR_ALLOW_PRIVATE_FEEDS")), "true")

	logLevel := strings.ToLower(strings.TrimSpace(os.Getenv("FEEDWEIR_LOG_LEVEL")))
	if _, ok := applog.ParseLevel(logLevel); !ok || logLevel == "" {
		logLevel = "info"
	} else if logLevel == "warning" {
		logLevel = "warn"
	}
	logFormat := applog.NormalizeFormat(os.Getenv("FEEDWEIR_LOG_FORMAT"))
	logMaxSizeMB := parseIntEnvClamped("FEEDWEIR_LOG_MAX_SIZE_MB", 10, 0, 100)
	logMaxFiles := parseIntEnvClamped("FEEDWEIR_LOG_MAX_FILES", 5, 1, 20)

	var warnings []string
	trustedProxies, proxyWarnings := parseTrustedProxies(os.Getenv("FEEDWEIR_TRUSTED_PROXIES"))
	warnings = append(warnings, proxyWarnings...)
	if storageDir != absDataDir {
		overrides := []struct {
			envKey      string
			resolvedDir string
		}{
			{envKey: "FEEDWEIR_ASSETS_DIR", resolvedDir: assetsDir},
			{envKey: "FEEDWEIR_BACKUPS_DIR", resolvedDir: backupsDir},
			{envKey: "FEEDWEIR_EXPORTS_DIR", resolvedDir: exportsDir},
		}
		for _, item := range overrides {
			if strings.TrimSpace(os.Getenv(item.envKey)) == "" {
				continue
			}
			if isPathWithin(storageDir, item.resolvedDir) {
				continue
			}
			if _, statErr := os.Stat(item.resolvedDir); errors.Is(statErr, os.ErrNotExist) {
				warnings = append(warnings, fmt.Sprintf(
					"%s overrides storage_dir (%s) to %s which did not exist before startup; if migrating from legacy 4-mount Compose to /storage, remove %s to avoid writing into an unmounted or container-ephemeral directory",
					item.envKey, storageDir, item.resolvedDir, item.envKey,
				))
			} else {
				warnings = append(warnings, fmt.Sprintf(
					"%s explicitly overrides storage_dir (%s) to external path %s",
					item.envKey, storageDir, item.resolvedDir,
				))
			}
		}
	}

	cfg := &Config{
		Addr:              addr,
		DataDir:           absDataDir,
		StorageDir:        storageDir,
		AssetsDir:         assetsDir,
		BackupsDir:        backupsDir,
		ExportsDir:        exportsDir,
		SQLiteCacheMB:     parseIntEnvClamped("FEEDWEIR_SQLITE_CACHE_MB", 8, 2, 2048),
		SQLiteMmapMB:      parseIntEnvClamped("FEEDWEIR_SQLITE_MMAP_MB", 0, 0, 4096),
		SQLiteReadConns:   parseIntEnvClamped("FEEDWEIR_SQLITE_READ_CONNS", 4, 0, 16),
		ThumbCacheMB:      parseIntEnvClamped("FEEDWEIR_THUMB_CACHE_MB", 4, 0, 64),
		ProxyURL:          resolveProxyURLFromEnv(),
		RendererURL:       strings.TrimSpace(os.Getenv("FEEDWEIR_RENDERER_URL")),
		RendererToken:     strings.TrimSpace(os.Getenv("FEEDWEIR_RENDERER_TOKEN")),
		CORSOrigins:       parseCORSOrigins(os.Getenv("FEEDWEIR_CORS_ORIGINS")),
		TrustedProxies:    trustedProxies,
		SecureCookie:      secureCookie,
		AllowPrivateFeeds: allowPrivate,
		LogLevel:          logLevel,
		LogFormat:         logFormat,
		LogsDir:           logsDir,
		LogMaxSizeMB:      logMaxSizeMB,
		LogMaxFiles:       logMaxFiles,
		Warnings:          warnings,
	}

	dirs := []string{cfg.DataDir, cfg.StorageDir, cfg.AssetsDir, cfg.BackupsDir, cfg.ExportsDir}
	if cfg.LogMaxSizeMB > 0 {
		dirs = append(dirs, cfg.LogsDir)
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}
