package discovery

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

func (h *Handlers) GetFeedHandler(w http.ResponseWriter, r *http.Request) {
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

	// Parse pagination params
	cursorStr := r.URL.Query().Get("cursor")
	limit := 20
	if l := r.URL.Query().Get("limit"); l != "" {
		if parsed, err := parseInt(l); err == nil && parsed > 0 && parsed <= 50 {
			limit = parsed
		}
	}

	var cursor *Cursor
	if cursorStr != "" {
		// Decode cursor (format: timestamp|user_id)
		var decoded Cursor
		if err := decodeCursor(cursorStr, &decoded); err == nil {
			cursor = &decoded
		}
	}

	profiles, nextCursor, hasMore, err := h.service.GetDiscoveryFeed(r.Context(), userID, DiscoveryParams{
		Cursor: cursor,
		Limit:  limit,
	})
	if err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "DISCOVERY_FAILED", err.Error())
		return
	}

	// Generate next cursor string
	var nextCursorStr *string
	if nextCursor != nil {
		encoded := encodeCursor(*nextCursor)
		nextCursorStr = &encoded
	}

	response := map[string]interface{}{
		"profiles":     profiles,
		"next_cursor":  nextCursorStr,
		"has_more":     hasMore,
	}

	platform.WriteJSON(w, http.StatusOK, response)
}

func (h *Handlers) GetProfileHandler(w http.ResponseWriter, r *http.Request) {
	viewerIDStr := platform.GetUserID(r)
	if viewerIDStr == "" {
		platform.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing user ID")
		return
	}

	viewerID, err := uuid.Parse(viewerIDStr)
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

	profile, err := h.service.GetProfileDetail(r.Context(), viewerID, targetUserID)
	if err != nil {
		if platform.IsNotFound(err) {
			platform.WriteError(w, r, http.StatusNotFound, "PROFILE_NOT_FOUND", "Profile not found")
			return
		}
		platform.WriteError(w, r, http.StatusInternalServerError, "PROFILE_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, profile)
}

func (h *Handlers) RecordImpressionHandler(w http.ResponseWriter, r *http.Request) {
	viewerIDStr := platform.GetUserID(r)
	if viewerIDStr == "" {
		platform.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing user ID")
		return
	}

	viewerID, err := uuid.Parse(viewerIDStr)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_USER_ID", "Invalid user ID")
		return
	}

	var req struct {
		ProfileID      string `json:"profile_id"`
		FeedSessionID  string `json:"feed_session_id"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	viewedUserID, err := uuid.Parse(req.ProfileID)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_PROFILE_ID", "Invalid profile ID")
		return
	}

	feedSessionID, err := uuid.Parse(req.FeedSessionID)
	if err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_SESSION_ID", "Invalid feed session ID")
		return
	}

	if err := h.service.RecordImpression(r.Context(), viewerID, viewedUserID, feedSessionID); err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "IMPRESSION_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "recorded"})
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
	// Simple format: timestamp|user_id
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