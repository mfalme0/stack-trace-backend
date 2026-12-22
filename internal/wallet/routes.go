package wallet

import (
	"net/http"

	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

func RegisterRoutes(mux *http.ServeMux, service *Service, authMiddleware func(http.Handler) http.Handler, verifiedMiddleware func(http.Handler) http.Handler) {
	handlers := NewHandlers(service)

	// Verified-only routes
	verified := http.NewServeMux()
	verified.HandleFunc("GET /v1/wallet", handlers.GetWalletHandler)
	verified.HandleFunc("GET /v1/wallet/transactions", handlers.GetTransactionsHandler)

	mux.Handle("/v1/wallet/", verifiedMiddleware(authMiddleware(verified)))
}