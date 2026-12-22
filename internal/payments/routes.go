package payments

import (
	"github.com/go-chi/chi/v5"
	"github.com/mfalme0/stack-trace-backend/internal/auth"
	"github.com/mfalme0/stack-trace-backend/internal/accounts"
)

func RegisterRoutes(r chi.Router, service *Service, authService *auth.Service, accountsService *accounts.Service) {
	handlers := NewHandlers(service)

	// Verified-only routes group
	r.Group(func(r chi.Router) {
		r.Use(auth.AuthMiddleware(authService))
		r.Use(auth.VerifiedOnlyMiddleware(accountsService))

		r.Get("/v1/superlikes/packs", handlers.GetPacksHandler)
		r.Post("/v1/purchases", handlers.CreatePurchaseHandler)
		r.Get("/v1/purchases", handlers.GetPurchasesHandler)
	})

	// Webhook routes (no auth, provider signature verification at handler level)
	r.Post("/v1/webhooks/payments/{provider}", handlers.WebhookHandler)
}