package messaging

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Handlers struct {
	service *Service
}

func NewHandlers(service *Service) *Handlers {
	return &Handlers{service: service}
}

func (h *Handlers) GetConversationsHandler(w http.ResponseWriter, r *http.Request) {
	userIDStr := platform.GetUserID(r)
	if userIDStr == "" {
		platform.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing user ID")
		return
	}

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_USER_ID", "Invalid user ID")
		return
	}

	cursorStr := r.URL.Query().Get("cursor")
	limit := 20
	if l := r.URL.Query().Get("limit"); l != "" {
		if parsed, err := parseInt(l); err == nil && parsed > 0 && parsed <= 50 {
			limit = parsed
		}
	}

	var cursor *Cursor
	if cursorStr != "" {
		var decoded Cursor
		if err := decodeCursor(cursorStr, &decoded); err == nil {
			cursor = &decoded
		}
	}

	conversations, nextCursor, hasMore, err := h.service.GetConversations(r.Context(), userID, cursor, limit)
	if err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "CONVERSATIONS_FAILED", err.Error())
		return
	}

	var nextCursorStr *string
	if nextCursor != nil {
		encoded := encodeCursor(*nextCursor)
		nextCursorStr = &encoded
	}

	platform.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"conversations": conversations,
		"next_cursor":   nextCursorStr,
		"has_more":      hasMore,
	})
}

func (h *Handlers) GetMessagesHandler(w http.ResponseWriter, r *http.Request) {
	userIDStr := platform.GetUserID(r)
	if userIDStr == "" {
		platform.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing user ID")
		return
	}

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_USER_ID", "Invalid user ID")
		return
	}

	conversationIDStr := r.PathValue("conversationId")
	conversationID, err := uuid.Parse(conversationIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_CONVERSATION_ID", "Invalid conversation ID")
		return
	}

	cursorStr := r.URL.Query().Get("cursor")
	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if parsed, err := parseInt(l); err == nil && parsed > 0 && parsed <= 100 {
			limit = parsed
		}
	}

	var cursor *Cursor
	if cursorStr != "" {
		var decoded Cursor
		if err := decodeCursor(cursorStr, &decoded); err == nil {
			cursor = &decoded
		}
	}

	messages, nextCursor, hasMore, err := h.service.GetMessages(r.Context(), userID, conversationID, cursor, limit)
	if err != nil {
		if platform.IsForbidden(err) {
			platform.WriteError(w, r, http.StatusForbidden, "FORBIDDEN", "Not a member of this conversation")
			return
		}
		platform.WriteError(w, r, http.StatusInternalServerError, "MESSAGES_FAILED", err.Error())
		return
	}

	var nextCursorStr *string
	if nextCursor != nil {
		encoded := encodeCursor(*nextCursor)
		nextCursorStr = &encoded
	}

	platform.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"messages":     messages,
		"next_cursor":  nextCursorStr,
		"has_more":     hasMore,
	})
}

func (h *Handlers) SendMessageHandler(w http.ResponseWriter, r *http.Request) {
	userIDStr := platform.GetUserID(r)
	if userIDStr == "" {
		platform.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing user ID")
		return
	}

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_USER_ID", "Invalid user ID")
		return
	}

	conversationIDStr := r.PathValue("conversationId")
	conversationID, err := uuid.Parse(conversationIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_CONVERSATION_ID", "Invalid conversation ID")
		return
	}

	var req struct {
		Body            *string   `json:"body"`
		MessageType     string    `json:"message_type"`
		ClientMessageID string    `json:"client_message_id"`
		AttachmentIDs   []uuid.UUID `json:"attachment_ids"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	if req.ClientMessageID == "" {
		platform.WriteError(w, r, http.StatusBadRequest, "CLIENT_MESSAGE_ID_REQUIRED", "Client message ID is required")
		return
	}

	if req.MessageType == "" {
		req.MessageType = "text"
	}

	if req.Body == nil && req.MessageType == "text" {
		platform.WriteError(w, r, http.StatusBadRequest, "BODY_REQUIRED", "Message body is required for text messages")
		return
	}

	msg, err := h.service.SendMessage(r.Context(), userID, conversationID, req.Body, req.MessageType, req.ClientMessageID, req.AttachmentIDs)
	if err != nil {
		if platform.IsForbidden(err) {
			platform.WriteError(w, r, http.StatusForbidden, "FORBIDDEN", "Cannot send message")
			return
		}
		if platform.IsBlocked(err) {
			platform.WriteError(w, r, http.StatusForbidden, "BLOCKED", "Cannot send message to this user")
			return
		}
		platform.WriteError(w, r, http.StatusInternalServerError, "SEND_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusCreated, msg)
}

func (h *Handlers) MarkAsReadHandler(w http.ResponseWriter, r *http.Request) {
	userIDStr := platform.GetUserID(r)
	if userIDStr == "" {
		platform.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing user ID")
		return
	}

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_USER_ID", "Invalid user ID")
		return
	}

	conversationIDStr := r.PathValue("conversationId")
	conversationID, err := uuid.Parse(conversationIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_CONVERSATION_ID", "Invalid conversation ID")
		return
	}

	if err := h.service.MarkAsRead(r.Context(), userID, conversationID); err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "MARK_READ_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "read"})
}

// Cursor encoding/decoding
type Cursor struct {
	LastSeenAt time.Time
	LastMessageID uuid.UUID
}

func encodeCursor(c Cursor) string {
	return c.LastSeenAt.Format(time.RFC3339) + "|" + c.LastMessageID.String()
}

func decodeCursor(s string, c *Cursor) error {
	parts := splitString(s, "|")
	if len(parts) != 2 {
		return platform.ErrInvalidInput
	}

	ts, err := time.Parse(time.RFC3339, parts[0])
	if err != nil {
		return err
	}

	id, err := uuid.Parse(parts[1])
	if err != nil {
		return err
	}

	c.LastSeenAt = ts
	c.LastMessageID = id
	return nil
}

func splitString(s, sep string) []string {
	result := make([]string, 0)
	start := 0
	for i := 0; i <= len(s)-len(sep); i++ {
		if s[i:i+len(sep)] == sep {
			result = append(result, s[start:i])
			start = i + len(sep)
			i += len(sep) - 1
		}
	}
	result = append(result, s[start:])
	return result
}

func parseInt(s string) (int, error) {
	var result int
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, platform.ErrInvalidInput
		}
		result = result*10 + int(c-'0')
	}
	return result, nil
}

import "time"