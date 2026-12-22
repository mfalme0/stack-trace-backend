package verification

import (
	"github.com/go-chi/chi/v5"
	"github.com/mfalme0/stack-trace-backend/internal/auth"
	"github.com/mfalme0/stack-trace-backend/internal/accounts"
)

func RegisterRoutes(r chi.Router, service *VerificationService, authService *auth.Service, accountsService *accounts.Service) {
	handlers := NewHandlers(service)

	// Protected routes (require authentication)
	r.Group(func(r chi.Router) {
		r.Use(auth.AuthMiddleware(authService))
		r.Use(auth.VerifiedOnlyMiddleware(accountsService))

		r.Post("/v1/verification/sessions", handlers.CreateSessionHandler)
		r.Get("/v1/verification/status", handlers.GetStatusHandler)
		r.Post("/v1/verification/sessions/{id}/retry", handlers.RetryHandler)
		r.Post("/v1/verification/appeals", handlers.AppealHandler)
	})

	// Webhook routes (no auth, but provider signature verification)
	r.Post("/v1/webhooks/verification/{provider}", handlers.WebhookHandler)
}