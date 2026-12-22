package likes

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

		r.Post("/v1/profiles/{profileId}/like", handlers.CreateLikeHandler)
		r.Post("/v1/profiles/{profileId}/pass", handlers.CreatePassHandler)
		r.Get("/v1/likes/incoming", handlers.GetIncomingLikesHandler)
		r.Get("/v1/likes/outgoing", handlers.GetOutgoingLikesHandler)
	})
}