package config

import "testing"

func clearEnvForConfigTest(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"FEEDWEIR_ADDR",
		"FEEDWEIR_DATA_DIR",
		"FEEDWEIR_ASSETS_DIR",
		"FEEDWEIR_BACKUPS_DIR",
		"FEEDWEIR_EXPORTS_DIR",
		"FEEDWEIR_SQLITE_CACHE_MB",
		"FEEDWEIR_SQLITE_MMAP_MB",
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
	if cfg.ThumbCacheMB != 4 {
		t.Fatalf("ThumbCacheMB = %d, want 4", cfg.ThumbCacheMB)
	}
}
