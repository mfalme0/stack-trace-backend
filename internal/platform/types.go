package platform

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

type UUID uuid.UUID

func NewUUID() UUID {
	return UUID(uuid.New())
}

func ParseUUID(s string) (UUID, error) {
	id, err := uuid.Parse(s)
	return UUID(id), err
}

func (u UUID) String() string {
	return uuid.UUID(u).String()
}

func (u UUID) IsZero() bool {
	return uuid.UUID(u) == uuid.Nil
}

func (u UUID) MarshalJSON() ([]byte, error) {
	return json.Marshal(uuid.UUID(u).String())
}

func (u *UUID) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	id, err := uuid.Parse(s)
	*u = UUID(id)
	return err
}

func (u UUID) Value() (driver.Value, error) {
	if u.IsZero() {
		return nil, nil
	}
	return uuid.UUID(u).String(), nil
}

func (u *UUID) Scan(value interface{}) error {
	if value == nil {
		*u = UUID{}
		return nil
	}
	switch v := value.(type) {
	case string:
		id, err := uuid.Parse(v)
		*u = UUID(id)
		return err
	case []byte:
		id, err := uuid.Parse(string(v))
		*u = UUID(id)
		return err
	case uuid.UUID:
		*u = UUID(v)
		return nil
	default:
		return fmt.Errorf("cannot scan %T into UUID", value)
	}
}

type JSONB map[string]any

func (j JSONB) Value() (driver.Value, error) {
	if j == nil {
		return nil, nil
	}
	return json.Marshal(j)
}

func (j *JSONB) Scan(value interface{}) error {
	if value == nil {
		*j = nil
		return nil
	}
	switch v := value.(type) {
	case []byte:
		return json.Unmarshal(v, j)
	case string:
		return json.Unmarshal([]byte(v), j)
	default:
		return fmt.Errorf("cannot scan %T into JSONB", value)
	}
}

type Timestamptz time.Time

func (t Timestamptz) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Time(t).Format(time.RFC3339Nano))
}

func (t *Timestamptz) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	parsed, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return err
	}
	*t = Timestamptz(parsed)
	return nil
}

func (t Timestamptz) Value() (driver.Value, error) {
	if time.Time(t).IsZero() {
		return nil, nil
	}
	return time.Time(t), nil
}

func (t *Timestamptz) Scan(value interface{}) error {
	if value == nil {
		*t = Timestamptz{}
		return nil
	}
	switch v := value.(type) {
	case time.Time:
		*t = Timestamptz(v)
		return nil
	case *time.Time:
		if v != nil {
			*t = Timestamptz(*v)
		}
		return nil
	case string:
		parsed, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return err
		}
		*t = Timestamptz(parsed)
		return nil
	case []byte:
		parsed, err := time.Parse(time.RFC3339Nano, string(v))
		if err != nil {
			return err
		}
		*t = Timestamptz(parsed)
		return nil
	default:
		return fmt.Errorf("cannot scan %T into Timestamptz", value)
	}
}

type AccountStatus string

const (
	AccountStatusPending        AccountStatus = "pending"
	AccountStatusActive         AccountStatus = "active"
	AccountStatusPaused         AccountStatus = "paused"
	AccountStatusSuspended      AccountStatus = "suspended"
	AccountStatusDeletionPending AccountStatus = "deletion_pending"
	AccountStatusDeleted        AccountStatus = "deleted"
)

func (s AccountStatus) IsValid() bool {
	switch s {
	case AccountStatusPending, AccountStatusActive, AccountStatusPaused,
		AccountStatusSuspended, AccountStatusDeletionPending, AccountStatusDeleted:
		return true
	}
	return false
}

func (s AccountStatus) CanAccessDating() bool {
	return s == AccountStatusActive
}

type VerificationStatus string

const (
	VerificationStatusUnverified    VerificationStatus = "unverified"
	VerificationStatusPending       VerificationStatus = "pending"
	VerificationStatusManualReview  VerificationStatus = "manual_review"
	VerificationStatusVerified      VerificationStatus = "verified"
	VerificationStatusRejected      VerificationStatus = "rejected"
	VerificationStatusSuspended     VerificationStatus = "suspended"
	VerificationStatusRevoked       VerificationStatus = "revoked"
)

func (s VerificationStatus) IsValid() bool {
	switch s {
	case VerificationStatusUnverified, VerificationStatusPending, VerificationStatusManualReview,
		VerificationStatusVerified, VerificationStatusRejected, VerificationStatusSuspended, VerificationStatusRevoked:
		return true
	}
	return false
}

func (s VerificationStatus) IsVerified() bool {
	return s == VerificationStatusVerified
}

func (s VerificationStatus) CanAccessDating() bool {
	return s == VerificationStatusVerified
}

type Gender string

const (
	GenderMan    Gender = "man"
	GenderWoman  Gender = "woman"
	GenderNonBinary Gender = "non_binary"
	GenderOther  Gender = "other"
	GenderPreferNotToSay Gender = "prefer_not_to_say"
)

type RelationshipIntention string

const (
	RelationshipIntentionLongTerm   RelationshipIntention = "long_term"
	RelationshipIntentionShortTerm  RelationshipIntention = "short_term"
	RelationshipIntentionFriendship RelationshipIntention = "friendship"
	RelationshipIntentionExploring  RelationshipIntention = "exploring"
)

type ModerationStatus string

const (
	ModerationStatusPending  ModerationStatus = "pending"
	ModerationStatusApproved ModerationStatus = "approved"
	ModerationStatusRejected ModerationStatus = "rejected"
	ModerationStatusFlagged  ModerationStatus = "flagged"
)

type MessageType string

const (
	MessageTypeText     MessageType = "text"
	MessageTypeImage    MessageType = "image"
	MessageTypeVideo    MessageType = "video"
	MessageTypeAudio    MessageType = "audio"
	MessageTypeSystem   MessageType = "system"
)

type TransactionType string

const (
	TransactionTypePurchaseCredit TransactionType = "purchase_credit"
	TransactionTypeSuperLikeDebit TransactionType = "superlike_debit"
	TransactionTypeRefund         TransactionType = "refund"
	TransactionTypeAdjustment     TransactionType = "adjustment"
)

type PurchaseStatus string

const (
	PurchaseStatusPending   PurchaseStatus = "pending"
	PurchaseStatusConfirmed PurchaseStatus = "confirmed"
	PurchaseStatusFailed    PurchaseStatus = "failed"
	PurchaseStatusRefunded  PurchaseStatus = "refunded"
)

type ReportCategory string

const (
	ReportCategoryHarassment    ReportCategory = "harassment"
	ReportCategorySpam          ReportCategory = "spam"
	ReportCategoryFakeProfile   ReportCategory = "fake_profile"
	ReportCategoryInappropriate ReportCategory = "inappropriate"
	ReportCategoryScam          ReportCategory = "scam"
	ReportCategoryViolence      ReportCategory = "violence"
	ReportCategoryOther         ReportCategory = "other"
)

type BlockReason string

const (
	BlockReasonUserRequest   BlockReason = "user_request"
	BlockReasonModeration    BlockReason = "moderation"
	BlockReasonSafety        BlockReason = "safety"
)

type AuditAction string

const (
	AuditActionUserCreated         AuditAction = "user_created"
	AuditActionUserUpdated         AuditAction = "user_updated"
	AuditActionUserDeleted         AuditAction = "user_deleted"
	AuditActionLogin               AuditAction = "login"
	AuditActionLogout              AuditAction = "logout"
	AuditActionPasswordChanged     AuditAction = "password_changed"
	AuditActionVerificationStarted AuditAction = "verification_started"
	AuditActionVerificationPassed  AuditAction = "verification_passed"
	AuditActionVerificationFailed  AuditAction = "verification_failed"
	AuditActionProfilePublished    AuditAction = "profile_published"
	AuditActionLikeCreated         AuditAction = "like_created"
	AuditActionMatchCreated        AuditAction = "match_created"
	AuditActionMessageSent         AuditAction = "message_sent"
	AuditActionBlockCreated        AuditAction = "block_created"
	AuditActionReportCreated       AuditAction = "report_created"
	AuditActionPurchaseCreated     AuditAction = "purchase_created"
	AuditActionPaymentConfirmed    AuditAction = "payment_confirmed"
	AuditActionSuperLikeSent       AuditAction = "superlike_sent"
	AuditActionAccountDeletionReq  AuditAction = "account_deletion_requested"
)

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

type Cursor string

func EncodeCursor(id UUID, createdAt time.Time) Cursor {
	data := fmt.Sprintf("%s|%d", id.String(), createdAt.UnixMilli())
	return Cursor(data)
}

func DecodeCursor(cursor Cursor) (UUID, time.Time, error) {
	var idStr string
	var ts int64
	n, err := fmt.Sscanf(string(cursor), "%s|%d", &idStr, &ts)
	if err != nil || n != 2 {
		return UUID{}, time.Time{}, errors.New("invalid cursor format")
	}
	id, err := ParseUUID(idStr)
	if err != nil {
		return UUID{}, time.Time{}, err
	}
	return id, time.UnixMilli(ts), nil
}

type PaginationParams struct {
	Cursor Cursor
	Limit  int
}

func (p *PaginationParams) Normalize(defaultLimit, maxLimit int) {
	if p.Limit <= 0 {
		p.Limit = defaultLimit
	}
	if p.Limit > maxLimit {
		p.Limit = maxLimit
	}
}

type PaginatedResponse[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *Cursor `json:"next_cursor,omitempty"`
	HasMore    bool    `json:"has_more"`
}

func NewPaginatedResponse[T any](items []T, limit int, nextCursor *Cursor) PaginatedResponse[T] {
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return PaginatedResponse[T]{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}
}

type IDTokenClaims struct {
	Subject   string   `json:"sub"`
	Email     string   `json:"email,omitempty"`
	Phone     string   `json:"phone,omitempty"`
	Verified  bool     `json:"verified"`
	Scopes    []string `json:"scopes,omitempty"`
	IssuedAt  int64    `json:"iat"`
	ExpiresAt int64    `json:"exp"`
	Issuer    string   `json:"iss"`
	Audience  string   `json:"aud"`
	JTI       string   `json:"jti"`
}

type RefreshTokenClaims struct {
	Subject   string `json:"sub"`
	SessionID string `json:"sid"`
	DeviceID  string `json:"did,omitempty"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
	Issuer    string `json:"iss"`
	JTI       string `json:"jti"`
}

type DeviceInfo struct {
	DeviceID       string `json:"device_id"`
	Platform       string `json:"platform"`
	AppVersion     string `json:"app_version"`
	OSVersion      string `json:"os_version"`
	PushToken      string `json:"push_token,omitempty"`
	LastIP         string `json:"last_ip,omitempty"`
}

func (d *DeviceInfo) HashDeviceID() string {
	return hashString(d.DeviceID)
}

func hashString(s string) string {
	return fmt.Sprintf("%x", pgtype.HashString(s))
}