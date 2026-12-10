package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"bithop/internal/analytics"
	"bithop/internal/cache"
	"bithop/internal/config"
	"bithop/internal/httpapi"
	"bithop/internal/idgen"
	"bithop/internal/ratelimit"
	"bithop/internal/storage"
	"bithop/web"
)

func main() {
	cfg := config.Load()

	gen, err := idgen.NewSnowflake(cfg.NodeID)
	if err != nil {
		log.Fatalf("idgen init failed: %v", err)
	}

	repo, err := storage.NewFileStore(cfg.DataFile)
	if err != nil {
		log.Fatalf("storage init failed: %v", err)
	}

	run(cfg, gen, repo)
}

func run(cfg config.Config, gen *idgen.Snowflake, repo *storage.FileStore) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var l2 *cache.RedisRESPClient
	l2Online := false
	if cfg.RedisAddr != "" {
		l2 = cache.NewRedisRESPClient(cfg.RedisAddr, cfg.RedisPassword)
		if err := l2.Ping(); err == nil {
			l2Online = true
			log.Printf("connected to Redis L2 cache at %s", cfg.RedisAddr)
		} else {
			log.Printf("Redis L2 unavailable at %s (%v); running with L1 sharded LRU only", cfg.RedisAddr, err)
		}
	}

	pipeline := analytics.NewPipeline(repo, cfg.AnalyticsWorkers, cfg.AnalyticsBuffer)
	pipeline.Start(ctx)

	apiLimiter := ratelimit.New(cfg.DefaultRateCap*2, cfg.DefaultRateRPS*2, ratelimit.AlgoTokenBucket)
	labLimiter := ratelimit.New(cfg.DefaultRateCap, cfg.DefaultRateRPS, ratelimit.AlgoTokenBucket)

	staticFS := httpapi.StaticFSOrDisk(web.StaticFS(), cfg.DevStaticDir)
	srv := httpapi.NewServerDefaultCache(cfg, gen, repo, l2, l2Online, apiLimiter, labLimiter, pipeline, staticFS)

	log.Printf("BitHop node #%d listening on http://localhost%s (data: %s, redis_l2: %v)",
		cfg.NodeID, cfg.Addr, cfg.DataFile, l2Online)

	if err := httpapi.ListenAndServeGraceful(ctx, cfg.Addr, srv.Handler()); err != nil {
		log.Fatalf("http server error: %v", err)
	}

	log.Printf("draining analytics pipeline and flushing storage...")
	pipeline.Wait()
	_ = repo.Flush()
	log.Printf("BitHop shutdown complete")
}
