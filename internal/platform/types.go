package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NullTime wraps time.Time for nullable database fields
type NullTime struct {
	Time  time.Time
	Valid bool
}

func (nt *NullTime) Scan(value interface{}) error {
	if value == nil {
		nt.Time, nt.Valid = time.Time{}, false
		return nil
	}
	switch v := value.(type) {
	case time.Time:
		nt.Time, nt.Valid = v, true
	case string:
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return err
		}
		nt.Time, nt.Valid = t, true
	default:
		return fmt.Errorf("cannot scan %T into NullTime", value)
	}
	return nil
}

func (nt NullTime) Value() (interface{}, error) {
	if !nt.Valid {
		return nil, nil
	}
	return nt.Time, nil
}

func (nt NullTime) MarshalJSON() ([]byte, error) {
	if !nt.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(nt.Time)
}

func (nt *NullTime) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		nt.Valid = false
		return nil
	}
	var t time.Time
	if err := json.Unmarshal(data, &t); err != nil {
		return err
	}
	nt.Time, nt.Valid = t, true
	return nil
}

// NullString wraps string for nullable database fields
type NullString struct {
	String string
	Valid  bool
}

func (ns *NullString) Scan(value interface{}) error {
	if value == nil {
		ns.String, ns.Valid = "", false
		return nil
	}
	switch v := value.(type) {
	case string:
		ns.String, ns.Valid = v, true
	case []byte:
		ns.String, ns.Valid = string(v), true
	default:
		return fmt.Errorf("cannot scan %T into NullString", value)
	}
	return nil
}

func (ns NullString) Value() (interface{}, error) {
	if !ns.Valid {
		return nil, nil
	}
	return ns.String, nil
}

func (ns NullString) MarshalJSON() ([]byte, error) {
	if !ns.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(ns.String)
}

func (ns *NullString) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		ns.Valid = false
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	ns.String, ns.Valid = s, true
	return nil
}

// NullUUID wraps uuid.UUID for nullable database fields
type NullUUID struct {
	UUID  uuid.UUID
	Valid bool
}

func (nu *NullUUID) Scan(value interface{}) error {
	if value == nil {
		nu.UUID, nu.Valid = uuid.Nil, false
		return nil
	}
	switch v := value.(type) {
	case uuid.UUID:
		nu.UUID, nu.Valid = v, true
	case string:
		id, err := uuid.Parse(v)
		if err != nil {
			return err
		}
		nu.UUID, nu.Valid = id, true
	case []byte:
		id, err := uuid.Parse(string(v))
		if err != nil {
			return err
		}
		nu.UUID, nu.Valid = id, true
	default:
		return fmt.Errorf("cannot scan %T into NullUUID", value)
	}
	return nil
}

func (nu NullUUID) Value() (interface{}, error) {
	if !nu.Valid {
		return nil, nil
	}
	return nu.UUID, nil
}

func (nu NullUUID) MarshalJSON() ([]byte, error) {
	if !nu.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(nu.UUID)
}

func (nu *NullUUID) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		nu.Valid = false
		return nil
	}
	var id uuid.UUID
	if err := json.Unmarshal(data, &id); err != nil {
		return err
	}
	nu.UUID, nu.Valid = id, true
	return nil
}

// JSONB is a helper type for JSONB columns
type JSONB map[string]interface{}

func (j JSONB) Scan(value interface{}) error {
	if value == nil {
		j = nil
		return nil
	}
	switch v := value.(type) {
	case []byte:
		return json.Unmarshal(v, &j)
	case string:
		return json.Unmarshal([]byte(v), &j)
	default:
		return fmt.Errorf("cannot scan %T into JSONB", value)
	}
}

func (j JSONB) Value() (interface{}, error) {
	if j == nil {
		return nil, nil
	}
	return json.Marshal(j)
}

// GeographyPoint represents a PostGIS geography point
type GeographyPoint struct {
	Lat float64
	Lon float64
}

func (g *GeographyPoint) Scan(value interface{}) error {
	if value == nil {
		return nil
	}
	// PostGIS returns EWKB format, we need to parse it
	// For simplicity, assume it's already handled by pgx
	return nil
}

// Pagination params
type PaginationParams struct {
	Cursor string
	Limit  int
}

func (p *PaginationParams) Normalize() {
	if p.Limit <= 0 {
		p.Limit = 20
	}
	if p.Limit > 100 {
		p.Limit = 100
	}
}

type Cursor struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"timestamp"`
}

func EncodeCursor(id string, timestamp time.Time) string {
	c := Cursor{ID: id, Timestamp: timestamp.UnixMilli()}
	data, _ := json.Marshal(c)
	return string(data)
}

func DecodeCursor(s string) (*Cursor, error) {
	var c Cursor
	err := json.Unmarshal([]byte(s), &c)
	return &c, err
}

// TxManager manages database transactions
type TxManager struct {
	pool *pgxpool.Pool
}

func NewTxManager(pool *pgxpool.Pool) *TxManager {
	return &TxManager{pool: pool}
}

func (tm *TxManager) RunInTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := tm.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			tx.Rollback(ctx)
			panic(p)
		}
	}()

	if err := fn(tx); err != nil {
		tx.Rollback(ctx)
		return err
	}

	return tx.Commit(ctx)
}

// OutboxEventType represents outbox event type
type OutboxEventType string

const (
	OutboxEventAccountCreated          OutboxEventType = "account.created"
	OutboxEventVerificationStarted     OutboxEventType = "verification.started"
	OutboxEventVerificationPassed      OutboxEventType = "verification.passed"
	OutboxEventVerificationFailed      OutboxEventType = "verification.failed"
	OutboxEventVerificationRevoked     OutboxEventType = "verification.revoked"
	OutboxEventProfilePublished        OutboxEventType = "profile.published"
	OutboxEventLikeCreated             OutboxEventType = "like.created"
	OutboxEventMatchCreated            OutboxEventType = "match.created"
	OutboxEventMessageCreated          OutboxEventType = "message.created"
	OutboxEventBlockCreated            OutboxEventType = "block.created"
	OutboxEventReportCreated           OutboxEventType = "report.created"
	OutboxEventPurchaseCreated         OutboxEventType = "purchase.created"
	OutboxEventPaymentConfirmed        OutboxEventType = "payment.confirmed"
	OutboxEventSuperLikeSent           OutboxEventType = "superlike.sent"
	OutboxEventAccountDeletionRequested OutboxEventType = "account.deletion_requested"
)

// OutboxEvent represents an outbox event
type OutboxEvent struct {
	ID            uuid.UUID
	AggregateType string
	AggregateID   uuid.UUID
	EventType     OutboxEventType
	Payload       JSONB
	CreatedAt     time.Time
	ProcessedAt   *time.Time
	Attempts      int
	NextAttemptAt time.Time
}

// VerificationStatus represents verification status
type VerificationStatus string

const (
	VerificationStatusUnverified     VerificationStatus = "unverified"
	VerificationStatusPending        VerificationStatus = "pending"
	VerificationStatusManualReview   VerificationStatus = "manual_review"
	VerificationStatusVerified       VerificationStatus = "verified"
	VerificationStatusRejected       VerificationStatus = "rejected"
	VerificationStatusSuspended      VerificationStatus = "suspended"
	VerificationStatusRevoked        VerificationStatus = "revoked"
)

func (s VerificationStatus) CanAccessDating() bool {
	return s == VerificationStatusVerified
}

// AccountStatus represents account status
type AccountStatus string

const (
	AccountStatusPending        AccountStatus = "pending"
	AccountStatusActive         AccountStatus = "active"
	AccountStatusPaused         AccountStatus = "paused"
	AccountStatusSuspended      AccountStatus = "suspended"
	AccountStatusDeletionPending AccountStatus = "deletion_pending"
	AccountStatusDeleted        AccountStatus = "deleted"
)

func (s AccountStatus) CanAccessDating() bool {
	return s == AccountStatusActive
}

// LikeType represents like type
type LikeType string

const (
	LikeTypeRegular LikeType = "regular"
	LikeTypeSuper   LikeType = "super"
)

// MessageType represents message type
type MessageType string

const (
	MessageTypeText  MessageType = "text"
	MessageTypeImage MessageType = "image"
	MessageTypeAudio MessageType = "audio"
	MessageTypeVideo MessageType = "video"
	MessageTypeFile  MessageType = "file"
)

// ModerationStatus represents moderation status
type ModerationStatus string

const (
	ModerationStatusPending  ModerationStatus = "pending"
	ModerationStatusApproved ModerationStatus = "approved"
	ModerationStatusRejected ModerationStatus = "rejected"
)

// ReportCategory represents report category
type ReportCategory string

const (
	ReportCategoryImpersonation              ReportCategory = "impersonation"
	ReportCategoryScam                       ReportCategory = "scam"
	ReportCategoryHarassment                 ReportCategory = "harassment"
	ReportCategoryThreats                    ReportCategory = "threats"
	ReportCategorySexualMisconduct           ReportCategory = "sexual_misconduct"
	ReportCategoryNonConsensualIntimateContent ReportCategory = "non_consensual_intimate_content"
	ReportCategoryHateAbuse                  ReportCategory = "hate_abuse"
	ReportCategoryUnderage                   ReportCategory = "underage"
	ReportCategorySpam                       ReportCategory = "spam"
	ReportCategoryOther                      ReportCategory = "other"
)

// WalletTransactionType represents wallet transaction type
type WalletTransactionType string

const (
	WalletTransactionTypePurchaseCredit WalletTransactionType = "purchase_credit"
	WalletTransactionTypeSuperLikeDebit WalletTransactionType = "superlike_debit"
	WalletTransactionTypeRefund         WalletTransactionType = "refund"
	WalletTransactionTypeAdjustment     WalletTransactionType = "adjustment"
	WalletTransactionTypeExpiry         WalletTransactionType = "expiry"
)

// PurchaseStatus represents purchase status
type PurchaseStatus string

const (
	PurchaseStatusPending   PurchaseStatus = "pending"
	PurchaseStatusConfirmed PurchaseStatus = "confirmed"
	PurchaseStatusFailed    PurchaseStatus = "failed"
	PurchaseStatusRefunded  PurchaseStatus = "refunded"
)

// MatchStatus represents match status
type MatchStatus string

const (
	MatchStatusActive   MatchStatus = "active"
	MatchStatusUnmatched MatchStatus = "unmatched"
)

// ConversationStatus represents conversation status
type ConversationStatus string

const (
	ConversationStatusActive   ConversationStatus = "active"
	ConversationStatusArchived ConversationStatus = "archived"
)

// ActorType represents audit log actor type
type ActorType string

const (
	ActorTypeSystem  ActorType = "system"
	ActorTypeUser    ActorType = "user"
	ActorTypeAdmin   ActorType = "admin"
	ActorTypeProvider ActorType = "provider"
)

// AuditAction represents audit log action
type AuditAction string

const (
	AuditActionUserCreated           AuditAction = "user_created"
	AuditActionUserUpdated           AuditAction = "user_updated"
	AuditActionUserDeleted           AuditAction = "user_deleted"
	AuditActionLogin                 AuditAction = "login"
	AuditActionLogout                AuditAction = "logout"
	AuditActionPasswordChanged       AuditAction = "password_changed"
	AuditActionVerificationStarted   AuditAction = "verification_started"
	AuditActionVerificationPassed    AuditAction = "verification_passed"
	AuditActionVerificationFailed    AuditAction = "verification_failed"
	AuditActionProfilePublished      AuditAction = "profile_published"
	AuditActionLikeCreated           AuditAction = "like_created"
	AuditActionMatchCreated          AuditAction = "match_created"
	AuditActionMessageSent           AuditAction = "message_sent"
	AuditActionBlockCreated          AuditAction = "block_created"
	AuditActionReportCreated         AuditAction = "report_created"
	AuditActionPurchaseCreated       AuditAction = "purchase_created"
	AuditActionPaymentConfirmed      AuditAction = "payment_confirmed"
	AuditActionSuperLikeSent         AuditAction = "superlike_sent"
	AuditActionAccountDeletionReq    AuditAction = "account_deletion_requested"
)

// NewUUID generates a new UUID
func NewUUID() uuid.UUID {
	return uuid.New()
}

// WithTransaction executes a function within a database transaction
func WithTransaction(ctx context.Context, pool *pgxpool.Pool, fn func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			tx.Rollback(ctx)
			panic(p)
		}
	}()

	if err := fn(ctx, tx); err != nil {
		tx.Rollback(ctx)
		return err
	}

	return tx.Commit(ctx)
}