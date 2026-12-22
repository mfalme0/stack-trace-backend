package likes

import (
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
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	targetUserIDStr := r.PathValue("profileId")
	targetUserID, err := uuid.Parse(targetUserIDStr)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("field", "profileId"))
		return
	}

	var req struct {
		Type            string `json:"type"` // "regular" or "super"
		IdempotencyKey  string `json:"idempotency_key"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithError(err))
		return
	}

	if req.Type == "" {
		req.Type = "regular"
	}
	if req.Type != "regular" && req.Type != "super" {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("field", "type"))
		return
	}

	if req.IdempotencyKey == "" {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("field", "idempotency_key"))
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
			platform.WriteError(w, r, platform.ErrBlocked)
			return
		}
		if platform.IsNotVerified(err) || platform.IsVerificationRequired(err) {
			platform.WriteError(w, r, platform.ErrVerificationRequired)
			return
		}
		if platform.IsInsufficientCredits(err) {
			platform.WriteError(w, r, platform.ErrInsufficientCredits)
			return
		}
		if platform.IsInvalidState(err) {
			platform.WriteError(w, r, platform.ErrInvalidState)
			return
		}
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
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

	platform.WriteCreated(w, r, response)
}

func (h *Handlers) CreatePassHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	targetUserIDStr := r.PathValue("profileId")
	targetUserID, err := uuid.Parse(targetUserIDStr)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("field", "profileId"))
		return
	}

	var req struct {
		IdempotencyKey string `json:"idempotency_key"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithError(err))
		return
	}

	if req.IdempotencyKey == "" {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("field", "idempotency_key"))
		return
	}

	if err := h.service.CreatePass(r.Context(), userID, targetUserID, req.IdempotencyKey); err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteOK(w, r, map[string]string{"status": "passed"})
}

func (h *Handlers) GetIncomingLikesHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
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
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	var nextCursorStr *string
	if nextCursor != nil {
		encoded := encodeCursor(*nextCursor)
		nextCursorStr = &encoded
	}

	platform.WriteOK(w, r, map[string]interface{}{
		"likes":        likes,
		"next_cursor":  nextCursorStr,
		"has_more":     hasMore,
	})
}

func (h *Handlers) GetOutgoingLikesHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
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
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	var nextCursorStr *string
	if nextCursor != nil {
		encoded := encodeCursor(*nextCursor)
		nextCursorStr = &encoded
	}

	platform.WriteOK(w, r, map[string]interface{}{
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