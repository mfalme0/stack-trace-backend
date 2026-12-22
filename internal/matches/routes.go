package matches

import (
	"net/http"

	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

func RegisterRoutes(mux *http.ServeMux, service *Service, authMiddleware func(http.Handler) http.Handler, verifiedMiddleware func(http.Handler) http.Handler) {
	handlers := NewHandlers(service)

	// Verified-only routes
	verified := http.NewServeMux()
	verified.HandleFunc("GET /v1/matches", handlers.GetMatchesHandler)
	verified.HandleFunc("GET /v1/matches/{matchId}", handlers.GetMatchHandler)
	verified.HandleFunc("DELETE /v1/matches/{matchId}", handlers.UnmatchHandler)

	mux.Handle("/v1/matches/", verifiedMiddleware(authMiddleware(verified)))
}