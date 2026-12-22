package wallet

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/mfalme0/stack-trace-backend/internal/outbox"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Service struct {
	db     *platform.DB
	redis  *platform.RedisClient
	outbox *outbox.Outbox
}

func NewService(db *platform.DB, redis *platform.RedisClient, outbox *outbox.Outbox) *Service {
	return &Service{
		db:     db,
		redis:  redis,
		outbox: outbox,
	}
}

type Wallet struct {
	UserID        uuid.UUID `json:"user_id"`
	CachedBalance int       `json:"cached_balance"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type Transaction struct {
	ID              uuid.UUID  `json:"id"`
	UserID          uuid.UUID  `json:"user_id"`
	TransactionType string     `json:"transaction_type"`
	Amount          int        `json:"amount"`
	ReferenceType   *string    `json:"reference_type,omitempty"`
	ReferenceID     *uuid.UUID `json:"reference_id,omitempty"`
	IdempotencyKey  string     `json:"idempotency_key"`
	CreatedAt       time.Time  `json:"created_at"`
}

type Cursor struct {
	LastSeenAt time.Time
	LastTxID   uuid.UUID
}

// GetWallet returns the user's wallet with cached balance
func (s *Service) GetWallet(ctx context.Context, userID uuid.UUID) (*Wallet, error) {
	// Try cache first
	cacheKey := fmt.Sprintf("wallet:balance:%s", userID)
	cached, err := s.redis.Client.Get(ctx, cacheKey).Int()
	if err == nil {
		// Get updated_at from DB for freshness
		query := `SELECT updated_at FROM superlike_wallets WHERE user_id = $1`
		var updatedAt time.Time
		err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&updatedAt)
		if err == nil {
			return &Wallet{
				UserID:        userID,
				CachedBalance: cached,
				UpdatedAt:     updatedAt,
			}, nil
		}
	}

	// Fallback to database
	query := `SELECT user_id, cached_balance, updated_at FROM superlike_wallets WHERE user_id = $1`
	var wallet Wallet
	err = s.db.Pool.QueryRow(ctx, query, userID).Scan(&wallet.UserID, &wallet.CachedBalance, &wallet.UpdatedAt)
	if err != nil {
		// Create wallet if doesn't exist
		return s.createWallet(ctx, userID)
	}

	// Update cache
	s.redis.Client.Set(ctx, cacheKey, wallet.CachedBalance, 5*time.Minute)

	return &wallet, nil
}

// GetTransactions returns paginated wallet transactions
func (s *Service) GetTransactions(ctx context.Context, userID uuid.UUID, cursor *Cursor, limit int) ([]Transaction, *Cursor, bool, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}

	var query string
	var args []interface{}

	if cursor != nil {
		query = `
			SELECT id, user_id, transaction_type, amount, reference_type, reference_id, idempotency_key, created_at
			FROM wallet_transactions
			WHERE user_id = $1 AND (created_at < $2 OR (created_at = $2 AND id < $3))
			ORDER BY created_at DESC, id DESC
			LIMIT $4
		`
		args = []interface{}{userID, cursor.LastSeenAt, cursor.LastTxID, limit + 1}
	} else {
		query = `
			SELECT id, user_id, transaction_type, amount, reference_type, reference_id, idempotency_key, created_at
			FROM wallet_transactions
			WHERE user_id = $1
			ORDER BY created_at DESC, id DESC
			LIMIT $2
		`
		args = []interface{}{userID, limit + 1}
	}

	rows, err := s.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()

	var transactions []Transaction
	var lastCursor *Cursor

	for rows.Next() {
		var tx Transaction
		var refType *string
		var refID *uuid.UUID

		err := rows.Scan(
			&tx.ID, &tx.UserID, &tx.TransactionType, &tx.Amount, &refType, &refID, &tx.IdempotencyKey, &tx.CreatedAt,
		)
		if err != nil {
			return nil, nil, false, err
		}

		tx.ReferenceType = refType
		tx.ReferenceID = refID

		transactions = append(transactions, tx)
	}

	hasMore := len(transactions) > limit
	if hasMore {
		transactions = transactions[:limit]
		last := transactions[len(transactions)-1]
		lastCursor = &Cursor{
			LastSeenAt: last.CreatedAt,
			LastTxID:   last.ID,
		}
	}

	return transactions, lastCursor, hasMore, nil
}

// CreditWallet adds credits to wallet (for purchases) - immutable ledger entry + balance update
func (s *Service) CreditWallet(ctx context.Context, userID uuid.UUID, amount int, referenceType string, referenceID uuid.UUID, idempotencyKey string) error {
	if amount <= 0 {
		return platform.ErrInvalidInput
	}

	err := s.db.RunInTx(ctx, func(tx pgx.Tx) error {
		// Insert immutable transaction record
		query := `
			INSERT INTO wallet_transactions (user_id, transaction_type, amount, reference_type, reference_id, idempotency_key)
			VALUES ($1, 'purchase_credit', $2, $3, $4, $5)
			ON CONFLICT (idempotency_key) DO NOTHING
		`
		result, err := tx.Exec(ctx, query, userID, amount, referenceType, referenceID, idempotencyKey)
		if err != nil {
			return err
		}

		// If no row inserted, idempotency key already exists
		if result.RowsAffected() == 0 {
			return platform.ErrIdempotencyConflict
		}

		// Update cached balance
		query = `
			INSERT INTO superlike_wallets (user_id, cached_balance, updated_at)
			VALUES ($1, $2, NOW())
			ON CONFLICT (user_id) DO UPDATE SET cached_balance = superlike_wallets.cached_balance + $2, updated_at = NOW()
		`
		_, err = tx.Exec(ctx, query, userID, amount)
		if err != nil {
			return err
		}

		// Invalidate cache
		cacheKey := fmt.Sprintf("wallet:balance:%s", userID)
		s.redis.Client.Del(ctx, cacheKey)

		return nil
	})

	return err
}

// DebitWallet removes credits from wallet (for Super Likes) - atomic with like creation
// This should be called within the same transaction as like creation
func (s *Service) DebitWallet(ctx context.Context, userID uuid.UUID, amount int, referenceType string, referenceID uuid.UUID, idempotencyKey string) error {
	if amount <= 0 {
		return platform.ErrInvalidInput
	}

	err := s.db.RunInTx(ctx, func(tx pgx.Tx) error {
		// Check balance with row lock
		query := `SELECT cached_balance FROM superlike_wallets WHERE user_id = $1 FOR UPDATE`
		var balance int
		err := tx.QueryRow(ctx, query, userID).Scan(&balance)
		if err != nil {
			return platform.ErrInsufficientCredits
		}

		if balance < amount {
			return platform.ErrInsufficientCredits
		}

		// Insert immutable transaction record
		query = `
			INSERT INTO wallet_transactions (user_id, transaction_type, amount, reference_type, reference_id, idempotency_key)
			VALUES ($1, 'superlike_debit', -$2, $3, $4, $5)
			ON CONFLICT (idempotency_key) DO NOTHING
		`
		result, err := tx.Exec(ctx, query, userID, amount, referenceType, referenceID, idempotencyKey)
		if err != nil {
			return err
		}

		// If no row inserted, idempotency key already exists (should not happen in normal flow)
		if result.RowsAffected() == 0 {
			return platform.ErrIdempotencyConflict
		}

		// Update cached balance
		query = `
			UPDATE superlike_wallets SET cached_balance = cached_balance - $1, updated_at = NOW() WHERE user_id = $2
		`
		_, err = tx.Exec(ctx, query, amount, userID)
		if err != nil {
			return err
		}

		// Invalidate cache
		cacheKey := fmt.Sprintf("wallet:balance:%s", userID)
		s.redis.Client.Del(ctx, cacheKey)

		return nil
	})

	return err
}

// DebitWalletTx debits wallet within an existing transaction (for atomic like + debit)
func (s *Service) DebitWalletTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID, amount int, referenceType string, referenceID uuid.UUID, idempotencyKey string) error {
	if amount <= 0 {
		return platform.ErrInvalidInput
	}

	// Check balance with row lock
	query := `SELECT cached_balance FROM superlike_wallets WHERE user_id = $1 FOR UPDATE`
	var balance int
	err := tx.QueryRow(ctx, query, userID).Scan(&balance)
	if err != nil {
		return platform.ErrInsufficientCredits
	}

	if balance < amount {
		return platform.ErrInsufficientCredits
	}

	// Insert immutable transaction record
	query = `
		INSERT INTO wallet_transactions (user_id, transaction_type, amount, reference_type, reference_id, idempotency_key)
		VALUES ($1, 'superlike_debit', -$2, $3, $4, $5)
		ON CONFLICT (idempotency_key) DO NOTHING
	`
	result, err := tx.Exec(ctx, query, userID, amount, referenceType, referenceID, idempotencyKey)
	if err != nil {
		return err
	}

	if result.RowsAffected() == 0 {
		return platform.ErrIdempotencyConflict
	}

	// Update cached balance
	query = `
		UPDATE superlike_wallets SET cached_balance = cached_balance - $1, updated_at = NOW() WHERE user_id = $2
	`
	_, err = tx.Exec(ctx, query, amount, userID)
	if err != nil {
		return err
	}

	// Invalidate cache
	cacheKey := fmt.Sprintf("wallet:balance:%s", userID)
	s.redis.Client.Del(ctx, cacheKey)

	return nil
}

// ReconcileWallet reconciles wallet balance from transaction log (periodic job)
func (s *Service) ReconcileWallet(ctx context.Context, userID uuid.UUID) (int, error) {
	query := `
		SELECT COALESCE(SUM(amount), 0) FROM wallet_transactions WHERE user_id = $1
	`
	var calculatedBalance int
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&calculatedBalance)
	if err != nil {
		return 0, err
	}

	// Update cached balance
	query = `
		INSERT INTO superlike_wallets (user_id, cached_balance, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (user_id) DO UPDATE SET cached_balance = $2, updated_at = NOW()
	`
	_, err = s.db.Pool.Exec(ctx, query, userID, calculatedBalance)

	// Invalidate cache
	cacheKey := fmt.Sprintf("wallet:balance:%s", userID)
	s.redis.Client.Del(ctx, cacheKey)

	return calculatedBalance, err
}

// ReconcileAllWallets reconciles all wallets (for admin/cron job)
func (s *Service) ReconcileAllWallets(ctx context.Context, batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = 100
	}

	query := `
		SELECT user_id FROM superlike_wallets
		ORDER BY updated_at ASC
		LIMIT $1
	`
	rows, err := s.db.Pool.Query(ctx, query, batchSize)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var userIDs []uuid.UUID
	for rows.Next() {
		var userID uuid.UUID
		if err := rows.Scan(&userID); err != nil {
			return 0, err
		}
		userIDs = append(userIDs, userID)
	}

	reconciled := 0
	for _, userID := range userIDs {
		_, err := s.ReconcileWallet(ctx, userID)
		if err != nil {
			// Log error but continue
			continue
		}
		reconciled++
	}

	return reconciled, nil
}

func (s *Service) createWallet(ctx context.Context, userID uuid.UUID) (*Wallet, error) {
	query := `
		INSERT INTO superlike_wallets (user_id, cached_balance, updated_at)
		VALUES ($1, 0, NOW())
		RETURNING user_id, cached_balance, updated_at
	`
	var wallet Wallet
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&wallet.UserID, &wallet.CachedBalance, &wallet.UpdatedAt)

	// Initialize cache
	cacheKey := fmt.Sprintf("wallet:balance:%s", userID)
	s.redis.Client.Set(ctx, cacheKey, 0, 5*time.Minute)

	return &wallet, err
}

// RefundWallet credits wallet for refunds (e.g., purchase refund)
func (s *Service) RefundWallet(ctx context.Context, userID uuid.UUID, amount int, referenceType string, referenceID uuid.UUID, idempotencyKey string) error {
	if amount <= 0 {
		return platform.ErrInvalidInput
	}

	err := s.db.RunInTx(ctx, func(tx pgx.Tx) error {
		// Insert immutable transaction record
		query := `
			INSERT INTO wallet_transactions (user_id, transaction_type, amount, reference_type, reference_id, idempotency_key)
			VALUES ($1, 'refund', $2, $3, $4, $5)
			ON CONFLICT (idempotency_key) DO NOTHING
		`
		result, err := tx.Exec(ctx, query, userID, amount, referenceType, referenceID, idempotencyKey)
		if err != nil {
			return err
		}

		if result.RowsAffected() == 0 {
			return platform.ErrIdempotencyConflict
		}

		// Update cached balance
		query = `
			INSERT INTO superlike_wallets (user_id, cached_balance, updated_at)
			VALUES ($1, $2, NOW())
			ON CONFLICT (user_id) DO UPDATE SET cached_balance = superlike_wallets.cached_balance + $2, updated_at = NOW()
		`
		_, err = tx.Exec(ctx, query, userID, amount)
		if err != nil {
			return err
		}

		// Publish outbox event for refund
		payload := map[string]interface{}{
			"user_id":        userID,
			"amount":         amount,
			"reference_type": referenceType,
			"reference_id":   referenceID,
		}
		payloadBytes, _ := json.Marshal(payload)
		query = `
			INSERT INTO outbox_events (aggregate_type, aggregate_id, event_type, payload, next_attempt_at)
			VALUES ('wallet', $1, 'wallet.refunded', $2, NOW())
		`
		_, err = tx.Exec(ctx, query, referenceID, payloadBytes)

		// Invalidate cache
		cacheKey := fmt.Sprintf("wallet:balance:%s", userID)
		s.redis.Client.Del(ctx, cacheKey)

		return err
	})

	return err
}