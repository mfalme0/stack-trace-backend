package payments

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

func (h *Handlers) GetPacksHandler(w http.ResponseWriter, r *http.Request) {
	userIDStr := platform.GetUserID(r)
	if userIDStr == "" {
		platform.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing user ID")
		return
	}

	platformParam := r.URL.Query().Get("platform")

	packs, err := h.service.GetPacks(r.Context(), platformParam)
	if err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "PACKS_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"packs": packs,
	})
}

func (h *Handlers) CreatePurchaseHandler(w http.ResponseWriter, r *http.Request) {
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

	var req struct {
		ProductSKU     string `json:"product_sku"`
		Platform       string `json:"platform"`
		ProviderToken  string `json:"provider_token"`
		IdempotencyKey string `json:"idempotency_key"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	if req.ProductSKU == "" || req.Platform == "" || req.IdempotencyKey == "" {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Product SKU, platform, and idempotency key are required")
		return
	}

	purchase, err := h.service.CreatePurchase(r.Context(), CreatePurchaseInput{
		UserID:         userID,
		ProductSKU:     req.ProductSKU,
		Platform:       req.Platform,
		ProviderToken:  req.ProviderToken,
		IdempotencyKey: req.IdempotencyKey,
	})
	if err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "PURCHASE_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusCreated, purchase)
}

func (h *Handlers) GetPurchasesHandler(w http.ResponseWriter, r *http.Request) {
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

	purchases, nextCursor, hasMore, err := h.service.GetPurchases(r.Context(), userID, cursor, limit)
	if err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "PURCHASES_FAILED", err.Error())
		return
	}

	var nextCursorStr *string
	if nextCursor != nil {
		encoded := encodeCursor(*nextCursor)
		nextCursorStr = &encoded
	}

	platform.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"purchases":    purchases,
		"next_cursor":  nextCursorStr,
		"has_more":     hasMore,
	})
}

func (h *Handlers) WebhookHandler(w http.ResponseWriter, r *http.Request) {
	provider := r.PathValue("provider")

	var req struct {
		EventID string          `json:"event_id"`
		Payload json.RawMessage `json:"payload"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	if req.EventID == "" {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Event ID is required")
		return
	}

	if err := h.service.HandleWebhook(r.Context(), provider, req.EventID, req.Payload); err != nil {
		// Log error but return 200 to prevent retries
		platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "received"})
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "processed"})
}

// Cursor encoding/decoding
type Cursor struct {
	LastSeenAt time.Time
	LastPurchaseID uuid.UUID
}

func encodeCursor(c Cursor) string {
	return c.LastSeenAt.Format(time.RFC3339) + "|" + c.LastPurchaseID.String()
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
	c.LastPurchaseID = id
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