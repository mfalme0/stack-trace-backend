package verification

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Handlers struct {
	service *VerificationService
}

func NewHandlers(service *VerificationService) *Handlers {
	return &Handlers{service: service}
}

// CreateSessionHandler handles POST /v1/verification/sessions
func (h *Handlers) CreateSessionHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	result, err := h.service.StartVerification(r.Context(), userID.String())
	if err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteCreated(w, r, map[string]any{
		"session_id":     result.SessionID,
		"provider_url":   result.ProviderURL,
		"expires_at":     result.ExpiresAt.Format(time.RFC3339),
	})
}

// GetStatusHandler handles GET /v1/verification/status
func (h *Handlers) GetStatusHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	status, err := h.service.GetVerificationStatus(r.Context(), userID.String())
	if err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteOK(w, r, status)
}

// RetryHandler handles POST /v1/verification/sessions/{id}/retry
func (h *Handlers) RetryHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	sessionID := r.PathValue("id")

	result, err := h.service.RetryVerification(r.Context(), userID.String(), sessionID)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithError(err))
		return
	}

	platform.WriteOK(w, r, map[string]any{
		"session_id":   result.SessionID,
		"provider_url": result.ProviderURL,
		"expires_at":   result.ExpiresAt.Format(time.RFC3339),
	})
}

// AppealHandler handles POST /v1/verification/appeals
func (h *Handlers) AppealHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	var req struct {
		SessionID string `json:"session_id"`
		Reason    string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("reason", "Invalid request body"))
		return
	}

	if req.SessionID == "" || req.Reason == "" {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("reason", "Session ID and reason are required"))
		return
	}

	if err := h.service.SubmitAppeal(r.Context(), userID.String(), req.SessionID, req.Reason); err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteCreated(w, r, map[string]string{
		"status": "appeal_submitted",
	})
}

// WebhookHandler handles POST /v1/webhooks/verification/{provider}
func (h *Handlers) WebhookHandler(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")

	// Verify the provider matches our configured provider
	if provider != h.service.provider.Name() {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("reason", "Unknown verification provider"))
		return
	}

	if err := h.service.HandleWebhook(r.Context(), r); err != nil {
		// Log error but return 200 to prevent provider retries for invalid signatures
		// The service logs the error internally
		platform.WriteOK(w, r, map[string]string{
			"status": "received",
		})
		return
	}

	platform.WriteOK(w, r, map[string]string{
		"status": "processed",
	})
}