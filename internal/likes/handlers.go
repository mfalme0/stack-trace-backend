package likes

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Handlers struct {
	service *Service
}

func NewHandlers(service *Service) *Handlers {
	return &Handlers{service: service}
}

func (h *Handlers) CreateLikeHandler(w http.ResponseWriter, r *http.Request) {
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

	targetUserIDStr := r.PathValue("profileId")
	targetUserID, err := uuid.Parse(targetUserIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_PROFILE_ID", "Invalid profile ID")
		return
	}

	var req struct {
		Type            string `json:"type"` // "regular" or "super"
		IdempotencyKey  string `json:"idempotency_key"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	if req.Type == "" {
		req.Type = "regular"
	}
	if req.Type != "regular" && req.Type != "super" {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_TYPE", "Type must be 'regular' or 'super'")
		return
	}

	if req.IdempotencyKey == "" {
		platform.WriteError(w, r, http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED", "Idempotency key is required")
		return
	}

	like, matchResult, err := h.service.CreateLike(r.Context(), CreateLikeInput{
		ActorUserID:     userID,
		RecipientUserID: targetUserID,
		Type:            req.Type,
		IdempotencyKey:  req.IdempotencyKey,
	})
	if err != nil {
		if platform.IsBlocked(err) {
			platform.WriteError(w, r, http.StatusForbidden, "BLOCKED", "Cannot like this user")
			return
		}
		if platform.IsNotVerified(err) {
			platform.WriteError(w, r, http.StatusForbidden, "VERIFICATION_REQUIRED", "Complete verification to like")
			return
		}
		if platform.IsInsufficientCredits(err) {
			platform.WriteError(w, r, http.StatusPaymentRequired, "INSUFFICIENT_CREDITS", "Not enough Super Like credits")
			return
		}
		if platform.IsInvalidState(err) {
			platform.WriteError(w, r, http.StatusConflict, "INELIGIBLE", "User is not eligible to receive likes")
			return
		}
		platform.WriteError(w, r, http.StatusInternalServerError, "LIKE_FAILED", err.Error())
		return
	}

	response := map[string]interface{}{
		"like_id":  like.ID,
		"type":     like.Type,
		"matched":  matchResult != nil,
	}

	if matchResult != nil {
		response["match_id"] = matchResult.MatchID
		response["conversation_id"] = matchResult.ConversationID
	}

	platform.WriteJSON(w, http.StatusCreated, response)
}

func (h *Handlers) CreatePassHandler(w http.ResponseWriter, r *http.Request) {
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

	targetUserIDStr := r.PathValue("profileId")
	targetUserID, err := uuid.Parse(targetUserIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_PROFILE_ID", "Invalid profile ID")
		return
	}

	var req struct {
		IdempotencyKey string `json:"idempotency_key"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	if req.IdempotencyKey == "" {
		platform.WriteError(w, r, http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED", "Idempotency key is required")
		return
	}

	if err := h.service.CreatePass(r.Context(), userID, targetUserID, req.IdempotencyKey); err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "PASS_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "passed"})
}

func (h *Handlers) GetIncomingLikesHandler(w http.ResponseWriter, r *http.Request) {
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

	likes, nextCursor, hasMore, err := h.service.GetIncomingLikes(r.Context(), userID, cursor, limit)
	if err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "INCOMING_LIKES_FAILED", err.Error())
		return
	}

	var nextCursorStr *string
	if nextCursor != nil {
		encoded := encodeCursor(*nextCursor)
		nextCursorStr = &encoded
	}

	platform.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"likes":        likes,
		"next_cursor":  nextCursorStr,
		"has_more":     hasMore,
	})
}

func (h *Handlers) GetOutgoingLikesHandler(w http.ResponseWriter, r *http.Request) {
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

	likes, nextCursor, hasMore, err := h.service.GetOutgoingLikes(r.Context(), userID, cursor, limit)
	if err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "OUTGOING_LIKES_FAILED", err.Error())
		return
	}

	var nextCursorStr *string
	if nextCursor != nil {
		encoded := encodeCursor(*nextCursor)
		nextCursorStr = &encoded
	}

	platform.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"likes":        likes,
		"next_cursor":  nextCursorStr,
		"has_more":     hasMore,
	})
}

// Cursor encoding/decoding
type Cursor struct {
	LastSeenAt time.Time
	LastUserID uuid.UUID
}

func encodeCursor(c Cursor) string {
	return c.LastSeenAt.Format(time.RFC3339) + "|" + c.LastUserID.String()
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
	c.LastUserID = id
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