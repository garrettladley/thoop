package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/garrettladley/thoop/internal/migrations/postgres"
	"github.com/garrettladley/thoop/internal/oauth"
	xpostgres "github.com/garrettladley/thoop/internal/postgres"
	xredis "github.com/garrettladley/thoop/internal/redis"
	"github.com/garrettladley/thoop/internal/server"
	"github.com/garrettladley/thoop/internal/server/handler"
	servermw "github.com/garrettladley/thoop/internal/server/middleware"
	"github.com/garrettladley/thoop/internal/service/auth"
	"github.com/garrettladley/thoop/internal/service/notification"
	"github.com/garrettladley/thoop/internal/service/proxy"
	"github.com/garrettladley/thoop/internal/service/token"
	"github.com/garrettladley/thoop/internal/service/user"
	"github.com/garrettladley/thoop/internal/service/webhook"
	"github.com/garrettladley/thoop/internal/storage"
	"github.com/garrettladley/thoop/internal/xhttp/middleware"
	"github.com/garrettladley/thoop/internal/xslog"
	"github.com/joho/godotenv"
	"github.com/redis/go-redis/v9"
)

const (
	keyPort             = "port"
	keyPerUserDay       = "per_user_day"
	keyGlobalMinute     = "global_minute"
	keyGlobalDay        = "global_day"
	keyReserveBuffer    = "reserve_buffer"
	keyMinPerUserMinute = "min_per_user_minute"
	keyActiveWindowSec  = "active_window_sec"
)

func main() {
	_ = godotenv.Load()

	logger := xslog.NewLoggerFromEnv(os.Stdout)
	slog.SetDefault(logger)

	ctx := context.Background()
	if err := run(ctx, logger); err != nil {
		logger.ErrorContext(ctx, "fatal error", xslog.Error(err))
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := server.ReadConfig()
	if err != nil {
		return fmt.Errorf("failed to read config: %w", err)
	}

	db, err := initPostgres(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("failed to initialize postgres: %w", err)
	}
	defer db.Close()

	redisClient, err := xredis.New(ctx, xredis.Config{URL: cfg.Redis.URL})
	if err != nil {
		return fmt.Errorf("failed to initialize redis client: %w", err)
	}

	backend, err := initBackend(ctx, cfg, redisClient, logger)
	if err != nil {
		return fmt.Errorf("failed to initialize storage backend: %w", err)
	}
	defer func() {
		if err := backend.Close(); err != nil {
			logger.ErrorContext(ctx, "failed to close backend", xslog.Error(err))
		}
	}()

	whoopLimiter := initWhoopLimiter(ctx, cfg, redisClient, logger)
	tokenCache := initTokenCache(ctx, redisClient, logger)
	notificationStore := initNotificationStore(ctx, db, redisClient, logger)

	// Services
	userService := user.NewPostgresService(db)
	tokenService := token.NewValidator(tokenCache, whoopLimiter)
	notificationService := notification.NewStore(notificationStore)
	webhookService := webhook.NewProcessor(cfg.Whoop.ClientSecret, notificationStore)
	proxyService := proxy.NewProxy(whoopLimiter, proxy.RateLimitConfig{
		PerUserDayLimit:   cfg.WhoopRateLimit.PerUserDayLimit,
		GlobalMinuteLimit: cfg.WhoopRateLimit.GlobalMinuteLimit,
		GlobalDayLimit:    cfg.WhoopRateLimit.GlobalDayLimit,
	})
	authService := auth.NewOAuth(
		oauth.NewConfig(cfg),
		backend, // StateStore
		userService,
		whoopLimiter,
	)

	// Handlers
	authHandler := handler.NewAuth(authService)
	webhookHandler := handler.NewWebhook(webhookService)
	proxyHandler := handler.NewProxy(proxyService)
	notificationsHandler := handler.NewNotifications(notificationService)
	sseHandler := handler.NewSSE(notificationService)
	apiHandler := handler.NewAPI(authHandler, notificationsHandler)

	mux := http.NewServeMux()

	// Unauthenticated routes - protected by global IP rate limiter
	unauthedMux := http.NewServeMux()
	unauthedMux.HandleFunc("GET /auth/start", authHandler.HandleAuthStart)
	unauthedMux.HandleFunc("GET /auth/callback", authHandler.HandleAuthCallback)
	unauthedMux.Handle("/auth/refresh", apiHandler)
	unauthedMux.HandleFunc("POST /webhooks/whoop", webhookHandler.HandleWebhook)
	unauthedMux.HandleFunc("GET /health", handler.HandleHealth)
	unauthedMux.HandleFunc("GET /privacy", handler.HandlePrivacy)
	unauthedWrapped := middleware.Chain(unauthedMux,
		servermw.RateLimitWithBackend(backend),
	)
	mux.Handle("/auth/", unauthedWrapped)
	mux.Handle("/webhooks/", unauthedWrapped)
	mux.Handle("/health", unauthedWrapped)
	mux.Handle("/privacy", unauthedWrapped)

	// Authenticated routes - protected by API key + WHOOP token + rate limiter
	whoopMux := http.NewServeMux()
	whoopMux.HandleFunc("/api/whoop/", proxyHandler.HandleWhoopProxy)
	whoopWrapped := middleware.Chain(whoopMux,
		middleware.VersionCheck,
		servermw.APIKeyAuth(userService),
		servermw.BearerAuth(tokenService),
	)
	mux.Handle("/api/whoop/", whoopWrapped)

	notificationsMux := http.NewServeMux()
	notificationsMux.Handle("/api/notifications", apiHandler)
	notificationsMux.Handle("/api/notifications/ack", apiHandler)
	notificationsMux.HandleFunc("GET /api/notifications/stream", sseHandler.HandleStream)
	notificationsWrapped := middleware.Chain(notificationsMux,
		servermw.APIKeyAuth(userService),
		servermw.BearerAuth(tokenService),
	)
	mux.Handle("/api/notifications", notificationsWrapped)
	mux.Handle("/api/notifications/ack", notificationsWrapped)
	mux.Handle("/api/notifications/stream", notificationsWrapped)

	wrapped := withGlobalMiddleware(mux, logger)

	httpServer := &http.Server{
		Handler:           wrapped,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0, // disabled for SSE; use SetWriteDeadline per-request
		IdleTimeout:       60 * time.Second,
	}

	httpServer.RegisterOnShutdown(sseHandler.Shutdown)

	var listenCfg net.ListenConfig
	listener, err := listenCfg.Listen(ctx, "tcp", ":"+cfg.Port)
	if err != nil {
		return fmt.Errorf("failed to listen: %w", err)
	}

	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)

	logger.InfoContext(ctx, "starting server",
		xslog.Version(),
		slog.String(keyPort, cfg.Port))

	return serve(ctx, httpServer, listener, done, logger)
}

// withGlobalMiddleware wraps h, outermost first. The logger must see the IDs, and
// Logging and Recovery must see the logger; Recovery is inside Logging so that a
// panicking request is still logged with its status.
func withGlobalMiddleware(h http.Handler, logger *slog.Logger) http.Handler {
	return middleware.Chain(h,
		middleware.SecurityHeaders,
		middleware.RequestID(),
		middleware.ClientSessionID,
		middleware.Logger(logger),
		middleware.Logging,
		middleware.Recovery,
		middleware.Gzip,
	)
}

// serve runs httpServer until it fails or done receives a signal, then shuts it
// down gracefully.
func serve(ctx context.Context, httpServer *http.Server, listener net.Listener, done <-chan os.Signal, logger *slog.Logger) error {
	// cancelled only after the graceful shutdown, so in-flight requests can finish
	baseCtx, cancelBase := context.WithCancel(ctx)
	defer cancelBase()
	httpServer.BaseContext = func(net.Listener) context.Context { return baseCtx }

	serveErr := make(chan error, 1)
	go func() { serveErr <- httpServer.Serve(listener) }()

	select {
	case err := <-serveErr:
		return fmt.Errorf("server error: %w", err)
	case <-done:
	}
	logger.InfoContext(ctx, "shutdown signal received, initiating graceful shutdown")

	shutdownCtx, cancelShutdown := context.WithTimeout(ctx, 30*time.Second)
	defer cancelShutdown()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("server shutdown failed: %w", err)
	}

	logger.InfoContext(ctx, "server stopped")
	return nil
}

func initBackend(ctx context.Context, cfg server.Config, redisClient *redis.Client, logger *slog.Logger) (storage.Backend, error) {
	logger.InfoContext(ctx, "initializing Redis backend")
	backend, err := storage.NewRedisBackend(storage.RedisConfig{Client: redisClient}, int(cfg.RateLimit.Limit))
	if err != nil {
		return nil, fmt.Errorf("failed to create redis backend: %w", err)
	}
	return backend, nil
}

func initWhoopLimiter(ctx context.Context, cfg server.Config, redisClient *redis.Client, logger *slog.Logger) storage.WhoopRateLimiter {
	whoopCfg := storage.WhoopRateLimiterConfig{
		PerUserDayLimit:       cfg.WhoopRateLimit.PerUserDayLimit,
		GlobalMinuteLimit:     cfg.WhoopRateLimit.GlobalMinuteLimit,
		GlobalDayLimit:        cfg.WhoopRateLimit.GlobalDayLimit,
		ReserveBuffer:         cfg.WhoopRateLimit.ReserveBuffer,
		MinPerUserMinuteLimit: cfg.WhoopRateLimit.MinPerUserMinuteLimit,
		ActiveWindowSeconds:   cfg.WhoopRateLimit.ActiveWindowSeconds,
	}

	logger.InfoContext(ctx, "initializing WHOOP rate limiter (dynamic)",
		slog.Int(keyPerUserDay, whoopCfg.PerUserDayLimit),
		slog.Int(keyGlobalMinute, whoopCfg.GlobalMinuteLimit),
		slog.Int(keyGlobalDay, whoopCfg.GlobalDayLimit),
		slog.Int(keyReserveBuffer, whoopCfg.ReserveBuffer),
		slog.Int(keyMinPerUserMinute, whoopCfg.MinPerUserMinuteLimit),
		slog.Int(keyActiveWindowSec, whoopCfg.ActiveWindowSeconds))

	return storage.NewWhoopRedisLimiter(storage.RedisConfig{Client: redisClient}, whoopCfg)
}

func initTokenCache(ctx context.Context, redisClient *redis.Client, logger *slog.Logger) storage.TokenCache {
	logger.InfoContext(ctx, "initializing token cache")
	return storage.NewRedisTokenCache(storage.RedisConfig{Client: redisClient})
}

func initNotificationStore(ctx context.Context, db xpostgres.DB, redisClient *redis.Client, logger *slog.Logger) storage.NotificationStore {
	logger.InfoContext(ctx, "initializing notification store (PostgreSQL + Redis pub/sub)")
	return storage.NewHybridNotificationStore(db.Pool(), redisClient)
}

func initPostgres(ctx context.Context, cfg server.Config, logger *slog.Logger) (xpostgres.DB, error) {
	logger.InfoContext(ctx, "initializing PostgreSQL")

	db, err := xpostgres.New(ctx, xpostgres.DefaultConfig(cfg.Database.URL))
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}

	if err := postgres.Apply(ctx, db.Pool()); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrations: %w", err)
	}

	return db, nil
}
