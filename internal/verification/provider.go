package verification

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

// Provider defines the interface for identity verification providers
type Provider interface {
	// CreateSession initiates a new verification session
	CreateSession(ctx context.Context, userID string, purpose string, returnURL string) (*SessionResult, error)

	// GetSessionStatus retrieves the current status of a verification session
	GetSessionStatus(ctx context.Context, providerReference string) (*SessionStatus, error)

	// VerifyWebhook validates and parses a webhook payload from the provider
	VerifyWebhook(r *http.Request) (*WebhookEvent, error)

	// ParseResult extracts the verification result from a webhook event
	ParseResult(event *WebhookEvent) (*VerificationResult, error)

	// RequestDeletion requests deletion of user data from the provider
	RequestDeletion(ctx context.Context, providerReference string) error

	// Name returns the provider identifier
	Name() string
}

// SessionResult represents the result of creating a verification session
type SessionResult struct {
	SessionID           string
	ProviderReference   string
	ProviderURL         string // URL to redirect user for verification
	ExpiresAt           time.Time
}

// SessionStatus represents the current status of a verification session
type SessionStatus struct {
	ProviderReference string
	Status            string // pending, completed, failed, expired, cancelled
	Result            *VerificationResult
}

// VerificationResult represents the parsed verification result
type VerificationResult struct {
	DocumentCountry      string
	DocumentType         string
	AgeEligible          bool
	DocumentCheckResult  string
	LivenessResult       string
	FaceMatchResult      string
	DuplicateCheckResult string
	ProviderResultCode   string
	VerifiedAt           *time.Time
	ReviewedBy           *string
}

// WebhookEvent represents a verified webhook event from the provider
type WebhookEvent struct {
	EventID        string
	EventType      string
	ProviderRef    string
	Payload        json.RawMessage
	ReceivedAt     time.Time
	SignatureValid bool
}

// ProviderConfig holds provider-specific configuration
type ProviderConfig struct {
	Provider      string            `json:"provider"`
	APIKey        string            `json:"api_key"`
	APISecret     string            `json:"api_secret"`
	WebhookSecret string            `json:"webhook_secret"`
	BaseURL       string            `json:"base_url"`
	Options       map[string]string `json:"options"`
}

// NewProvider creates a provider instance based on configuration
func NewProvider(cfg ProviderConfig, httpClient *http.Client) (Provider, error) {
	switch cfg.Provider {
	case "smileid":
		return NewSmileIDProvider(cfg, httpClient)
	case "mock":
		return NewMockProvider(cfg), nil
	default:
		return nil, fmt.Errorf("unknown verification provider: %s", cfg.Provider)
	}
}

// ProviderRegistry manages available providers
type ProviderRegistry struct {
	providers map[string]Provider
}

func NewProviderRegistry() *ProviderRegistry {
	return &ProviderRegistry{
		providers: make(map[string]Provider),
	}
}

func (r *ProviderRegistry) Register(name string, provider Provider) {
	r.providers[name] = provider
}

func (r *ProviderRegistry) Get(name string) (Provider, bool) {
	p, ok := r.providers[name]
	return p, ok
}

func (r *ProviderRegistry) GetDefault() (Provider, bool) {
	// Return the first registered provider as default
	for _, p := range r.providers {
		return p, true
	}
	return nil, false
}

// VerificationService handles verification business logic
type VerificationService struct {
	db       *platform.DB
	redis    *platform.RedisClient
	provider Provider
	registry *ProviderRegistry
	config   platform.Config
}

func NewVerificationService(
	db *platform.DB,
	redis *platform.RedisClient,
	provider Provider,
	registry *ProviderRegistry,
	config platform.Config,
) *VerificationService {
	return &VerificationService{
		db:       db,
		redis:    redis,
		provider: provider,
		registry: registry,
		config:   config,
	}
}

// StartVerification creates a new verification session for a user
func (s *VerificationService) StartVerification(ctx context.Context, userID string) (*SessionResult, error) {
	// Check if user already has a pending session
	existing, err := s.getPendingSession(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("check pending session: %w", err)
	}
	if existing != nil {
		return &SessionResult{
			SessionID:         existing.ID,
			ProviderReference: existing.ProviderSessionRef,
			ProviderURL:       "", // Already have session
			ExpiresAt:         existing.ExpiresAt,
		}, nil
	}

	// Create session with provider
	returnURL := fmt.Sprintf("%s/verification/callback", s.config.Server.Address)
	result, err := s.provider.CreateSession(ctx, userID, "age_verification", returnURL)
	if err != nil {
		return nil, fmt.Errorf("create provider session: %w", err)
	}

	// Store session in database
	session := &VerificationSession{
		UserID:                  userID,
		Provider:                s.provider.Name(),
		ProviderSessionRef:      result.ProviderReference,
		Status:                  "pending",
		AttemptNumber:           1,
		ExpiresAt:               result.ExpiresAt,
	}

	if err := s.createSession(ctx, session); err != nil {
		return nil, fmt.Errorf("store session: %w", err)
	}

	// Update user verification status to pending
	if err := s.updateUserVerificationStatus(ctx, userID, "pending", "verification_started"); err != nil {
		return nil, fmt.Errorf("update user status: %w", err)
	}

	return result, nil
}

// HandleWebhook processes a verification webhook from the provider
func (s *VerificationService) HandleWebhook(ctx context.Context, r *http.Request) error {
	event, err := s.provider.VerifyWebhook(r)
	if err != nil {
		return fmt.Errorf("verify webhook: %w", err)
	}

	// Check for duplicate event
	if err := s.checkAndMarkEventProcessed(ctx, event.EventID); err != nil {
		return fmt.Errorf("duplicate event check: %w", err)
	}

	// Parse result
	result, err := s.provider.ParseResult(event)
	if err != nil {
		return fmt.Errorf("parse result: %w", err)
	}

	// Get session by provider reference
	session, err := s.getSessionByProviderRef(ctx, event.ProviderRef)
	if err != nil {
		return fmt.Errorf("get session: %w", err)
	}
	if session == nil {
		return fmt.Errorf("session not found for provider ref: %s", event.ProviderRef)
	}

	// Update session status
	session.Status = "completed"
	session.CompletedAt = &event.ReceivedAt
	if err := s.updateSession(ctx, session); err != nil {
		return fmt.Errorf("update session: %w", err)
	}

	// Store verification result
	verificationResult := &VerificationResultModel{
		SessionID:            session.ID,
		DocumentCountry:      result.DocumentCountry,
		DocumentType:         result.DocumentType,
		AgeEligible:          result.AgeEligible,
		DocumentCheckResult:  result.DocumentCheckResult,
		LivenessResult:       result.LivenessResult,
		FaceMatchResult:      result.FaceMatchResult,
		DuplicateCheckResult: result.DuplicateCheckResult,
		ProviderResultCode:   result.ProviderResultCode,
		VerifiedAt:           result.VerifiedAt,
		ReviewedBy:           result.ReviewedBy,
	}
	if err := s.createResult(ctx, verificationResult); err != nil {
		return fmt.Errorf("store result: %w", err)
	}

	// Update user verification status
	newStatus := "rejected"
	if result.AgeEligible && result.DocumentCheckResult == "passed" && result.LivenessResult == "passed" && result.FaceMatchResult == "passed" {
		newStatus = "verified"
	}
	if err := s.updateUserVerificationStatus(ctx, session.UserID, newStatus, "webhook_processed"); err != nil {
		return fmt.Errorf("update user status: %w", err)
	}

	// Record status history
	if err := s.recordStatusHistory(ctx, session.UserID, "pending", newStatus, "webhook", "system"); err != nil {
		return fmt.Errorf("record history: %w", err)
	}

	// If verified, publish profile.published event to outbox
	if newStatus == "verified" {
		if err := s.publishVerifiedEvent(ctx, session.UserID); err != nil {
			return fmt.Errorf("publish verified event: %w", err)
		}
	}

	return nil
}

// GetVerificationStatus returns the current verification status for a user
func (s *VerificationService) GetVerificationStatus(ctx context.Context, userID string) (*VerificationStatus, error) {
	// Get user verification status from users table
	query := `SELECT verification_status FROM users WHERE id = $1`
	var status string
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&status)
	if err != nil {
		return nil, err
	}

	session, _ := s.getPendingSession(ctx, userID)

	var sessionID *string
	var provider *string
	if session != nil {
		sessionID = &session.ID
		provider = &session.Provider
	}

	return &VerificationStatus{
		Status:     status,
		SessionID:  sessionID,
		Provider:   provider,
	}, nil
}

// RetryVerification retries a failed verification session
func (s *VerificationService) RetryVerification(ctx context.Context, userID, sessionID string) (*SessionResult, error) {
	session, err := s.getSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil || session.UserID != userID {
		return nil, fmt.Errorf("session not found")
	}
	if session.Status != "failed" && session.Status != "expired" {
		return nil, fmt.Errorf("session cannot be retried")
	}

	// Increment attempt number
	session.AttemptNumber++
	session.Status = "pending"
	session.ExpiresAt = time.Now().Add(24 * time.Hour)
	if err := s.updateSession(ctx, session); err != nil {
		return nil, fmt.Errorf("update session: %w", err)
	}

	// Create new provider session
	returnURL := fmt.Sprintf("%s/verification/callback", s.config.Server.Address)
	result, err := s.provider.CreateSession(ctx, userID, "age_verification", returnURL)
	if err != nil {
		return nil, fmt.Errorf("create provider session: %w", err)
	}

	// Update session with new provider reference
	session.ProviderSessionRef = result.ProviderReference
	session.ExpiresAt = result.ExpiresAt
	if err := s.updateSession(ctx, session); err != nil {
		return nil, fmt.Errorf("update session: %w", err)
	}

	return result, nil
}

// SubmitAppeal submits a verification appeal
func (s *VerificationService) SubmitAppeal(ctx context.Context, userID, sessionID, reason string) error {
	session, err := s.getSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if session == nil || session.UserID != userID {
		return fmt.Errorf("session not found")
	}

	appeal := &VerificationAppeal{
		UserID:    userID,
		SessionID: sessionID,
		Reason:    reason,
		Status:    "pending",
	}

	return s.createAppeal(ctx, appeal)
}

// Private helper methods

func (s *VerificationService) getPendingSession(ctx context.Context, userID string) (*VerificationSession, error) {
	query := `
		SELECT id, user_id, provider, provider_session_reference, status, started_at, completed_at, attempt_number, expires_at
		FROM verification_sessions
		WHERE user_id = $1 AND status IN ('started', 'pending')
		ORDER BY started_at DESC
		LIMIT 1
	`
	var session VerificationSession
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(
		&session.ID, &session.UserID, &session.Provider, &session.ProviderSessionRef,
		&session.Status, &session.StartedAt, &session.CompletedAt, &session.AttemptNumber, &session.ExpiresAt,
	)
	if err != nil {
		return nil, nil
	}
	return &session, nil
}

func (s *VerificationService) getSession(ctx context.Context, sessionID string) (*VerificationSession, error) {
	query := `
		SELECT id, user_id, provider, provider_session_reference, status, started_at, completed_at, attempt_number, expires_at
		FROM verification_sessions
		WHERE id = $1
	`
	var session VerificationSession
	err := s.db.Pool.QueryRow(ctx, query, sessionID).Scan(
		&session.ID, &session.UserID, &session.Provider, &session.ProviderSessionRef,
		&session.Status, &session.StartedAt, &session.CompletedAt, &session.AttemptNumber, &session.ExpiresAt,
	)
	if err != nil {
		return nil, nil
	}
	return &session, nil
}

func (s *VerificationService) getSessionByProviderRef(ctx context.Context, providerRef string) (*VerificationSession, error) {
	query := `
		SELECT id, user_id, provider, provider_session_reference, status, started_at, completed_at, attempt_number, expires_at
		FROM verification_sessions
		WHERE provider_session_reference = $1
	`
	var session VerificationSession
	err := s.db.Pool.QueryRow(ctx, query, providerRef).Scan(
		&session.ID, &session.UserID, &session.Provider, &session.ProviderSessionRef,
		&session.Status, &session.StartedAt, &session.CompletedAt, &session.AttemptNumber, &session.ExpiresAt,
	)
	if err != nil {
		return nil, nil
	}
	return &session, nil
}

func (s *VerificationService) createSession(ctx context.Context, session *VerificationSession) error {
	query := `
		INSERT INTO verification_sessions (user_id, provider, provider_session_reference, status, attempt_number, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, started_at
	`
	return s.db.Pool.QueryRow(ctx, query,
		session.UserID, session.Provider, session.ProviderSessionRef, session.Status, session.AttemptNumber, session.ExpiresAt,
	).Scan(&session.ID, &session.StartedAt)
}

func (s *VerificationService) updateSession(ctx context.Context, session *VerificationSession) error {
	query := `
		UPDATE verification_sessions
		SET status = $1, completed_at = $2, provider_session_reference = $3, expires_at = $4, attempt_number = $5
		WHERE id = $6
	`
	_, err := s.db.Pool.Exec(ctx, query,
		session.Status, session.CompletedAt, session.ProviderSessionRef, session.ExpiresAt, session.AttemptNumber, session.ID,
	)
	return err
}

func (s *VerificationService) createResult(ctx context.Context, result *VerificationResultModel) error {
	query := `
		INSERT INTO verification_results (session_id, document_country, document_type, age_eligible, document_check_result, liveness_result, face_match_result, duplicate_check_result, provider_result_code, verified_at, reviewed_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id
	`
	return s.db.Pool.QueryRow(ctx, query,
		result.SessionID, result.DocumentCountry, result.DocumentType, result.AgeEligible,
		result.DocumentCheckResult, result.LivenessResult, result.FaceMatchResult,
		result.DuplicateCheckResult, result.ProviderResultCode, result.VerifiedAt, result.ReviewedBy,
	).Scan(&result.ID)
}

func (s *VerificationService) updateUserVerificationStatus(ctx context.Context, userID, status, reason string) error {
	query := `UPDATE users SET verification_status = $1, updated_at = NOW() WHERE id = $2`
	_, err := s.db.Pool.Exec(ctx, query, status, userID)
	return err
}

func (s *VerificationService) recordStatusHistory(ctx context.Context, userID, prevStatus, newStatus, reasonCode, actorType string) error {
	query := `
		INSERT INTO verification_status_history (user_id, previous_status, new_status, reason_code, actor_type)
		VALUES ($1, $2, $3, $4, $5)
	`
	_, err := s.db.Pool.Exec(ctx, query, userID, prevStatus, newStatus, reasonCode, actorType)
	return err
}

func (s *VerificationService) checkAndMarkEventProcessed(ctx context.Context, eventID string) error {
	// Use Redis for fast duplicate detection
	key := fmt.Sprintf("verification:webhook:%s", eventID)
	set, err := s.redis.Client.SetNX(ctx, key, "1", 24*time.Hour).Result()
	if err != nil {
		return err
	}
	if !set {
		return fmt.Errorf("duplicate webhook event: %s", eventID)
	}

	// Also store in database for audit
	query := `INSERT INTO payment_webhook_events (provider, provider_event_id, received_at, processing_status) VALUES ($1, $2, NOW(), 'completed')`
	_, err = s.db.Pool.Exec(ctx, query, s.provider.Name(), eventID)
	return err
}

func (s *VerificationService) publishVerifiedEvent(ctx context.Context, userID string) error {
	payload := map[string]any{
		"user_id": userID,
		"status":  "verified",
	}
	query := `
		INSERT INTO outbox_events (aggregate_type, aggregate_id, event_type, payload, next_attempt_at)
		VALUES ('user', $1, 'verification.passed', $2, NOW())
	`
	_, err := s.db.Pool.Exec(ctx, query, userID, payload)
	return err
}

func (s *VerificationService) getUser(ctx context.Context, userID string) (*User, error) {
	query := `SELECT id, email_normalized, phone_e164, date_of_birth FROM users WHERE id = $1`
	var user User
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&user.ID, &user.Email, &user.Phone, &user.DateOfBirth)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *VerificationService) createAppeal(ctx context.Context, appeal *VerificationAppeal) error {
	query := `
		INSERT INTO verification_appeals (user_id, session_id, reason, status)
		VALUES ($1, $2, $3, $4)
		RETURNING id
	`
	return s.db.Pool.QueryRow(ctx, query, appeal.UserID, appeal.SessionID, appeal.Reason, appeal.Status).Scan(&appeal.ID)
}

// Model types
type VerificationSession struct {
	ID                   string
	UserID               string
	Provider             string
	ProviderSessionRef   string
	Status               string
	StartedAt            time.Time
	CompletedAt          *time.Time
	AttemptNumber        int
	ExpiresAt            time.Time
}

type VerificationResultModel struct {
	ID                    string
	SessionID             string
	DocumentCountry       string
	DocumentType          string
	AgeEligible           bool
	DocumentCheckResult   string
	LivenessResult        string
	FaceMatchResult       string
	DuplicateCheckResult  string
	ProviderResultCode    string
	VerifiedAt            *time.Time
	ReviewedBy            *string
}

type VerificationAppeal struct {
	ID        string
	UserID    string
	SessionID string
	Reason    string
	Status    string
}

type User struct {
	ID           string
	Email        *string
	Phone        *string
	DateOfBirth  *time.Time
}

type VerificationStatus struct {
	Status     string
	SessionID  *string
	Provider   *string
}