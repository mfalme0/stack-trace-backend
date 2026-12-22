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
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mfalme0/stack-trace-backend/internal/auth"
	"github.com/mfalme0/stack-trace-backend/internal/accounts"
	"github.com/mfalme0/stack-trace-backend/internal/outbox"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

const version = "0.1.0"

func main() {
	cfg := platform.Load()

	logger := platform.NewLogger(cfg.App.LogLevel)
	logger.Info().Str("version", version).Str("env", cfg.App.Environment).Msg("Starting Stack Trace API")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	telemetry, err := platform.NewTelemetry(ctx, cfg.Telemetry)
	if err != nil {
		logger.Warn().Err(err).Msg("Failed to initialize telemetry, continuing without")
	} else {
		defer telemetry.Shutdown(ctx)
	}

	db, err := platform.NewDB(ctx, cfg.Database)
	if err != nil {
		logger.Fatal().Err(err).Msg("Failed to connect to database")
	}
	defer db.Close()
	logger.Info().Msg("Database connected")

	redis := platform.NewRedis(cfg.Redis)
	if err := redis.Ping(ctx); err != nil {
		logger.Fatal().Err(err).Msg("Failed to connect to Redis")
	}
	defer redis.Close()
	logger.Info().Msg("Redis connected")

	outbox := outbox.NewOutbox(db.Pool)
	authService := auth.NewService(db.Pool, redis, outbox, cfg)
	accountsService := accounts.NewService(db.Pool, outbox)

	authHandler := auth.NewHandler(authService, logger)
	authMiddleware := auth.AuthMiddleware(authService)
	verifiedOnlyMiddleware := auth.VerifiedOnlyMiddleware(accountsService)

	router := chi.NewRouter()

	router.Use(middleware.RequestID)
	router.Use(platform.RequestIDMiddleware(logger))
	router.Use(platform.LoggingMiddleware(logger))
	router.Use(platform.RecoveryMiddleware(logger))
	router.Use(platform.CORSMiddleware([]string{"*"}))
	router.Use(middleware.RealIP)
	router.Use(middleware.Timeout(60 * time.Second))

	router.Get("/healthz", healthHandler(logger, db, redis))
	router.Get("/readyz", readyHandler(logger, db, redis))

	router.Route("/v1", func(r chi.Router) {
		r.Route("/auth", func(r chi.Router) {
			r.Post("/register", authHandler.Register)
			r.Post("/login", authHandler.Login)
			r.Post("/refresh", authHandler.Refresh)

			r.Group(func(r chi.Router) {
				r.Use(authMiddleware)
				r.Post("/logout", authHandler.Logout)
				r.Post("/logout-all", authHandler.LogoutAll)
			})
		})

		r.Group(func(r chi.Router) {
			r.Use(authMiddleware)
			r.Use(verifiedOnlyMiddleware)

			r.Get("/me", func(w http.ResponseWriter, r *http.Request) {
				userID, _ := platform.GetUserID(r.Context())
				platform.WriteOK(w, r, map[string]string{"user_id": userID.String()})
			})
		})
	})

	server := &http.Server{
		Addr:         cfg.Server.Address,
		Handler:      router,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}

	go func() {
		logger.Info().Str("address", cfg.Server.Address).Msg("Starting HTTP server")
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatal().Err(err).Msg("HTTP server failed")
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info().Msg("Shutting down server...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer shutdownCancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Fatal().Err(err).Msg("Server forced to shutdown")
	}

	logger.Info().Msg("Server exited")
}

func healthHandler(logger *platform.Logger, db *platform.DB, redis *platform.Redis) http.HandlerFunc {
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

		resp := platform.NewHealthResponse(version, checks)
		if status == "unhealthy" {
			platform.WriteJSON(w, http.StatusServiceUnavailable, resp)
		} else {
			platform.WriteOK(w, r, resp)
		}
	}
}

func readyHandler(logger *platform.Logger, db *platform.DB, redis *platform.Redis) http.HandlerFunc {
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