package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/feedweir/feedweir/internal/api"
	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/clash"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/feedweir/feedweir/internal/version"
	"github.com/feedweir/feedweir/internal/webdav"
	"github.com/feedweir/feedweir/internal/webui"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		applog.Init("info", "text", os.Stderr)
		applog.L("app").Error("load config failed", "error", applog.RedactError(err))
		os.Exit(1)
	}

	_, logCloser, logErr := applog.InitWithFile(cfg.LogLevel, cfg.LogFormat, os.Stderr, cfg.LogsDir, cfg.LogMaxSizeMB, cfg.LogMaxFiles)
	appLog := applog.L("app")
	if logCloser != nil {
		defer func() { _ = logCloser.Close() }()
	}
	if logErr != nil {
		appLog.Warn("file log init failed, falling back to stderr only", "logs_dir", cfg.LogsDir, "error", applog.RedactError(logErr))
	}
	for _, w := range cfg.Warnings {
		appLog.Warn("storage configuration warning", "warning", w)
	}

	store, err := db.OpenWithOptions(db.Options{
		DataDir:          cfg.DataDir,
		AssetsDir:        cfg.AssetsDir,
		BackupsDir:       cfg.BackupsDir,
		ExportsDir:       cfg.ExportsDir,
		CacheSizeMB:      cfg.SQLiteCacheMB,
		MmapSizeMB:       cfg.SQLiteMmapMB,
		ReadMaxOpenConns: cfg.SQLiteReadConns,
		DisableReadPool:  cfg.SQLiteReadConns == 0,
	})
	if err != nil {
		appLog.Error("open database failed", "error", applog.RedactError(err))
		os.Exit(1)
	}
	defer store.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	authSvc := auth.NewService(store, cfg.SecureCookie)
	clashSvc := clash.NewService(store, cfg.DataDir)
	clashSvc.SetDefaultProxy(cfg.ProxyURL)
	fetcherSvc := fetcher.NewService(store, cfg.ProxyURL, cfg.AllowPrivateFeeds)
	fetcherSvc.SetRendererDefaults(cfg.RendererURL, cfg.RendererToken)
	fetcherSvc.SetDynamicProxyPolicy(func() fetcher.ProxyPolicy {
		return fetcher.ProxyPolicy{
			ProxyURL:       clashSvc.ActiveProxyURL(),
			RouteAll:       clashSvc.ShouldRouteAll(),
			DirectOverride: clashSvc.IsDirectOverride(),
		}
	})
	mediaSvc := media.NewService(store)
	mediaSvc.SetThumbCacheMaxMB(cfg.ThumbCacheMB)
	fetcherSvc.SetMediaService(mediaSvc)
	apiSrv := api.NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler(), ctx)
	apiSrv.SetClashService(clashSvc)

	go clashSvc.StartFromConfig(ctx)

	fetcherSvc.SetDailyMaintenanceHook(func(ctx context.Context) {
		webdav.RunScheduledBackupsWithOverride(ctx, store, clashSvc.ActiveProxyURL(), cfg.ProxyURL, clashSvc.IsDirectOverride(), cfg.AllowPrivateFeeds)
	})
	fetcherSvc.StartScheduler(ctx)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          applog.StdErrorLogger("http"),
	}

	startupAttrs := []any{
		"version", version.NormalizedVersion(),
		"commit", version.Commit,
		"addr", cfg.Addr,
		"data_dir", cfg.DataDir,
		"storage_dir", cfg.StorageDir,
		"assets_dir", cfg.AssetsDir,
		"backups_dir", cfg.BackupsDir,
		"exports_dir", cfg.ExportsDir,
		"sqlite_cache_mb", cfg.SQLiteCacheMB,
		"sqlite_mmap_mb", cfg.SQLiteMmapMB,
		"sqlite_read_conns", cfg.SQLiteReadConns,
		"thumb_cache_mb", cfg.ThumbCacheMB,
		"secure_cookie", cfg.SecureCookie,
		"allow_private_feeds", cfg.AllowPrivateFeeds,
		"cors_origins_count", len(cfg.CORSOrigins),
		"proxy_configured", cfg.ProxyURL != "",
		"renderer_configured", cfg.RendererURL != "",
		"log_level", cfg.LogLevel,
		"log_format", cfg.LogFormat,
		"logs_dir", cfg.LogsDir,
		"log_max_size_mb", cfg.LogMaxSizeMB,
		"log_max_files", cfg.LogMaxFiles,
	}
	if version.BuildTime != "" {
		startupAttrs = append(startupAttrs, "build_time", version.BuildTime)
	}
	if cfg.ProxyURL != "" {
		startupAttrs = append(startupAttrs, "proxy_host", applog.RedactURL(cfg.ProxyURL))
	}
	if cfg.RendererURL != "" {
		startupAttrs = append(startupAttrs, "renderer_host", applog.RedactURL(cfg.RendererURL))
	}

	go func() {
		appLog.Info("FeedWeir listening", startupAttrs...)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			appLog.Error("http server stopped unexpectedly", "error", applog.RedactError(err))
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownStart := time.Now()
	appLog.Info("shutting down FeedWeir...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	apiSrv.Wait()
	fetcherSvc.Wait()
	_ = clashSvc.Close()
	appLog.Info("FeedWeir shutdown complete", "duration_ms", time.Since(shutdownStart).Milliseconds())
}
