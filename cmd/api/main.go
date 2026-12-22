package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/mfalme0/stack-trace-backend/internal/auth"
	"github.com/mfalme0/stack-trace-backend/internal/accounts"
	"github.com/mfalme0/stack-trace-backend/internal/discovery"
	"github.com/mfalme0/stack-trace-backend/internal/likes"
	"github.com/mfalme0/stack-trace-backend/internal/matches"
	"github.com/mfalme0/stack-trace-backend/internal/messaging"
	"github.com/mfalme0/stack-trace-backend/internal/outbox"
	"github.com/mfalme0/stack-trace-backend/internal/payments"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
	"github.com/mfalme0/stack-trace-backend/internal/verification"
	"github.com/mfalme0/stack-trace-backend/internal/wallet"
	"github.com/rs/zerolog"
)

func main() {
	ctx := context.Background()

	// Load configuration
	cfg := platform.Load()

	// Setup structured logging
	logger := platform.NewLogger(cfg.App.LogLevel)

	logger.Info().Str("environment", cfg.App.Environment).Str("version", "0.1.0").Msg("Starting Stack Trace API")

	// Initialize database
	db, err := platform.NewDB(ctx, cfg.Database)
	if err != nil {
		logger.Fatal().Err(err).Msg("Failed to connect to database")
	}
	defer db.Close()

	logger.Info().Msg("Database connected")

	// Initialize Redis
	redisClient := platform.NewRedis(cfg.Redis)
	defer redisClient.Close()

	logger.Info().Msg("Redis connected")

	// Initialize services
	outboxService := outbox.NewOutbox(db.Pool)
	authService := auth.NewService(db, redisClient, cfg.Auth)
	accountsService := accounts.NewService(db.Pool, outboxService)
	// Initialize verification provider
	var verificationProvider verification.Provider
	if cfg.Verification.Provider == "smileid" {
		verificationProvider, _ = verification.NewProvider(verification.ProviderConfig{
			Provider:      "smileid",
			APIKey:        cfg.Verification.SmileIDAPIKey,
			APISecret:     cfg.Verification.SmileIDAPISecret,
			WebhookSecret: cfg.Verification.SmileIDWebhookSecret,
			BaseURL:       cfg.Verification.SmileIDBaseURL,
		}, http.DefaultClient)
	} else {
		verificationProvider, _ = verification.NewProvider(verification.ProviderConfig{
			Provider:  "mock",
			BaseURL:   cfg.Verification.WebhookBaseURL,
		}, http.DefaultClient)
	}
	verificationRegistry := verification.NewProviderRegistry()
	verificationRegistry.Register(verificationProvider.Name(), verificationProvider)
	
	verificationService := verification.NewVerificationService(db, redisClient, verificationProvider, verificationRegistry, *cfg)
	walletService := wallet.NewService(db, redisClient, outboxService)
	paymentsService := payments.NewService(db, redisClient, walletService, outboxService, &cfg.Payment)
	likesService := likes.NewService(db, redisClient, walletService)
	discoveryService := discovery.NewService(db, redisClient)
	messagingService := messaging.NewService(db, redisClient, outboxService)
	matchesService := matches.NewService(db, redisClient)

	// Initialize handlers
	authHandlers := auth.NewHandlers(authService)
	verificationHandlers := verification.NewHandlers(verificationService)
	paymentsHandlers := payments.NewHandlers(paymentsService)

	// Create HTTP router
	router := chi.NewRouter()

	// Middleware chain
	router.Use(middleware.RequestID)
	router.Use(platform.RequestIDMiddleware)
	router.Use(platform.LoggingMiddleware(logger))
	router.Use(middleware.RealIP)
	router.Use(middleware.Timeout(60 * time.Second))

	// Health check (no auth)
	router.Get("/healthz", healthHandler(logger, db, redisClient))
	router.Get("/readyz", readyHandler(logger, db, redisClient))

	// Auth routes
	router.Route("/v1/auth", func(r chi.Router) {
		r.Post("/register", authHandlers.RegisterHandler)
		r.Post("/login", authHandlers.LoginHandler)
		r.Post("/refresh", authHandlers.RefreshHandler)

		r.Group(func(r chi.Router) {
			r.Use(auth.AuthMiddleware(authService))
			r.Post("/logout", authHandlers.LogoutHandler)
			r.Post("/logout-all", authHandlers.LogoutAllHandler)
		})
	})

	// Protected routes (require authentication + verification)
	router.Group(func(r chi.Router) {
		r.Use(auth.AuthMiddleware(authService))
		r.Use(auth.VerifiedOnlyMiddleware(accountsService))

		r.Get("/me", func(w http.ResponseWriter, r *http.Request) {
			userID, _ := platform.GetUserID(r.Context())
			platform.WriteOK(w, r, map[string]string{"user_id": userID.String()})
		})

		// Register wallet routes
		wallet.RegisterRoutes(r, walletService, authService, accountsService)

		// Register payments routes
		payments.RegisterRoutes(r, paymentsService, authService, accountsService)

		// Register likes routes
		likes.RegisterRoutes(r, likesService, authService, accountsService)

		// Register discovery routes
		discovery.RegisterRoutes(r, discoveryService, authService, accountsService)

		// Register messaging routes
		messaging.RegisterRoutes(r, messagingService, authService, accountsService)

		// Register verification routes
		verification.RegisterRoutes(r, verificationService, authService, accountsService)

		// Register matches routes
		matches.RegisterRoutes(r, matchesService, authService, accountsService)
	})

	// Webhook routes (no auth, provider signature verification)
	router.Route("/v1/webhooks", func(r chi.Router) {
		r.Post("/payments/{provider}", paymentsHandlers.WebhookHandler)
		r.Post("/verification/{provider}", verificationHandlers.WebhookHandler)
	})

	// Create HTTP server
	server := &http.Server{
		Addr:         cfg.Server.Address,
		Handler:      router,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}

	// Start server in goroutine
	go func() {
		logger.Info().Str("address", cfg.Server.Address).Msg("Starting HTTP server")
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatal().Err(err).Msg("HTTP server error")
		}
	}()

	// Wait for shutdown signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info().Msg("Shutting down server...")

	// Graceful shutdown
	shutdownCtx, cancel := context.WithTimeout(ctx, cfg.Server.ShutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Fatal().Err(err).Msg("Server forced to shutdown")
	}

	logger.Info().Msg("Server exited")
}

func healthHandler(logger *zerolog.Logger, db *platform.DB, redis *platform.RedisClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		checks := map[string]string{
			"database": "ok",
			"redis":    "ok",
		}

		if err := db.Pool.Ping(ctx); err != nil {
			checks["database"] = "failed"
		}

		if err := redis.Ping(ctx); err != nil {
			checks["redis"] = "failed"
		}

		status := "healthy"
		for _, v := range checks {
			if v != "ok" {
				status = "unhealthy"
				break
			}
		}

		resp := platform.NewHealthResponse("0.1.0", checks)
		if status == "unhealthy" {
			platform.WriteJSON(w, http.StatusServiceUnavailable, resp)
		} else {
			platform.WriteOK(w, r, resp)
		}
	}
}

func readyHandler(logger *zerolog.Logger, db *platform.DB, redis *platform.RedisClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		if err := db.Pool.Ping(ctx); err != nil {
			platform.WriteError(w, r, platform.ErrInternal.WithDetail("reason", "database not ready"))
			return
		}

		if err := redis.Ping(ctx); err != nil {
			platform.WriteError(w, r, platform.ErrInternal.WithDetail("reason", "redis not ready"))
			return
		}

		platform.WriteOK(w, r, map[string]string{"status": "ready"})
	}
}