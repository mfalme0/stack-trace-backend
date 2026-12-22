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

	"github.com/mfalme0/stack-trace-backend/internal/auth"
	"github.com/mfalme0/stack-trace-backend/internal/discovery"
	"github.com/mfalme0/stack-trace-backend/internal/likes"
	"github.com/mfalme0/stack-trace-backend/internal/matches"
	"github.com/mfalme0/stack-trace-backend/internal/messaging"
	"github.com/mfalme0/stack-trace-backend/internal/payments"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
	"github.com/mfalme0/stack-trace-backend/internal/verification"
	"github.com/mfalme0/stack-trace-backend/internal/wallet"
)

func main() {
	ctx := context.Background()

	// Load configuration
	cfg := platform.Load()

	// Setup structured logging
	logger := platform.NewLogger(cfg.App.LogLevel)
	slog.SetDefault(logger)

	slog.Info("Starting Stack Trace API",
		"environment", cfg.App.Environment,
		"version", "0.1.0",
	)

	// Initialize database
	db, err := platform.NewDB(ctx, cfg.Database)
	if err != nil {
		slog.Error("Failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	slog.Info("Database connected")

	// Initialize Redis
	redisClient := platform.NewRedis(cfg.Redis)
	defer redisClient.Close()

	slog.Info("Redis connected")

	// Initialize verification provider
	var provider verification.Provider
	if cfg.App.Environment == "production" {
		provider, err = verification.NewProvider(verification.ProviderConfig{
			Provider:      "smileid",
			APIKey:        cfg.Verification.SmileIDAPIKey,
			APISecret:     cfg.Verification.SmileIDAPISecret,
			WebhookSecret: cfg.Verification.SmileIDWebhookSecret,
			BaseURL:       cfg.Verification.SmileIDBaseURL,
			Options: map[string]string{
				"webhook_base_url": cfg.Verification.WebhookBaseURL,
			},
		}, http.DefaultClient)
		if err != nil {
			slog.Error("Failed to create verification provider", "error", err)
			os.Exit(1)
		}
	} else {
		provider, err = verification.NewProvider(verification.ProviderConfig{
			Provider: "mock",
			BaseURL:  "http://localhost:8080",
		}, http.DefaultClient)
		if err != nil {
			slog.Error("Failed to create mock verification provider", "error", err)
			os.Exit(1)
		}
	}

	// Initialize services
	authService := auth.NewService(db, redisClient, cfg.Auth)
	verificationService := verification.NewVerificationService(db, redisClient, provider, nil, cfg)
	discoveryService := discovery.NewService(db, redisClient)
	likesService := likes.NewService(db, redisClient)
	matchesService := matches.NewService(db, redisClient)
	messagingService := messaging.NewService(db, redisClient)
	walletService := wallet.NewService(db, redisClient)
	paymentsService := payments.NewService(db, redisClient, walletService)

	// Initialize handlers
	authHandlers := auth.NewHandlers(authService)
	verificationHandlers := verification.NewHandlers(verificationService)
	discoveryHandlers := discovery.NewHandlers(discoveryService)
	likesHandlers := likes.NewHandlers(likesService)
	matchesHandlers := matches.NewHandlers(matchesService)
	messagingHandlers := messaging.NewHandlers(messagingService)
	walletHandlers := wallet.NewHandlers(walletService)
	paymentsHandlers := payments.NewHandlers(paymentsService)

	// Create HTTP router
	router := setupRouter(
		db, redisClient, cfg,
		authHandlers, verificationHandlers,
		discoveryHandlers, likesHandlers,
		matchesHandlers, messagingHandlers,
		walletHandlers, paymentsHandlers,
	)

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
		slog.Info("HTTP server starting", "address", cfg.Server.Address)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("HTTP server error", "error", err)
			os.Exit(1)
		}
	}()

	// Wait for shutdown signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	slog.Info("Shutting down server...")

	// Graceful shutdown
	shutdownCtx, cancel := context.WithTimeout(ctx, cfg.Server.ShutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Error("Server forced to shutdown", "error", err)
		os.Exit(1)
	}

	slog.Info("Server exited")
}

func setupRouter(
	db *platform.DB,
	redisClient *platform.RedisClient,
	cfg *platform.Config,
	authHandlers *auth.Handlers,
	verificationHandlers *verification.Handlers,
	discoveryHandlers *discovery.Handlers,
	likesHandlers *likes.Handlers,
	matchesHandlers *matches.Handlers,
	messagingHandlers *messaging.Handlers,
	walletHandlers *wallet.Handlers,
	paymentsHandlers *payments.Handlers,
) http.Handler {
	mux := http.NewServeMux()

	// Middleware chain
	chain := platform.NewMiddlewareChain(mux)
	chain.Use(platform.RequestIDMiddleware)
	chain.Use(platform.LoggingMiddleware(slog.Default()))
	chain.Use(platform.RateLimitMiddleware(redisClient, 100, time.Minute))

	// Health check (no auth)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Public auth routes
	mux.HandleFunc("POST /v1/auth/register", authHandlers.RegisterHandler)
	mux.HandleFunc("POST /v1/auth/login", authHandlers.LoginHandler)
	mux.HandleFunc("POST /v1/auth/refresh", authHandlers.RefreshHandler)
	mux.HandleFunc("POST /v1/auth/email/verify", authHandlers.EmailVerifyHandler)
	mux.HandleFunc("POST /v1/auth/phone/verify", authHandlers.PhoneVerifyHandler)
	mux.HandleFunc("POST /v1/auth/recovery", authHandlers.RecoveryHandler)

	// Protected routes (require authentication)
	authMiddleware := platform.AuthMiddleware(cfg.Auth)
	protected := http.NewServeMux()
	protected.HandleFunc("POST /v1/auth/logout", authHandlers.LogoutHandler)
	protected.HandleFunc("POST /v1/auth/logout-all", authHandlers.LogoutAllHandler)
	protected.HandleFunc("GET /v1/me", authHandlers.MeHandler)
	protected.HandleFunc("PATCH /v1/me", authHandlers.UpdateMeHandler)

	// Verification routes (require authentication)
	protected.HandleFunc("POST /v1/verification/sessions", verificationHandlers.CreateSessionHandler)
	protected.HandleFunc("GET /v1/verification/status", verificationHandlers.GetStatusHandler)
	protected.HandleFunc("POST /v1/verification/sessions/{id}/retry", verificationHandlers.RetryHandler)
	protected.HandleFunc("POST /v1/verification/appeals", verificationHandlers.AppealHandler)

	// Verified-only routes (require authentication + verification)
	verifiedMiddleware := platform.VerifiedMiddleware(db)

	// Register module routes
	discovery.RegisterRoutes(mux, discoveryService, authMiddleware, verifiedMiddleware)
	likes.RegisterRoutes(mux, likesService, authMiddleware, verifiedMiddleware)
	matches.RegisterRoutes(mux, matchesService, authMiddleware, verifiedMiddleware)
	messaging.RegisterRoutes(mux, messagingService, authMiddleware, verifiedMiddleware)
	wallet.RegisterRoutes(mux, walletService, authMiddleware, verifiedMiddleware)
	payments.RegisterRoutes(mux, paymentsService, authMiddleware, verifiedMiddleware)

	// Webhook routes (no auth, provider signature verification)
	mux.HandleFunc("POST /v1/webhooks/verification/{provider}", verificationHandlers.WebhookHandler)
	mux.HandleFunc("POST /v1/webhooks/payments/{provider}", paymentsHandlers.WebhookHandler)

	// Mount middleware chains
	mux.Handle("/v1/auth/", chain.Use(authMiddleware).Handler())
	mux.Handle("/v1/me", chain.Use(authMiddleware).Handler())
	mux.Handle("/v1/verification/", chain.Use(authMiddleware).Handler())
	mux.Handle("/v1/discovery/", chain.Use(authMiddleware).Use(verifiedMiddleware).Handler())
	mux.Handle("/v1/likes/", chain.Use(authMiddleware).Use(verifiedMiddleware).Handler())
	mux.Handle("/v1/matches/", chain.Use(authMiddleware).Use(verifiedMiddleware).Handler())
	mux.Handle("/v1/conversations/", chain.Use(authMiddleware).Use(verifiedMiddleware).Handler())
	mux.Handle("/v1/wallet/", chain.Use(authMiddleware).Use(verifiedMiddleware).Handler())
	mux.Handle("/v1/superlikes/", chain.Use(authMiddleware).Use(verifiedMiddleware).Handler())
	mux.Handle("/v1/purchases/", chain.Use(authMiddleware).Use(verifiedMiddleware).Handler())
	mux.Handle("/v1/users/", chain.Use(authMiddleware).Use(verifiedMiddleware).Handler())
	mux.Handle("/v1/reports", chain.Use(authMiddleware).Use(verifiedMiddleware).Handler())

	return chain.Handler()
}