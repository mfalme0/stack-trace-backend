package accounts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mfalme0/stack-trace-backend/internal/outbox"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Service struct {
	pool   *pgxpool.Pool
	outbox *outbox.Outbox
}

func NewService(pool *pgxpool.Pool, outbox *outbox.Outbox) *Service {
	return &Service{pool: pool, outbox: outbox}
}

type User struct {
	ID                 platform.UUID
	EmailNormalized    string
	PhoneE164          string
	PasswordHash       string
	AccountStatus      platform.AccountStatus
	VerificationStatus platform.VerificationStatus
	CreatedAt          time.Time
	UpdatedAt          time.Time
	LastLoginAt        *time.Time
}

func (s *Service) GetUser(ctx context.Context, userID platform.UUID) (*User, error) {
	query := `
		SELECT id, email_normalized, phone_e164, password_hash, account_status, verification_status, created_at, updated_at, last_login_at
		FROM users
		WHERE id = $1
	`
	var user User
	err := s.pool.QueryRow(ctx, query, userID).Scan(
		&user.ID, &user.EmailNormalized, &user.PhoneE164, &user.PasswordHash,
		&user.AccountStatus, &user.VerificationStatus, &user.CreatedAt, &user.UpdatedAt, &user.LastLoginAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, platform.ErrNotFound
		}
		return nil, fmt.Errorf("get user: %w", err)
	}
	return &user, nil
}

func (s *Service) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	query := `
		SELECT id, email_normalized, phone_e164, password_hash, account_status, verification_status, created_at, updated_at, last_login_at
		FROM users
		WHERE email_normalized = $1
	`
	var user User
	err := s.pool.QueryRow(ctx, query, email).Scan(
		&user.ID, &user.EmailNormalized, &user.PhoneE164, &user.PasswordHash,
		&user.AccountStatus, &user.VerificationStatus, &user.CreatedAt, &user.UpdatedAt, &user.LastLoginAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, platform.ErrNotFound
		}
		return nil, fmt.Errorf("get user by email: %w", err)
	}
	return &user, nil
}

func (s *Service) GetUserByPhone(ctx context.Context, phone string) (*User, error) {
	query := `
		SELECT id, email_normalized, phone_e164, password_hash, account_status, verification_status, created_at, updated_at, last_login_at
		FROM users
		WHERE phone_e164 = $1
	`
	var user User
	err := s.pool.QueryRow(ctx, query, phone).Scan(
		&user.ID, &user.EmailNormalized, &user.PhoneE164, &user.PasswordHash,
		&user.AccountStatus, &user.VerificationStatus, &user.CreatedAt, &user.UpdatedAt, &user.LastLoginAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, platform.ErrNotFound
		}
		return nil, fmt.Errorf("get user by phone: %w", err)
	}
	return &user, nil
}

func (s *Service) UpdateAccountStatus(ctx context.Context, userID platform.UUID, status platform.AccountStatus, actorType string, actorID *platform.UUID, reason string) error {
	return platform.WithTransaction(ctx, s.pool, func(ctx context.Context, tx pgx.Tx) error {
		query := `
			UPDATE users
			SET account_status = $1, updated_at = NOW()
			WHERE id = $2
		`
		_, err := tx.Exec(ctx, query, status, userID)
		if err != nil {
			return fmt.Errorf("update account status: %w", err)
		}

		return s.addAuditLog(ctx, tx, platform.AuditActionUserUpdated, userID, "account_status_changed", reason, actorType, actorID)
	})
}

func (s *Service) UpdateVerificationStatus(ctx context.Context, userID platform.UUID, status platform.VerificationStatus, actorType string, actorID *platform.UUID, reason string) error {
	return platform.WithTransaction(ctx, s.pool, func(ctx context.Context, tx pgx.Tx) error {
		query := `
			UPDATE users
			SET verification_status = $1, updated_at = NOW()
			WHERE id = $2
		`
		_, err := tx.Exec(ctx, query, status, userID)
		if err != nil {
			return fmt.Errorf("update verification status: %w", err)
		}

		historyQuery := `
			INSERT INTO verification_status_history (id, user_id, previous_status, new_status, reason_code, actor_type, actor_id, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		`
		var prevStatus platform.VerificationStatus
		err = tx.QueryRow(ctx, `SELECT verification_status FROM users WHERE id = $1`, userID).Scan(&prevStatus)
		if err != nil {
			return fmt.Errorf("get previous verification status: %w", err)
		}

		_, err = tx.Exec(ctx, historyQuery, platform.NewUUID(), userID, prevStatus, status, reason, actorType, actorID)
		if err != nil {
			return fmt.Errorf("insert verification status history: %w", err)
		}

		return s.addAuditLog(ctx, tx, platform.AuditActionUserUpdated, userID, "verification_status_changed", reason, actorType, actorID)
	})
}

func (s *Service) CanAccessDatingFeatures(user *User) bool {
	return user.AccountStatus.CanAccessDating() && user.VerificationStatus.CanAccessDating()
}

func (s *Service) RequireVerifiedUser(ctx context.Context, userID platform.UUID) (*User, error) {
	user, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	if !s.CanAccessDatingFeatures(user) {
		if !user.AccountStatus.CanAccessDating() {
			switch user.AccountStatus {
			case platform.AccountStatusSuspended:
				return nil, platform.ErrAccountSuspended
			case platform.AccountStatusDeleted, platform.AccountStatusDeletionPending:
				return nil, platform.ErrAccountDeleted
			case platform.AccountStatusPaused:
				return nil, platform.ErrAccountPaused
			default:
				return nil, platform.ErrForbidden.WithDetail("reason", "account not active")
			}
		}
		if !user.VerificationStatus.CanAccessDating() {
			return nil, platform.ErrVerificationRequired
		}
		return nil, platform.ErrForbidden
	}

	return user, nil
}

func (s *Service) AddConsentRecord(ctx context.Context, userID platform.UUID, purpose, noticeVersion, choice, lawfulBasis string) error {
	query := `
		INSERT INTO consent_records (id, user_id, purpose, notice_version, choice, recorded_at, lawful_basis_reference)
		VALUES ($1, $2, $3, $4, $5, NOW(), $6)
		ON CONFLICT (user_id, purpose, notice_version) DO UPDATE SET
			choice = EXCLUDED.choice,
			recorded_at = NOW(),
			withdrawn_at = CASE WHEN EXCLUDED.choice = 'granted' THEN NULL ELSE NOW() END,
			lawful_basis_reference = EXCLUDED.lawful_basis_reference
	`
	_, err := s.pool.Exec(ctx, query, platform.NewUUID(), userID, purpose, noticeVersion, choice, lawfulBasis)
	return err
}

func (s *Service) GetConsentRecords(ctx context.Context, userID platform.UUID) ([]ConsentRecord, error) {
	query := `
		SELECT id, user_id, purpose, notice_version, choice, recorded_at, withdrawn_at, lawful_basis_reference
		FROM consent_records
		WHERE user_id = $1
		ORDER BY recorded_at DESC
	`
	rows, err := s.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []ConsentRecord
	for rows.Next() {
		var r ConsentRecord
		if err := rows.Scan(&r.ID, &r.UserID, &r.Purpose, &r.NoticeVersion, &r.Choice, &r.RecordedAt, &r.WithdrawnAt, &r.LawfulBasisReference); err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, rows.Err()
}

func (s *Service) WithdrawConsent(ctx context.Context, userID platform.UUID, purpose, noticeVersion string) error {
	query := `
		UPDATE consent_records
		SET withdrawn_at = NOW(), choice = 'withdrawn'
		WHERE user_id = $1 AND purpose = $2 AND notice_version = $3
	`
	_, err := s.pool.Exec(ctx, query, userID, purpose, noticeVersion)
	return err
}

func (s *Service) addAuditLog(ctx context.Context, tx pgx.Tx, action platform.AuditAction, targetID platform.UUID, targetType, reason, actorType string, actorID *platform.UUID) error {
	query := `
		INSERT INTO audit_logs (id, actor_type, actor_id, action, target_type, target_id, reason_code, request_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
	`
	requestID := platform.GetRequestID(ctx)
	_, err := tx.Exec(ctx, query, platform.NewUUID(), actorType, actorID, action, targetType, targetID, reason, requestID)
	return err
}

type ConsentRecord struct {
	ID                   platform.UUID
	UserID               platform.UUID
	Purpose              string
	NoticeVersion        string
	Choice               string
	RecordedAt           time.Time
	WithdrawnAt          *time.Time
	LawfulBasisReference string
}

func (s *Service) GetLegalAcceptances(ctx context.Context, userID platform.UUID) ([]LegalAcceptance, error) {
	query := `
		SELECT ula.id, ula.user_id, ula.document_version_id, ula.accepted_at, ula.capture_context,
		       ldv.document_type, ldv.version, ldv.locale, ldv.content_hash, ldv.published_at
		FROM user_legal_acceptances ula
		JOIN legal_document_versions ldv ON ula.document_version_id = ldv.id
		WHERE ula.user_id = $1
		ORDER BY ula.accepted_at DESC
	`
	rows, err := s.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var acceptances []LegalAcceptance
	for rows.Next() {
		var a LegalAcceptance
		if err := rows.Scan(&a.ID, &a.UserID, &a.DocumentVersionID, &a.AcceptedAt, &a.CaptureContext,
			&a.DocumentType, &a.Version, &a.Locale, &a.ContentHash, &a.PublishedAt); err != nil {
			return nil, err
		}
		acceptances = append(acceptances, a)
	}
	return acceptances, rows.Err()
}

type LegalAcceptance struct {
	ID                  platform.UUID
	UserID              platform.UUID
	DocumentVersionID   platform.UUID
	AcceptedAt          time.Time
	CaptureContext      string
	DocumentType        string
	Version             string
	Locale              string
	ContentHash         string
	PublishedAt         time.Time
}