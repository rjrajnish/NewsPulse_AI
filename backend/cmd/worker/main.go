// Command worker runs ingestion, indexing, trend detection and the sweeper.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/rjrajnish/newspulse-ai/backend/internal/article"
	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
	"github.com/rjrajnish/newspulse-ai/backend/internal/ingest"
	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
	"github.com/rjrajnish/newspulse-ai/backend/internal/source"
	"github.com/rjrajnish/newspulse-ai/backend/internal/story"
)

func main() {
	platform.SetupLogging("worker")
	if err := run(); err != nil {
		slog.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	pool, err := platform.OpenPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	rdb, err := platform.OpenRedis(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()

	q := db.New(pool)
	_, emb := llm.New(cfg, llm.NewDBLedger(q, cfg.Prices))
	articles, stories := article.NewRepository(q), story.NewRepository(pool)
	host, _ := os.Hostname()
	indexer := &ingest.Indexer{Articles: articles, Stories: stories, Embedder: emb, Redis: rdb, Threshold: cfg.ClusterThreshold,
		Workers: cfg.IndexWorkers, Name: fmt.Sprintf("%s-%d", host, os.Getpid()), MinIdle: 4 * time.Minute} // Longer than one job may run.
	if err := indexer.EnsureGroup(ctx); err != nil {
		slog.Warn("redis is not ready, the indexer will retry", "error", err)
	}

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	metrics := &http.Server{Addr: cfg.WorkerMetricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := metrics.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("metrics server", "error", err)
		}
	}()
	defer metrics.Close()

	jobs := []func(context.Context){
		(&ingest.Collector{Sources: source.NewRepository(q), Articles: articles, Redis: rdb, Fetcher: ingest.NewFetcher(), Workers: cfg.FetchWorkers}).Run,
		indexer.Run,
		(&ingest.Sweeper{Articles: articles, Redis: rdb}).Run,
		(&story.TrendEngine{Repo: stories, Redis: rdb, Threshold: cfg.TrendThreshold}).Run,
	}
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Go(func() { job(ctx) })
	}
	slog.Info("worker running")
	wg.Wait() // Each job returns once ctx ends and its current work is done.
	slog.Info("worker finished")
	return nil
}
