package matches

import (
	"context"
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

func (h *Handlers) GetMatchesHandler(w http.ResponseWriter, r *http.Request) {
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

	matches, nextCursor, hasMore, err := h.service.GetMatches(r.Context(), userID, cursor, limit)
	if err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "MATCHES_FAILED", err.Error())
		return
	}

	var nextCursorStr *string
	if nextCursor != nil {
		encoded := encodeCursor(*nextCursor)
		nextCursorStr = &encoded
	}

	platform.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"matches":      matches,
		"next_cursor":  nextCursorStr,
		"has_more":     hasMore,
	})
}

func (h *Handlers) GetMatchHandler(w http.ResponseWriter, r *http.Request) {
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

	matchIDStr := r.PathValue("matchId")
	matchID, err := uuid.Parse(matchIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_MATCH_ID", "Invalid match ID")
		return
	}

	match, err := h.service.GetMatch(r.Context(), userID, matchID)
	if err != nil {
		if platform.IsNotFound(err) {
			platform.WriteError(w, r, http.StatusNotFound, "MATCH_NOT_FOUND", "Match not found")
			return
		}
		platform.WriteError(w, r, http.StatusInternalServerError, "MATCH_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, match)
}

func (h *Handlers) UnmatchHandler(w http.ResponseWriter, r *http.Request) {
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

	matchIDStr := r.PathValue("matchId")
	matchID, err := uuid.Parse(matchIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_MATCH_ID", "Invalid match ID")
		return
	}

	if err := h.service.Unmatch(r.Context(), userID, matchID); err != nil {
		if platform.IsForbidden(err) {
			platform.WriteError(w, r, http.StatusForbidden, "FORBIDDEN", "Not part of this match")
			return
		}
		if platform.IsNotFound(err) {
			platform.WriteError(w, r, http.StatusNotFound, "MATCH_NOT_FOUND", "Match not found")
			return
		}
		platform.WriteError(w, r, http.StatusInternalServerError, "UNMATCH_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "unmatched"})
}

// Cursor encoding/decoding
type Cursor struct {
	LastSeenAt time.Time
	LastMatchID uuid.UUID
}

func encodeCursor(c Cursor) string {
	return c.LastSeenAt.Format(time.RFC3339) + "|" + c.LastMatchID.String()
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
	c.LastMatchID = id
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