package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clearEnvForConfigTest(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"FEEDWEIR_ADDR",
		"FEEDWEIR_IN_CONTAINER",
		"FEEDWEIR_DATA_DIR",
		"FEEDWEIR_STORAGE_DIR",
		"FEEDWEIR_ASSETS_DIR",
		"FEEDWEIR_BACKUPS_DIR",
		"FEEDWEIR_EXPORTS_DIR",
		"FEEDWEIR_LOGS_DIR",
		"FEEDWEIR_LOG_MAX_SIZE_MB",
		"FEEDWEIR_LOG_MAX_FILES",
		"FEEDWEIR_SQLITE_CACHE_MB",
		"FEEDWEIR_SQLITE_MMAP_MB",
		"FEEDWEIR_SQLITE_READ_CONNS",
		"FEEDWEIR_THUMB_CACHE_MB",
		"FEEDWEIR_PROXY_URL",
		"HTTPS_PROXY",
		"https_proxy",
		"HTTP_PROXY",
		"http_proxy",
		"ALL_PROXY",
		"all_proxy",
		"FEEDWEIR_RENDERER_URL",
		"FEEDWEIR_RENDERER_TOKEN",
		"FEEDWEIR_CORS_ORIGINS",
		"FEEDWEIR_TRUSTED_PROXIES",
		"FEEDWEIR_SECURE_COOKIE",
		"FEEDWEIR_ALLOW_PRIVATE_FEEDS",
		"FEEDWEIR_LOG_LEVEL",
		"FEEDWEIR_LOG_FORMAT",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("FEEDWEIR_DATA_DIR", t.TempDir())
}

func TestLoadProxyEnvPrecedenceAndNormalization(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "empty when unset",
			env:  nil,
			want: "",
		},
		{
			name: "FEEDWEIR_PROXY_URL overrides standard proxy envs",
			env: map[string]string{
				"FEEDWEIR_PROXY_URL": "socks5h://192.168.1.2:1080",
				"HTTPS_PROXY":        "http://192.168.1.2:7890",
				"HTTP_PROXY":         "http://192.168.1.2:7891",
			},
			want: "socks5h://192.168.1.2:1080",
		},
		{
			name: "HTTPS_PROXY overrides HTTP_PROXY and ALL_PROXY",
			env: map[string]string{
				"HTTPS_PROXY": "http://192.168.1.2:7890",
				"HTTP_PROXY":  "http://192.168.1.2:7891",
				"ALL_PROXY":   "socks5://192.168.1.2:1080",
			},
			want: "http://192.168.1.2:7890",
		},
		{
			name: "lowercase https_proxy used when HTTPS_PROXY unset",
			env: map[string]string{
				"https_proxy": "http://192.168.1.2:7892",
				"HTTP_PROXY":  "http://192.168.1.2:7891",
			},
			want: "http://192.168.1.2:7892",
		},
		{
			name: "HTTP_PROXY host:port normalized with http scheme",
			env: map[string]string{
				"HTTP_PROXY": "192.168.1.2:7890",
			},
			want: "http://192.168.1.2:7890",
		},
		{
			name: "all_proxy fallback",
			env: map[string]string{
				"all_proxy": "socks5://192.168.1.2:1080",
			},
			want: "socks5://192.168.1.2:1080",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearEnvForConfigTest(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.ProxyURL != tc.want {
				t.Fatalf("ProxyURL = %q, want %q", cfg.ProxyURL, tc.want)
			}
		})
	}
}

func TestLoadLogConfigDefaultsAndValidation(t *testing.T) {
	cases := []struct {
		name       string
		level      string
		format     string
		wantLevel  string
		wantFormat string
	}{
		{name: "defaults", wantLevel: "info", wantFormat: "text"},
		{name: "debug json uppercase", level: "DEBUG", format: "JSON", wantLevel: "debug", wantFormat: "json"},
		{name: "warning normalized", level: "warning", format: "text", wantLevel: "warn", wantFormat: "text"},
		{name: "invalid fallback", level: "verbose", format: "xml", wantLevel: "info", wantFormat: "text"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearEnvForConfigTest(t)
			if tc.level != "" {
				t.Setenv("FEEDWEIR_LOG_LEVEL", tc.level)
			}
			if tc.format != "" {
				t.Setenv("FEEDWEIR_LOG_FORMAT", tc.format)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.LogLevel != tc.wantLevel || cfg.LogFormat != tc.wantFormat {
				t.Fatalf("got (%q, %q), want (%q, %q)", cfg.LogLevel, cfg.LogFormat, tc.wantLevel, tc.wantFormat)
			}
		})
	}
}

func TestLoadCacheDefaults(t *testing.T) {
	clearEnvForConfigTest(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.SQLiteCacheMB != 8 {
		t.Fatalf("SQLiteCacheMB = %d, want 8", cfg.SQLiteCacheMB)
	}
	if cfg.SQLiteReadConns != 4 {
		t.Fatalf("SQLiteReadConns = %d, want 4", cfg.SQLiteReadConns)
	}
	if cfg.ThumbCacheMB != 4 {
		t.Fatalf("ThumbCacheMB = %d, want 4", cfg.ThumbCacheMB)
	}
}

func TestLoadSQLiteReadConnsClamping(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"", 4},
		{"0", 0},
		{"-1", 0},
		{"2", 2},
		{"99", 16},
		{"invalid", 4},
	}
	for _, tc := range cases {
		clearEnvForConfigTest(t)
		t.Setenv("FEEDWEIR_SQLITE_READ_CONNS", tc.raw)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("raw=%q Load() error = %v", tc.raw, err)
		}
		if cfg.SQLiteReadConns != tc.want {
			t.Fatalf("raw=%q SQLiteReadConns = %d, want %d", tc.raw, cfg.SQLiteReadConns, tc.want)
		}
	}
}

func setContainerTestPaths(t *testing.T, dataDir, storageDir string, markers []string) {
	t.Helper()
	origData := containerDataDir
	origStorage := containerStorageDir
	origMarkers := containerEnvMarkers
	containerDataDir = dataDir
	containerStorageDir = storageDir
	containerEnvMarkers = markers
	t.Cleanup(func() {
		containerDataDir = origData
		containerStorageDir = origStorage
		containerEnvMarkers = origMarkers
	})
}

func TestLoadStorageDirResolution(t *testing.T) {
	type storageCase struct {
		name               string
		setup              func(t *testing.T) (wantStorage, wantAssets, wantBackups, wantExports, wantLogs string)
		wantErrSubstr      string
		wantWarningCount   int
		wantWarningSubstrs []string
	}

	cases := []storageCase{
		{
			name: "non-container single dir default keeps cold subdirs under data dir",
			setup: func(t *testing.T) (string, string, string, string, string) {
				dataDir := t.TempDir()
				t.Setenv("FEEDWEIR_DATA_DIR", dataDir)
				return dataDir, filepath.Join(dataDir, "assets"), filepath.Join(dataDir, "backups"), filepath.Join(dataDir, "exports"), filepath.Join(dataDir, "logs")
			},
		},
		{
			name: "container data mode with missing storage falls back to data dir",
			setup: func(t *testing.T) (string, string, string, string, string) {
				fakeData := t.TempDir()
				missingStorage := filepath.Join(t.TempDir(), "not-mounted")
				setContainerTestPaths(t, fakeData, missingStorage, nil)
				t.Setenv("FEEDWEIR_IN_CONTAINER", "true")
				t.Setenv("FEEDWEIR_DATA_DIR", fakeData)
				return fakeData, filepath.Join(fakeData, "assets"), filepath.Join(fakeData, "backups"), filepath.Join(fakeData, "exports"), filepath.Join(fakeData, "logs")
			},
		},
		{
			name: "zero-env container storage mount auto-detected",
			setup: func(t *testing.T) (string, string, string, string, string) {
				fakeData := t.TempDir()
				fakeStorage := t.TempDir()
				setContainerTestPaths(t, fakeData, fakeStorage, nil)
				t.Setenv("FEEDWEIR_IN_CONTAINER", "true")
				t.Setenv("FEEDWEIR_DATA_DIR", fakeData)
				return fakeStorage, filepath.Join(fakeStorage, "assets"), filepath.Join(fakeStorage, "backups"), filepath.Join(fakeStorage, "exports"), filepath.Join(fakeData, "logs")
			},
		},
		{
			name: "container data dir with trailing slash still auto-detects storage",
			setup: func(t *testing.T) (string, string, string, string, string) {
				fakeData := t.TempDir()
				fakeStorage := t.TempDir()
				setContainerTestPaths(t, fakeData, fakeStorage, nil)
				t.Setenv("FEEDWEIR_IN_CONTAINER", "true")
				t.Setenv("FEEDWEIR_DATA_DIR", fakeData+string(filepath.Separator))
				return fakeStorage, filepath.Join(fakeStorage, "assets"), filepath.Join(fakeStorage, "backups"), filepath.Join(fakeStorage, "exports"), filepath.Join(fakeData, "logs")
			},
		},
		{
			name: "non-container host does not auto-hijack existing storage dir",
			setup: func(t *testing.T) (string, string, string, string, string) {
				fakeData := t.TempDir()
				fakeStorage := t.TempDir()
				missingMarker := filepath.Join(t.TempDir(), "no-dockerenv")
				setContainerTestPaths(t, fakeData, fakeStorage, []string{missingMarker})
				t.Setenv("FEEDWEIR_DATA_DIR", fakeData)
				return fakeData, filepath.Join(fakeData, "assets"), filepath.Join(fakeData, "backups"), filepath.Join(fakeData, "exports"), filepath.Join(fakeData, "logs")
			},
		},
		{
			name: "container storage path as regular file returns error",
			setup: func(t *testing.T) (string, string, string, string, string) {
				fakeData := t.TempDir()
				fakeStorageFile := filepath.Join(t.TempDir(), "storage-file")
				if err := os.WriteFile(fakeStorageFile, []byte("not-a-dir"), 0o644); err != nil {
					t.Fatalf("write fake storage file: %v", err)
				}
				setContainerTestPaths(t, fakeData, fakeStorageFile, nil)
				t.Setenv("FEEDWEIR_IN_CONTAINER", "true")
				t.Setenv("FEEDWEIR_DATA_DIR", fakeData)
				return "", "", "", "", ""
			},
			wantErrSubstr: "not a directory",
		},
		{
			name: "container storage stat permission error returns error",
			setup: func(t *testing.T) (string, string, string, string, string) {
				if os.Geteuid() == 0 {
					t.Skip("root ignores directory permission mode 0000")
				}
				fakeData := t.TempDir()
				lockedParent := filepath.Join(t.TempDir(), "locked")
				if err := os.MkdirAll(lockedParent, 0o755); err != nil {
					t.Fatalf("mkdir locked parent: %v", err)
				}
				if err := os.Chmod(lockedParent, 0o000); err != nil {
					t.Fatalf("chmod locked parent: %v", err)
				}
				t.Cleanup(func() {
					_ = os.Chmod(lockedParent, 0o755)
				})
				setContainerTestPaths(t, fakeData, filepath.Join(lockedParent, "storage"), nil)
				t.Setenv("FEEDWEIR_IN_CONTAINER", "true")
				t.Setenv("FEEDWEIR_DATA_DIR", fakeData)
				return "", "", "", "", ""
			},
			wantErrSubstr: "stat container storage path",
		},
		{
			name: "explicit FEEDWEIR_STORAGE_DIR equal to data dir disables auto split",
			setup: func(t *testing.T) (string, string, string, string, string) {
				fakeData := t.TempDir()
				fakeStorage := t.TempDir()
				setContainerTestPaths(t, fakeData, fakeStorage, nil)
				t.Setenv("FEEDWEIR_IN_CONTAINER", "true")
				t.Setenv("FEEDWEIR_DATA_DIR", fakeData)
				t.Setenv("FEEDWEIR_STORAGE_DIR", fakeData)
				return fakeData, filepath.Join(fakeData, "assets"), filepath.Join(fakeData, "backups"), filepath.Join(fakeData, "exports"), filepath.Join(fakeData, "logs")
			},
		},
		{
			name: "explicit storage dir splits cold subdirs without touching logs",
			setup: func(t *testing.T) (string, string, string, string, string) {
				dataDir := t.TempDir()
				storageDir := t.TempDir()
				t.Setenv("FEEDWEIR_DATA_DIR", dataDir)
				t.Setenv("FEEDWEIR_STORAGE_DIR", storageDir)
				return storageDir, filepath.Join(storageDir, "assets"), filepath.Join(storageDir, "backups"), filepath.Join(storageDir, "exports"), filepath.Join(dataDir, "logs")
			},
		},
		{
			name: "auto-detected storage with legacy overrides warns and respects overrides",
			setup: func(t *testing.T) (string, string, string, string, string) {
				fakeData := t.TempDir()
				fakeStorage := t.TempDir()
				existingAssets := t.TempDir()
				missingBackups := filepath.Join(t.TempDir(), "stale-backups")
				missingExports := filepath.Join(t.TempDir(), "stale-exports")
				setContainerTestPaths(t, fakeData, fakeStorage, nil)
				t.Setenv("FEEDWEIR_IN_CONTAINER", "true")
				t.Setenv("FEEDWEIR_DATA_DIR", fakeData)
				t.Setenv("FEEDWEIR_ASSETS_DIR", existingAssets)
				t.Setenv("FEEDWEIR_BACKUPS_DIR", missingBackups)
				t.Setenv("FEEDWEIR_EXPORTS_DIR", missingExports)
				return fakeStorage, existingAssets, missingBackups, missingExports, filepath.Join(fakeData, "logs")
			},
			wantWarningCount: 3,
			wantWarningSubstrs: []string{
				"FEEDWEIR_ASSETS_DIR explicitly overrides storage_dir",
				"FEEDWEIR_BACKUPS_DIR overrides storage_dir",
				"did not exist before startup",
				"FEEDWEIR_EXPORTS_DIR overrides storage_dir",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearEnvForConfigTest(t)
			wantStorage, wantAssets, wantBackups, wantExports, wantLogs := tc.setup(t)
			cfg, err := Load()
			if tc.wantErrSubstr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrSubstr) {
					t.Fatalf("Load() error = %v, want substring %q", err, tc.wantErrSubstr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.StorageDir != wantStorage ||
				cfg.AssetsDir != wantAssets ||
				cfg.BackupsDir != wantBackups ||
				cfg.ExportsDir != wantExports ||
				cfg.LogsDir != wantLogs {
				t.Fatalf(
					"got (storage=%q, assets=%q, backups=%q, exports=%q, logs=%q), want (%q, %q, %q, %q, %q)",
					cfg.StorageDir, cfg.AssetsDir, cfg.BackupsDir, cfg.ExportsDir, cfg.LogsDir,
					wantStorage, wantAssets, wantBackups, wantExports, wantLogs,
				)
			}
			if len(cfg.Warnings) != tc.wantWarningCount {
				t.Fatalf("len(Warnings) = %d (%v), want %d", len(cfg.Warnings), cfg.Warnings, tc.wantWarningCount)
			}
			joinedWarnings := strings.Join(cfg.Warnings, "\n")
			for _, sub := range tc.wantWarningSubstrs {
				if !strings.Contains(joinedWarnings, sub) {
					t.Fatalf("Warnings = %q, missing substring %q", joinedWarnings, sub)
				}
			}
			for _, p := range []string{cfg.DataDir, cfg.StorageDir, cfg.AssetsDir, cfg.BackupsDir, cfg.ExportsDir, cfg.LogsDir} {
				info, statErr := os.Stat(p)
				if statErr != nil || !info.IsDir() {
					t.Fatalf("expected created dir %q, err=%v", p, statErr)
				}
			}
		})
	}
}

func TestLoadTrustedProxies(t *testing.T) {
	clearEnvForConfigTest(t)
	t.Setenv("FEEDWEIR_TRUSTED_PROXIES", " 127.0.0.1, 10.0.0.0/8, ::1, ::ffff:192.168.1.1, ::ffff:172.16.0.0/108, 127.0.0.1/32, bad-entry, 999.999.999.999/24 ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	want := []netip.Prefix{
		netip.MustParsePrefix("127.0.0.1/32"),
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("192.168.1.1/32"),
		netip.MustParsePrefix("172.16.0.0/12"),
	}
	if len(cfg.TrustedProxies) != len(want) {
		t.Fatalf("TrustedProxies = %v, want %v", cfg.TrustedProxies, want)
	}
	for i := range want {
		if cfg.TrustedProxies[i] != want[i] {
			t.Fatalf("TrustedProxies[%d] = %v, want %v", i, cfg.TrustedProxies[i], want[i])
		}
	}
	if len(cfg.Warnings) != 2 {
		t.Fatalf("Warnings = %v, want 2 invalid entry warnings", cfg.Warnings)
	}
}
