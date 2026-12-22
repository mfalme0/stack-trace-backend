package wallet

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Service struct {
	db    *platform.DB
	redis *platform.RedisClient
}

func NewService(db *platform.DB, redis *platform.RedisClient) *Service {
	return &Service{
		db:    db,
		redis: redis,
	}
}

type Wallet struct {
	UserID        uuid.UUID
	CachedBalance int
	UpdatedAt     time.Time
}

type Transaction struct {
	ID              uuid.UUID
	UserID          uuid.UUID
	TransactionType string
	Amount          int
	ReferenceType   *string
	ReferenceID     *uuid.UUID
	IdempotencyKey  string
	CreatedAt       time.Time
}

type Cursor struct {
	LastSeenAt time.Time
	LastTxID   uuid.UUID
}

// GetWallet returns the user's wallet
func (s *Service) GetWallet(ctx context.Context, userID uuid.UUID) (*Wallet, error) {
	query := `SELECT user_id, cached_balance, updated_at FROM superlike_wallets WHERE user_id = $1`
	var wallet Wallet
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&wallet.UserID, &wallet.CachedBalance, &wallet.UpdatedAt)
	if err != nil {
		// Create wallet if doesn't exist
		return s.createWallet(ctx, userID)
	}
	return &wallet, nil
}

// GetTransactions returns wallet transactions
func (s *Service) GetTransactions(ctx context.Context, userID uuid.UUID, cursor *Cursor, limit int) ([]Transaction, *Cursor, bool, error) {
	query := `
		SELECT id, user_id, transaction_type, amount, reference_type, reference_id, idempotency_key, created_at
		FROM wallet_transactions
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`

	rows, err := s.db.Pool.Query(ctx, query, userID, limit+1)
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
			LastTxID: last.ID,
		}
	}

	return transactions, lastCursor, hasMore, nil
}

// CreditWallet adds credits to wallet (for purchases)
func (s *Service) CreditWallet(ctx context.Context, userID uuid.UUID, amount int, referenceType string, referenceID uuid.UUID, idempotencyKey string) error {
	if amount <= 0 {
		return platform.ErrInvalidInput
	}

	err := s.db.RunInTx(ctx, func(tx pgx.Tx) error {
		// Insert transaction
		query := `
			INSERT INTO wallet_transactions (user_id, transaction_type, amount, reference_type, reference_id, idempotency_key)
			VALUES ($1, 'purchase_credit', $2, $3, $4, $5)
		`
		_, err := tx.Exec(ctx, query, userID, amount, referenceType, referenceID, idempotencyKey)
		if err != nil {
			return err
		}

		// Update cached balance
		query = `
			INSERT INTO superlike_wallets (user_id, cached_balance, updated_at)
			VALUES ($1, $2, NOW())
			ON CONFLICT (user_id) DO UPDATE SET cached_balance = superlike_wallets.cached_balance + $2, updated_at = NOW()
		`
		_, err = tx.Exec(ctx, query, userID, amount)
		return err
	})

	return err
}

// DebitWallet removes credits from wallet (for Super Likes)
func (s *Service) DebitWallet(ctx context.Context, userID uuid.UUID, amount int, referenceType string, referenceID uuid.UUID, idempotencyKey string) error {
	if amount <= 0 {
		return platform.ErrInvalidInput
	}

	err := s.db.RunInTx(ctx, func(tx pgx.Tx) error {
		// Check balance first
		query := `SELECT cached_balance FROM superlike_wallets WHERE user_id = $1 FOR UPDATE`
		var balance int
		err := tx.QueryRow(ctx, query, userID).Scan(&balance)
		if err != nil {
			return platform.ErrInsufficientCredits
		}

		if balance < amount {
			return platform.ErrInsufficientCredits
		}

		// Insert transaction
		query = `
			INSERT INTO wallet_transactions (user_id, transaction_type, amount, reference_type, reference_id, idempotency_key)
			VALUES ($1, 'superlike_debit', -$2, $3, $4, $5)
		`
		_, err = tx.Exec(ctx, query, userID, amount, referenceType, referenceID, idempotencyKey)
		if err != nil {
			return err
		}

		// Update cached balance
		query = `
			UPDATE superlike_wallets SET cached_balance = cached_balance - $1, updated_at = NOW() WHERE user_id = $2
		`
		_, err = tx.Exec(ctx, query, amount, userID)
		return err
	})

	return err
}

// ReconcileWallet reconciles wallet balance from transaction log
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

	return calculatedBalance, err
}

func (s *Service) createWallet(ctx context.Context, userID uuid.UUID) (*Wallet, error) {
	query := `
		INSERT INTO superlike_wallets (user_id, cached_balance, updated_at)
		VALUES ($1, 0, NOW())
		RETURNING user_id, cached_balance, updated_at
	`
	var wallet Wallet
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&wallet.UserID, &wallet.CachedBalance, &wallet.UpdatedAt)
	return &wallet, err
}