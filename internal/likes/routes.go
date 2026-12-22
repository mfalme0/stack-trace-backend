package likes

import (
	"net/http"

	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

func RegisterRoutes(mux *http.ServeMux, service *Service, authMiddleware func(http.Handler) http.Handler, verifiedMiddleware func(http.Handler) http.Handler) {
	handlers := NewHandlers(service)

	// Verified-only routes
	verified := http.NewServeMux()
	verified.HandleFunc("POST /v1/profiles/{profileId}/like", handlers.CreateLikeHandler)
	verified.HandleFunc("POST /v1/profiles/{profileId}/pass", handlers.CreatePassHandler)
	verified.HandleFunc("GET /v1/likes/incoming", handlers.GetIncomingLikesHandler)
	verified.HandleFunc("GET /v1/likes/outgoing", handlers.GetOutgoingLikesHandler)

	mux.Handle("/v1/profiles/", verifiedMiddleware(authMiddleware(verified)))
	mux.Handle("/v1/likes/", verifiedMiddleware(authMiddleware(verified)))
}