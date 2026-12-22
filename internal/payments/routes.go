package payments

import (
	"net/http"

	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

func RegisterRoutes(mux *http.ServeMux, service *Service, authMiddleware func(http.Handler) http.Handler, verifiedMiddleware func(http.Handler) http.Handler) {
	handlers := NewHandlers(service)

	// Verified-only routes
	verified := http.NewServeMux()
	verified.HandleFunc("GET /v1/superlikes/packs", handlers.GetPacksHandler)
	verified.HandleFunc("POST /v1/purchases", handlers.CreatePurchaseHandler)
	verified.HandleFunc("GET /v1/purchases", handlers.GetPurchasesHandler)

	mux.Handle("/v1/superlikes/", verifiedMiddleware(authMiddleware(verified)))
	mux.Handle("/v1/purchases/", verifiedMiddleware(authMiddleware(verified)))

	// Webhook routes (no auth, provider signature verification)
	mux.HandleFunc("POST /v1/webhooks/payments/{provider}", handlers.WebhookHandler)
}