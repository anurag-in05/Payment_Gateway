package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/anurag/payment-gateway/internal/api"
	"github.com/anurag/payment-gateway/internal/db"
	"github.com/anurag/payment-gateway/internal/idempotency"
	"github.com/anurag/payment-gateway/internal/lock"
	"github.com/anurag/payment-gateway/internal/queue"
	redisclient "github.com/anurag/payment-gateway/internal/redis"
	"github.com/anurag/payment-gateway/internal/replay"
	"github.com/anurag/payment-gateway/internal/repository"
	"github.com/anurag/payment-gateway/internal/service"
	"github.com/anurag/payment-gateway/internal/worker"
	"github.com/anurag/payment-gateway/pkg/configs"
)

func main() {
	// ── Logger ───────────────────────────────────────────────────────────
	// JSON structured logger written to stdout; everything uses slog.Default().
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))
	slog.SetDefault(logger)

	// ── Config ───────────────────────────────────────────────────────────
	// Loads .env then env vars; exits immediately if required vars are missing.
	cfg, err := configs.Load()
	if err != nil {
		logger.Error("failed to load config", slog.String("error", err.Error()))
		os.Exit(1)
	}
	logger.Info("configuration loaded",
		slog.String("port", cfg.ServerPort),
		slog.String("log_level", cfg.LogLevel),
	)

	// ── Database ─────────────────────────────────────────────────────────
	// Opens a pgx connection pool and pings Postgres; exits if unreachable.
	ctx := context.Background()
	pool, err := db.NewPool(ctx, cfg.DBDSN)
	if err != nil {
		logger.Error("failed to connect to database", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer pool.Close()
	logger.Info("database connected")

	// ── Redis ────────────────────────────────────────────────────────────
	// Redis client used for distributed locking (Phase 4) and job queue (Phase 5).
	rdb, err := redisclient.NewClient(ctx, cfg.RedisAddr)
	if err != nil {
		logger.Error("failed to connect to redis", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer rdb.Close()
	logger.Info("redis connected", slog.String("addr", cfg.RedisAddr))

	// ── Repositories ─────────────────────────────────────────────────────
	// All repos share the same pool; swap to in-memory variants for unit tests.
	paymentRepo := repository.NewPostgresPaymentRepository(pool)
	dlqRepo := repository.NewPostgresDLQRepository(pool)
	idempRepo := idempotency.NewPostgresRepository(pool)

	// ── Services & Middleware ─────────────────────────────────────────────
	locker := lock.NewLocker(rdb, 0)   // Redis SET NX, 30 s TTL
	jobQueue := queue.NewQueue(rdb)     // Redis list-based FIFO queue
	paymentService := service.NewPaymentService(paymentRepo, dlqRepo, jobQueue, locker, cfg.MaxRetries, logger)
	idempSvc := idempotency.NewService(idempRepo, logger)

	// ── Worker Pool ───────────────────────────────────────────────────────
	// Workers run in the background; they stop when workerCtx is cancelled.
	workerCtx, workerCancel := context.WithCancel(ctx)
	defer workerCancel()

	workerPool := worker.NewPool(cfg.WorkerCount, jobQueue, paymentService, logger)
	go workerPool.Start(workerCtx)

	// ── Replay Service ────────────────────────────────────────────────────
	replaySvc := replay.NewService(paymentRepo, dlqRepo, jobQueue, logger)

	// ── Handler & Router ─────────────────────────────────────────────────
	paymentHandler := api.NewPaymentHandler(paymentService, replaySvc, logger)
	router := api.NewRouter(paymentHandler, idempSvc, logger)

	// ── HTTP Server ──────────────────────────────────────────────────────
	// Timeouts prevent slow-client attacks; server runs in a goroutine so main
	// can block on the shutdown signal below.
	addr := fmt.Sprintf(":%s", cfg.ServerPort)
	srv := &http.Server{
		Addr:         addr,
		Handler:      router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		logger.Info("server starting", slog.String("addr", addr))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("server failed", slog.String("error", err.Error()))
			os.Exit(1)
		}
	}()

	// ── Graceful Shutdown ────────────────────────────────────────────────
	// Waits for SIGINT/SIGTERM, then gives in-flight requests 30 s to drain.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	sig := <-quit
	logger.Info("shutting down", slog.String("signal", sig.String()))

	// Stop workers first — they'll finish their current job then exit.
	workerCancel()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("server forced to shutdown", slog.String("error", err.Error()))
		os.Exit(1)
	}
	logger.Info("server stopped gracefully")
}
