package matches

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

		r.Get("/v1/matches", handlers.GetMatchesHandler)
		r.Get("/v1/matches/{matchId}", handlers.GetMatchHandler)
		r.Delete("/v1/matches/{matchId}", handlers.UnmatchHandler)
	})
}