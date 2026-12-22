package verification

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// MockProvider implements the Provider interface for testing
type MockProvider struct {
	config   ProviderConfig
	sessions map[string]*mockSession
}

type mockSession struct {
	ID             string
	UserID         string
	Status         string
	Result         *VerificationResult
	CreatedAt      time.Time
	ExpiresAt      time.Time
	ProviderRef    string
}

func NewMockProvider(cfg ProviderConfig) *MockProvider {
	return &MockProvider{
		config:   cfg,
		sessions: make(map[string]*mockSession),
	}
}

func (p *MockProvider) Name() string {
	return "mock"
}

func (p *MockProvider) CreateSession(ctx context.Context, userID, purpose, returnURL string) (*SessionResult, error) {
	// Generate mock session ID
	sessionID := generateRandomID()
	providerRef := "mock_" + sessionID

	session := &mockSession{
		ID:          sessionID,
		UserID:      userID,
		Status:      "pending",
		ProviderRef: providerRef,
		CreatedAt:   time.Now(),
		ExpiresAt:   time.Now().Add(24 * time.Hour),
	}

	p.sessions[providerRef] = session

	// Return a mock provider URL that simulates the verification flow
	return &SessionResult{
		SessionID:         sessionID,
		ProviderReference: providerRef,
		ProviderURL:       fmt.Sprintf("%s/mock-verification?session=%s&return_url=%s", p.config.BaseURL, providerRef, returnURL),
		ExpiresAt:         session.ExpiresAt,
	}, nil
}

func (p *MockProvider) GetSessionStatus(ctx context.Context, providerReference string) (*SessionStatus, error) {
	session, ok := p.sessions[providerReference]
	if !ok {
		return nil, fmt.Errorf("session not found: %s", providerReference)
	}

	return &SessionStatus{
		ProviderReference: providerReference,
		Status:            session.Status,
		Result:            session.Result,
	}, nil
}

func (p *MockProvider) VerifyWebhook(r *http.Request) (*WebhookEvent, error) {
	// For mock, we accept any webhook with the right structure
	var payload map[string]any
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("parse payload: %w", err)
	}

	jobID, _ := payload["job_id"].(string)
	eventType, _ := payload["event_type"].(string)
	eventID, _ := payload["event_id"].(string)

	if eventID == "" {
		eventID = generateRandomID()
	}

	return &WebhookEvent{
		EventID:        eventID,
		EventType:      eventType,
		ProviderRef:    jobID,
		Payload:        mustMarshal(payload),
		ReceivedAt:     time.Now(),
		SignatureValid: true, // Mock always valid
	}, nil
}

func (p *MockProvider) ParseResult(event *WebhookEvent) (*VerificationResult, error) {
	var payload map[string]any
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return nil, fmt.Errorf("parse payload: %w", err)
	}

	// Extract result from payload
	result := &VerificationResult{
		DocumentCountry:      getString(payload, "document_country"),
		DocumentType:         getString(payload, "document_type"),
		AgeEligible:          getBool(payload, "age_eligible"),
		DocumentCheckResult:  getString(payload, "document_check_result"),
		LivenessResult:       getString(payload, "liveness_result"),
		FaceMatchResult:      getString(payload, "face_match_result"),
		DuplicateCheckResult: getString(payload, "duplicate_check_result"),
		ProviderResultCode:   getString(payload, "result_code"),
	}

	if verifiedAt := getString(payload, "verified_at"); verifiedAt != "" {
		if t, err := time.Parse(time.RFC3339, verifiedAt); err == nil {
			result.VerifiedAt = &t
		}
	}

	return result, nil
}

func (p *MockProvider) RequestDeletion(ctx context.Context, providerReference string) error {
	delete(p.sessions, providerReference)
	return nil
}

// Mock helper methods for testing

// SetMockResult sets a mock result for a session (for testing)
func (p *MockProvider) SetMockResult(providerRef string, result *VerificationResult) {
	if session, ok := p.sessions[providerRef]; ok {
		session.Status = "completed"
		session.Result = result
	}
}

// SetMockStatus sets a mock status for a session (for testing)
func (p *MockProvider) SetMockStatus(providerRef, status string) {
	if session, ok := p.sessions[providerRef]; ok {
		session.Status = status
	}
}

// GetMockSession returns the mock session (for testing)
func (p *MockProvider) GetMockSession(providerRef string) *mockSession {
	return p.sessions[providerRef]
}

// Helper functions

func generateRandomID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func mustMarshal(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func getString(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func getBool(m map[string]any, key string) bool {
	if v, ok := m[key].(bool); ok {
		return v
	}
	return false
}