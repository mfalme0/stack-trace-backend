package messaging

import (
	"net/http"

	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

func RegisterRoutes(mux *http.ServeMux, service *Service, authMiddleware func(http.Handler) http.Handler, verifiedMiddleware func(http.Handler) http.Handler) {
	handlers := NewHandlers(service)

	// Verified-only routes
	verified := http.NewServeMux()
	verified.HandleFunc("GET /v1/conversations", handlers.GetConversationsHandler)
	verified.HandleFunc("GET /v1/conversations/{conversationId}/messages", handlers.GetMessagesHandler)
	verified.HandleFunc("POST /v1/conversations/{conversationId}/messages", handlers.SendMessageHandler)
	verified.HandleFunc("POST /v1/conversations/{conversationId}/read", handlers.MarkAsReadHandler)

	mux.Handle("/v1/conversations/", verifiedMiddleware(authMiddleware(verified)))
}