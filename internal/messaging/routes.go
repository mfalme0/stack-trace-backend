package messaging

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

		r.Get("/v1/conversations", handlers.GetConversationsHandler)
		r.Get("/v1/conversations/{conversationId}/messages", handlers.GetMessagesHandler)
		r.Post("/v1/conversations/{conversationId}/messages", handlers.SendMessageHandler)
		r.Post("/v1/conversations/{conversationId}/read", handlers.MarkAsReadHandler)
	})
}