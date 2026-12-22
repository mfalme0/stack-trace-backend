package payments

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/mfalme0/stack-trace-backend/internal/outbox"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
	"github.com/mfalme0/stack-trace-backend/internal/wallet"
)

type Service struct {
	db         *platform.DB
	redis      *platform.RedisClient
	wallet     *wallet.Service
	outbox     *outbox.Outbox
	config     *platform.PaymentConfig
	httpClient *http.Client
}

func NewService(db *platform.DB, redis *platform.RedisClient, wallet *wallet.Service, outbox *outbox.Outbox, config *platform.PaymentConfig) *Service {
	return &Service{
		db:         db,
		redis:      redis,
		wallet:     wallet,
		outbox:     outbox,
		config:     config,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

type SuperLikePack struct {
	SKU           string `json:"sku"`
	Credits       int    `json:"credits"`
	PriceMinor    int    `json:"price_minor"`
	Currency      string `json:"currency"`
	Platform      string `json:"platform"`
	DisplayName   string `json:"display_name"`
	Description   string `json:"description"`
}

type Purchase struct {
	ID               uuid.UUID  `json:"id"`
	UserID           uuid.UUID  `json:"user_id"`
	Provider         string     `json:"provider"`
	ProviderReference string    `json:"provider_reference"`
	ProductSKU       string     `json:"product_sku"`
	AmountMinor      int        `json:"amount_minor"`
	Currency         string     `json:"currency"`
	Status           string     `json:"status"`
	CreatedAt        time.Time  `json:"created_at"`
	ConfirmedAt      *time.Time `json:"confirmed_at,omitempty"`
}

type CreatePurchaseInput struct {
	UserID         uuid.UUID
	ProductSKU     string
	Platform       string
	ProviderToken  string
	IdempotencyKey string
}

type Cursor struct {
	LastSeenAt     time.Time
	LastPurchaseID uuid.UUID
}

// GetPacks returns available Super Like packs
func (s *Service) GetPacks(ctx context.Context, platformFilter string) ([]SuperLikePack, error) {
	// Server-defined SKU, credits, price, currency
	packs := []SuperLikePack{
		{
			SKU:         "superlikes_5",
			Credits:     5,
			PriceMinor:  49900,
			Currency:    "USD",
			Platform:    "all",
			DisplayName: "5 Super Likes",
			Description: "Great for getting noticed",
		},
		{
			SKU:         "superlikes_15",
			Credits:     15,
			PriceMinor:  129900,
			Currency:    "USD",
			Platform:    "all",
			DisplayName: "15 Super Likes",
			Description: "Save 13% - best value",
		},
		{
			SKU:         "superlikes_30",
			Credits:     30,
			PriceMinor:  249900,
			Currency:    "USD",
			Platform:    "all",
			DisplayName: "30 Super Likes",
			Description: "Save 17% - maximum impact",
		},
	}

	if platformFilter != "" {
		filtered := make([]SuperLikePack, 0)
		for _, p := range packs {
			if p.Platform == platformFilter || p.Platform == "all" {
				filtered = append(filtered, p)
			}
		}
		return filtered, nil
	}

	return packs, nil
}

// CreatePurchase initiates a purchase
func (s *Service) CreatePurchase(ctx context.Context, input CreatePurchaseInput) (*Purchase, error) {
	// Validate SKU
	packs, err := s.GetPacks(ctx, input.Platform)
	if err != nil {
		return nil, err
	}

	var selectedPack *SuperLikePack
	for _, p := range packs {
		if p.SKU == input.ProductSKU {
			selectedPack = &p
			break
		}
	}
	if selectedPack == nil {
		return nil, platform.ErrInvalidInput
	}

	// Check idempotency
	existing, err := s.getPurchaseByIdempotencyKey(ctx, input.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}

	// Create purchase record
	purchase := &Purchase{
		UserID:             input.UserID,
		Provider:           s.getProviderForPlatform(input.Platform),
		ProviderReference:  "",
		ProductSKU:         selectedPack.SKU,
		AmountMinor:        selectedPack.PriceMinor,
		Currency:           selectedPack.Currency,
		Status:             "pending",
		CreatedAt:          time.Now(),
	}

	query := `
		INSERT INTO purchases (user_id, provider, provider_reference, product_sku, amount_minor, currency, status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id
	`
	err = s.db.Pool.QueryRow(ctx, query,
		purchase.UserID, purchase.Provider, purchase.ProviderReference, purchase.ProductSKU,
		purchase.AmountMinor, purchase.Currency, purchase.Status, purchase.CreatedAt,
	).Scan(&purchase.ID)
	if err != nil {
		return nil, err
	}

	return purchase, nil
}

// ConfirmPurchase confirms a purchase and credits wallet
func (s *Service) ConfirmPurchase(ctx context.Context, provider, providerReference, productSKU string, amountMinor int, currency string, userID uuid.UUID, idempotencyKey string) (*Purchase, error) {
	// Check for duplicate provider reference
	existing, err := s.getPurchaseByProviderReference(ctx, provider, providerReference)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}

	// Validate SKU
	packs, err := s.GetPacks(ctx, "")
	if err != nil {
		return nil, err
	}

	var selectedPack *SuperLikePack
	for _, p := range packs {
		if p.SKU == productSKU {
			selectedPack = &p
			break
		}
	}
	if selectedPack == nil {
		return nil, platform.ErrInvalidInput
	}

	// Verify amount matches
	if selectedPack.PriceMinor != amountMinor || selectedPack.Currency != currency {
		return nil, platform.ErrInvalidInput
	}

	// Create purchase record
	purchase := &Purchase{
		UserID:             userID,
		Provider:           provider,
		ProviderReference:  providerReference,
		ProductSKU:         productSKU,
		AmountMinor:        amountMinor,
		Currency:           currency,
		Status:             "confirmed",
		CreatedAt:          time.Now(),
		ConfirmedAt:        &[]time.Time{time.Now()}[0],
	}

	query := `
		INSERT INTO purchases (user_id, provider, provider_reference, product_sku, amount_minor, currency, status, created_at, confirmed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id
	`
	err = s.db.Pool.QueryRow(ctx, query,
		purchase.UserID, purchase.Provider, purchase.ProviderReference, purchase.ProductSKU,
		purchase.AmountMinor, purchase.Currency, purchase.Status, purchase.CreatedAt, purchase.ConfirmedAt,
	).Scan(&purchase.ID)
	if err != nil {
		return nil, err
	}

	// Credit wallet
	if err := s.wallet.CreditWallet(ctx, userID, selectedPack.Credits, "purchase", purchase.ID, idempotencyKey); err != nil {
		return nil, fmt.Errorf("credit wallet: %w", err)
	}

	// Publish outbox event
	payload := map[string]interface{}{
		"purchase_id":    purchase.ID,
		"user_id":        userID,
		"product_sku":    productSKU,
		"credits":        selectedPack.Credits,
		"amount_minor":   amountMinor,
		"currency":       currency,
	}
	payloadBytes, _ := json.Marshal(payload)

	query = `
		INSERT INTO outbox_events (aggregate_type, aggregate_id, event_type, payload, next_attempt_at)
		VALUES ('purchase', $1, 'purchase.confirmed', $2, NOW())
	`
	_, err = s.db.Pool.Exec(ctx, query, purchase.ID, payloadBytes)

	return purchase, err
}

// GetPurchases returns user's purchase history
func (s *Service) GetPurchases(ctx context.Context, userID uuid.UUID, cursor *Cursor, limit int) ([]Purchase, *Cursor, bool, error) {
	query := `
		SELECT id, user_id, provider, provider_reference, product_sku, amount_minor, currency, status, created_at, confirmed_at
		FROM purchases
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`

	rows, err := s.db.Pool.Query(ctx, query, userID, limit+1)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()

	var purchases []Purchase
	var lastCursor *Cursor

	for rows.Next() {
		var p Purchase
		var confirmedAt *time.Time

		err := rows.Scan(
			&p.ID, &p.UserID, &p.Provider, &p.ProviderReference, &p.ProductSKU,
			&p.AmountMinor, &p.Currency, &p.Status, &p.CreatedAt, &confirmedAt,
		)
		if err != nil {
			return nil, nil, false, err
		}

		p.ConfirmedAt = confirmedAt
		purchases = append(purchases, p)
	}

	hasMore := len(purchases) > limit
	if hasMore {
		purchases = purchases[:limit]
		last := purchases[len(purchases)-1]
		lastCursor = &Cursor{
			LastSeenAt:     last.CreatedAt,
			LastPurchaseID: last.ID,
		}
	}

	return purchases, lastCursor, hasMore, nil
}

// HandleWebhook processes payment provider webhook
func (s *Service) HandleWebhook(ctx context.Context, provider, eventID string, payload json.RawMessage) error {
	// Check duplicate
	key := fmt.Sprintf("payment:webhook:%s:%s", provider, eventID)
	set, err := s.redis.Client.SetNX(ctx, key, "1", 24*time.Hour).Result()
	if err != nil {
		return err
	}
	if !set {
		return nil // Already processed
	}

	// Store webhook event
	query := `INSERT INTO payment_webhook_events (provider, provider_event_id, received_at, processing_status) VALUES ($1, $2, NOW(), 'processing')`
	_, err = s.db.Pool.Exec(ctx, query, provider, eventID)
	if err != nil {
		return err
	}

	// Process based on provider
	switch provider {
	case "stripe":
		return s.handleStripeWebhook(ctx, payload)
	case "mpesa":
		return s.handleMpesaWebhook(ctx, payload)
	case "google_play":
		return s.handleGooglePlayWebhook(ctx, payload)
	case "apple":
		return s.handleAppleWebhook(ctx, payload)
	default:
		return fmt.Errorf("unknown provider: %s", provider)
	}
}

func (s *Service) handleStripeWebhook(ctx context.Context, payload json.RawMessage) error {
	// TODO: Implement Stripe webhook handling
	return nil
}

func (s *Service) handleMpesaWebhook(ctx context.Context, payload json.RawMessage) error {
	// TODO: Implement M-Pesa webhook handling
	return nil
}

func (s *Service) handleGooglePlayWebhook(ctx context.Context, payload json.RawMessage) error {
	// TODO: Implement Google Play webhook handling
	return nil
}

func (s *Service) handleAppleWebhook(ctx context.Context, payload json.RawMessage) error {
	// TODO: Implement Apple webhook handling
	return nil
}

func (s *Service) getPurchaseByIdempotencyKey(ctx context.Context, idempotencyKey string) (*Purchase, error) {
	// Check wallet_transactions for idempotency
	query := `SELECT reference_id FROM wallet_transactions WHERE idempotency_key = $1 AND reference_type = 'purchase'`
	var refID uuid.UUID
	err := s.db.Pool.QueryRow(ctx, query, idempotencyKey).Scan(&refID)
	if err != nil {
		return nil, nil
	}
	return s.getPurchase(ctx, refID)
}

func (s *Service) getPurchaseByProviderReference(ctx context.Context, provider, providerReference string) (*Purchase, error) {
	query := `SELECT id FROM purchases WHERE provider = $1 AND provider_reference = $2`
	var id uuid.UUID
	err := s.db.Pool.QueryRow(ctx, query, provider, providerReference).Scan(&id)
	if err != nil {
		return nil, nil
	}
	return s.getPurchase(ctx, id)
}

func (s *Service) getPurchase(ctx context.Context, id uuid.UUID) (*Purchase, error) {
	query := `SELECT id, user_id, provider, provider_reference, product_sku, amount_minor, currency, status, created_at, confirmed_at FROM purchases WHERE id = $1`
	var p Purchase
	var confirmedAt *time.Time
	err := s.db.Pool.QueryRow(ctx, query, id).Scan(
		&p.ID, &p.UserID, &p.Provider, &p.ProviderReference, &p.ProductSKU,
		&p.AmountMinor, &p.Currency, &p.Status, &p.CreatedAt, &confirmedAt,
	)
	p.ConfirmedAt = confirmedAt
	return &p, err
}

func (s *Service) getProviderForPlatform(platform string) string {
	switch platform {
	case "ios":
		return "apple"
	case "android":
		return "google_play"
	case "web":
		return "stripe"
	default:
		return "stripe"
	}
}