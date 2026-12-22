package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mfalme0/stack-trace-backend/internal/outbox"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
	"github.com/mfalme0/stack-trace-backend/internal/wallet"
	"github.com/rs/zerolog"
)

const version = "0.1.0"

func main() {
	cfg := platform.Load()

	logger := platform.NewLogger(cfg.App.LogLevel)
	logger.Info().Str("version", version).Str("env", cfg.App.Environment).Msg("Starting Stack Trace Worker")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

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
	walletService := wallet.NewService(db, redis, outbox)

	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				err := outbox.ProcessEvents(ctx, handleOutboxEvent, 100)
				if err != nil {
					logger.Error().Err(err).Msg("Failed to process outbox events")
				}
			}
		}
	}()

	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cleanupExpiredSessions(ctx, db, logger)
			}
		}
	}()

	go func() {
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				reconcileWallets(ctx, walletService, logger)
			}
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info().Msg("Shutting down worker...")
	cancel()

	time.Sleep(2 * time.Second)
	logger.Info().Msg("Worker exited")
}

func handleOutboxEvent(ctx context.Context, event outbox.Event) error {
	switch event.EventType {
	case platform.OutboxEventAccountCreated:
		return handleAccountCreated(ctx, event)
	case platform.OutboxEventVerificationPassed:
		return handleVerificationPassed(ctx, event)
	case platform.OutboxEventVerificationFailed:
		return handleVerificationFailed(ctx, event)
	default:
		return nil
	}
}

func handleAccountCreated(ctx context.Context, event outbox.Event) error {
	return nil
}

func handleVerificationPassed(ctx context.Context, event outbox.Event) error {
	return nil
}

func handleVerificationFailed(ctx context.Context, event outbox.Event) error {
	return nil
}

func cleanupExpiredSessions(ctx context.Context, db *platform.DB, logger *zerolog.Logger) {
	query := `DELETE FROM user_sessions WHERE expires_at < NOW() AND revoked_at IS NOT NULL`
	_, err := db.Pool.Exec(ctx, query)
	if err != nil {
		logger.Error().Err(err).Msg("Failed to cleanup expired sessions")
	}
}

func reconcileWallets(ctx context.Context, walletService *wallet.Service, logger *zerolog.Logger) {
	count, err := walletService.ReconcileAllWallets(ctx, 100)
	if err != nil {
		logger.Error().Err(err).Msg("Failed to reconcile wallets")
		return
	}
	logger.Info().Int("reconciled", count).Msg("Wallet reconciliation completed")
}