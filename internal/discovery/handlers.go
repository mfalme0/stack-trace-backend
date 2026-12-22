package discovery

import (
	"encoding/json"
	"net/http"
	"strconv"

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
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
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
		// Decode cursor (format: profile_id|shared_interests)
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
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	// Generate next cursor string
	var nextCursorStr *string
	if nextCursor != nil {
		encoded := encodeCursor(*nextCursor)
		nextCursorStr = &encoded
	}

	response := map[string]interface{}{
		"profiles":    profiles,
		"next_cursor": nextCursorStr,
		"has_more":    hasMore,
	}

	platform.WriteJSON(w, http.StatusOK, response)
}

func (h *Handlers) GetProfileHandler(w http.ResponseWriter, r *http.Request) {
	viewerID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	targetUserIDStr := r.PathValue("profileId")
	targetUserID, err := uuid.Parse(targetUserIDStr)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("reason", "invalid profile ID"))
		return
	}

	profile, err := h.service.GetProfileDetail(r.Context(), viewerID, targetUserID)
	if err != nil {
		if platform.IsNotFound(err) {
			platform.WriteError(w, r, platform.ErrNotFound)
			return
		}
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteJSON(w, http.StatusOK, profile)
}

func (h *Handlers) RecordImpressionHandler(w http.ResponseWriter, r *http.Request) {
	viewerID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	var req struct {
		ProfileID     string `json:"profile_id"`
		FeedSessionID string `json:"feed_session_id"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("reason", "invalid request body"))
		return
	}

	viewedUserID, err := uuid.Parse(req.ProfileID)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("reason", "invalid profile ID"))
		return
	}

	feedSessionID, err := uuid.Parse(req.FeedSessionID)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInvalidInput.WithDetail("reason", "invalid feed session ID"))
		return
	}

	if err := h.service.RecordImpression(r.Context(), viewerID, viewedUserID, feedSessionID); err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "recorded"})
}

// Cursor encoding/decoding
// Note: Using the same Cursor type from discovery.go

func encodeCursor(c Cursor) string {
	return c.LastProfileID.String() + "|" + strconv.Itoa(c.LastSharedInterests)
}

func decodeCursor(s string, c *Cursor) error {
	// Simple format: profile_id|shared_interests_count
	parts := splitString(s, "|")
	if len(parts) != 2 {
		return platform.ErrInvalidInput
	}

	id, err := uuid.Parse(parts[0])
	if err != nil {
		return err
	}

	sharedInterests, err := parseInt(parts[1])
	if err != nil {
		return err
	}

	c.LastProfileID = id
	c.LastSharedInterests = sharedInterests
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