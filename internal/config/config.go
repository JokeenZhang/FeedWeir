package config

import (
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
	AssetsDir         string
	BackupsDir        string
	ExportsDir        string
	SQLiteCacheMB     int
	SQLiteMmapMB      int
	ThumbCacheMB      int
	ProxyURL          string
	RendererURL       string
	RendererToken     string
	CORSOrigins       []string
	SecureCookie      bool
	AllowPrivateFeeds bool
	LogLevel          string
	LogFormat         string
	LogsDir           string
	LogMaxSizeMB      int
	LogMaxFiles       int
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
	assetsDir, err := resolveDirEnv("FEEDWEIR_ASSETS_DIR", filepath.Join(absDataDir, "assets"))
	if err != nil {
		return nil, err
	}
	backupsDir, err := resolveDirEnv("FEEDWEIR_BACKUPS_DIR", filepath.Join(absDataDir, "backups"))
	if err != nil {
		return nil, err
	}
	exportsDir, err := resolveDirEnv("FEEDWEIR_EXPORTS_DIR", filepath.Join(absDataDir, "exports"))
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

	cfg := &Config{
		Addr:              addr,
		DataDir:           absDataDir,
		AssetsDir:         assetsDir,
		BackupsDir:        backupsDir,
		ExportsDir:        exportsDir,
		SQLiteCacheMB:     parseIntEnvClamped("FEEDWEIR_SQLITE_CACHE_MB", 8, 2, 2048),
		SQLiteMmapMB:      parseIntEnvClamped("FEEDWEIR_SQLITE_MMAP_MB", 0, 0, 4096),
		ThumbCacheMB:      parseIntEnvClamped("FEEDWEIR_THUMB_CACHE_MB", 4, 0, 64),
		ProxyURL:          resolveProxyURLFromEnv(),
		RendererURL:       strings.TrimSpace(os.Getenv("FEEDWEIR_RENDERER_URL")),
		RendererToken:     strings.TrimSpace(os.Getenv("FEEDWEIR_RENDERER_TOKEN")),
		CORSOrigins:       parseCORSOrigins(os.Getenv("FEEDWEIR_CORS_ORIGINS")),
		SecureCookie:      secureCookie,
		AllowPrivateFeeds: allowPrivate,
		LogLevel:          logLevel,
		LogFormat:         logFormat,
		LogsDir:           logsDir,
		LogMaxSizeMB:      logMaxSizeMB,
		LogMaxFiles:       logMaxFiles,
	}

	dirs := []string{cfg.DataDir, cfg.AssetsDir, cfg.BackupsDir, cfg.ExportsDir}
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
