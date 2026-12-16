package main

import (
	"context"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/feedweir/feedweir/internal/api"
	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/feedweir/feedweir/internal/webdav"
	"github.com/feedweir/feedweir/internal/webui"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	store, err := db.OpenWithOptions(db.Options{
		DataDir:     cfg.DataDir,
		AssetsDir:   cfg.AssetsDir,
		BackupsDir:  cfg.BackupsDir,
		ExportsDir:  cfg.ExportsDir,
		CacheSizeMB: cfg.SQLiteCacheMB,
		MmapSizeMB:  cfg.SQLiteMmapMB,
	})
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer store.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	authSvc := auth.NewService(store, cfg.SecureCookie)
	fetcherSvc := fetcher.NewService(store, cfg.ProxyURL, cfg.AllowPrivateFeeds)
	fetcherSvc.SetRendererDefaults(cfg.RendererURL, cfg.RendererToken)
	mediaSvc := media.NewService(store)
	mediaSvc.SetThumbCacheMaxMB(cfg.ThumbCacheMB)
	fetcherSvc.SetMediaService(mediaSvc)
	apiSrv := api.NewServer(cfg, store, authSvc, fetcherSvc, mediaSvc, webui.Handler(), ctx)

	fetcherSvc.SetDailyMaintenanceHook(func(ctx context.Context) {
		webdav.RunScheduledBackups(ctx, store, cfg.ProxyURL, cfg.AllowPrivateFeeds)
	})
	fetcherSvc.StartScheduler(ctx)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("讯堰 (FeedWeir) listening on %s (data: %s, assets: %s, backups: %s)", cfg.Addr, cfg.DataDir, cfg.AssetsDir, cfg.BackupsDir)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down FeedWeir...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	apiSrv.Wait()
	fetcherSvc.Wait()
}
