package discovery

import (
	"net/http"

	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

func RegisterRoutes(mux *http.ServeMux, service *Service, authMiddleware func(http.Handler) http.Handler, verifiedMiddleware func(http.Handler) http.Handler) {
	handlers := NewHandlers(service)

	// Verified-only routes
	verified := http.NewServeMux()
	verified.HandleFunc("GET /v1/discovery", handlers.GetFeedHandler)
	verified.HandleFunc("GET /v1/profiles/{profileId}", handlers.GetProfileHandler)
	verified.HandleFunc("POST /v1/discovery/{profileId}/impression", handlers.RecordImpressionHandler)

	mux.Handle("/v1/discovery/", verifiedMiddleware(authMiddleware(verified)))
	mux.Handle("/v1/profiles/", verifiedMiddleware(authMiddleware(verified)))
}