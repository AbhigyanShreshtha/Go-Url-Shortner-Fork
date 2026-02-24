package main

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/lib/pq"
	"go.uber.org/zap"
	"url-shortner/internal/config"
	"url-shortner/internal/handlers"
	"url-shortner/internal/httpserver"
	"url-shortner/internal/logger"
	"url-shortner/internal/migrate"
	"url-shortner/internal/service"
	"url-shortner/internal/store/postgres"
	rediscache "url-shortner/internal/store/redis"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}

	appLogger, err := logger.New()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "create logger: %v\n", err)
		os.Exit(1)
	}
	defer func() {
		_ = appLogger.Sync()
	}()

	db, err := connectPostgresWithRetry(cfg, appLogger)
	if err != nil {
		appLogger.Fatal("failed to connect to postgres", zap.Error(err))
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			appLogger.Error("failed to close postgres", zap.Error(closeErr))
		}
	}()

	migrateCtx, cancelMigrate := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelMigrate()
	if err := migrate.Run(migrateCtx, db); err != nil {
		appLogger.Fatal("failed to run migrations", zap.Error(err))
	}
	appLogger.Info("postgres migrations completed")

	repo := postgres.NewRepository(db, cfg.DBTimeout)

	cache, redisErr := rediscache.NewCache(cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB, cfg.DBTimeout, cfg.CacheDefaultTTL)
	if redisErr != nil {
		appLogger.Warn("redis unavailable, cache disabled", zap.Error(redisErr), zap.String("redis_addr", cfg.RedisAddr))
	} else {
		appLogger.Info("redis connected", zap.String("redis_addr", cfg.RedisAddr))
	}
	defer func() {
		if closeErr := cache.Close(); closeErr != nil {
			appLogger.Error("failed to close redis cache", zap.Error(closeErr))
		}
	}()

	linkService := service.NewLinkService(repo, cache, appLogger, cfg.BaseURL, cfg.CacheDefaultTTL)
	authService, err := service.NewAuthService(repo, appLogger, cfg.JWTSecret, cfg.JWTTTL)
	if err != nil {
		appLogger.Fatal("failed to initialize auth service", zap.Error(err))
	}

	h := handlers.NewHandler(linkService, authService, appLogger)
	router := httpserver.NewRouter(
		h,
		httpserver.AccessLog(appLogger),
		httpserver.Recoverer(appLogger),
		authService,
		appLogger,
	)

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      router,
		ReadTimeout:  cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout,
		IdleTimeout:  cfg.IdleTimeout,
	}

	go func() {
		appLogger.Info("starting server", zap.String("addr", srv.Addr))
		if serveErr := srv.ListenAndServe(); serveErr != nil && serveErr != http.ErrServerClosed {
			appLogger.Fatal("server failed", zap.Error(serveErr))
		}
	}()

	waitForShutdown(srv, cfg.ShutdownTimeout, appLogger)
}

func waitForShutdown(srv *http.Server, shutdownTimeout time.Duration, logger *zap.Logger) {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	logger.Info("shutdown signal received", zap.String("signal", sig.String()))

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("graceful shutdown failed", zap.Error(err))
		if closeErr := srv.Close(); closeErr != nil {
			logger.Error("force close failed", zap.Error(closeErr))
		}
	}
	logger.Info("server stopped")
}

func connectPostgresWithRetry(cfg config.Config, logger *zap.Logger) (*sql.DB, error) {
	var lastErr error
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))

	for attempt := 1; attempt <= cfg.PostgresConnectRetries; attempt++ {
		db, err := sql.Open("postgres", cfg.PostgresDSN)
		if err != nil {
			lastErr = err
		} else {
			db.SetMaxOpenConns(20)
			db.SetMaxIdleConns(5)
			db.SetConnMaxLifetime(30 * time.Minute)
			db.SetConnMaxIdleTime(5 * time.Minute)

			pingCtx, cancel := context.WithTimeout(context.Background(), cfg.DBTimeout)
			pingErr := db.PingContext(pingCtx)
			cancel()
			if pingErr == nil {
				return db, nil
			}

			_ = db.Close()
			lastErr = pingErr
		}

		if attempt == cfg.PostgresConnectRetries {
			break
		}

		backoff := cfg.PostgresMinBackoff * time.Duration(1<<(attempt-1))
		if backoff > cfg.PostgresMaxBackoff {
			backoff = cfg.PostgresMaxBackoff
		}

		jitterWindow := backoff / 2
		sleepFor := backoff
		if jitterWindow > 0 {
			sleepFor = backoff/2 + time.Duration(rng.Int63n(int64(jitterWindow)))
		}

		logger.Warn(
			"postgres connection failed, retrying",
			zap.Int("attempt", attempt),
			zap.Duration("retry_in", sleepFor),
			zap.Error(lastErr),
		)
		time.Sleep(sleepFor)
	}

	return nil, fmt.Errorf("postgres unavailable after %d attempts: %w", cfg.PostgresConnectRetries, lastErr)
}
