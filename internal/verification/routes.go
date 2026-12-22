package verification

import (
	"net/http"

	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

func RegisterRoutes(mux *http.ServeMux, service *VerificationService, authMiddleware func(http.Handler) http.Handler) {
	handlers := NewHandlers(service)

	// Protected routes (require authentication)
	mux.Handle("POST /v1/verification/sessions", authMiddleware(http.HandlerFunc(handlers.CreateSessionHandler)))
	mux.Handle("GET /v1/verification/status", authMiddleware(http.HandlerFunc(handlers.GetStatusHandler)))
	mux.Handle("POST /v1/verification/sessions/{id}/retry", authMiddleware(http.HandlerFunc(handlers.RetryHandler)))
	mux.Handle("POST /v1/verification/appeals", authMiddleware(http.HandlerFunc(handlers.AppealHandler)))

	// Webhook routes (no auth, but provider signature verification)
	mux.Handle("POST /v1/webhooks/verification/{provider}", http.HandlerFunc(handlers.WebhookHandler))
}