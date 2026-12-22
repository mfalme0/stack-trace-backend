package likes

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Service struct {
	db    *platform.DB
	redis *platform.RedisClient
}

func NewService(db *platform.DB, redis *platform.RedisClient) *Service {
	return &Service{
		db:    db,
		redis: redis,
	}
}

type Like struct {
	ID              uuid.UUID
	ActorUserID     uuid.UUID
	RecipientUserID uuid.UUID
	Type            string // "regular" or "super"
	CreatedAt       time.Time
}

type CreateLikeInput struct {
	ActorUserID     uuid.UUID
	RecipientUserID uuid.UUID
	Type            string
	IdempotencyKey  string
}

type IncomingLike struct {
	Like
	ActorProfile *DiscoveryProfile
}

type OutgoingLike struct {
	Like
	RecipientProfile *DiscoveryProfile
}

type DiscoveryProfile struct {
	ID                   uuid.UUID
	UserID               uuid.UUID
	DisplayName          string
	Age                  int
	Bio                  *string
	RelationshipIntention *string
	CoarseLocationLabel  *string
	Photos               []ProfilePhoto
	SharedInterestsCount int
}

type ProfilePhoto struct {
	ID        uuid.UUID
	ObjectKey string
	SortOrder int
}

// CreateLike creates a like (regular or super)
func (s *Service) CreateLike(ctx context.Context, input CreateLikeInput) (*Like, *MatchResult, error) {
	// Validate actor and recipient
	if input.ActorUserID == input.RecipientUserID {
		return nil, nil, platform.ErrInvalidInput
	}

	// Check if both users are active and verified
	if err := s.validateUsers(ctx, input.ActorUserID, input.RecipientUserID); err != nil {
		return nil, nil, err
	}

	// Check if blocked
	blocked, err := s.isBlocked(ctx, input.ActorUserID, input.RecipientUserID)
	if err != nil {
		return nil, nil, err
	}
	if blocked {
		return nil, nil, platform.ErrBlocked
	}

	// Check if already liked (idempotency)
	existing, err := s.getExistingLike(ctx, input.ActorUserID, input.RecipientUserID)
	if err != nil {
		return nil, nil, err
	}
	if existing != nil {
		return existing, nil, nil // Idempotent - return existing
	}

	// Check if recipient is eligible (discoverable, not suspended, etc.)
	eligible, err := s.isRecipientEligible(ctx, input.RecipientUserID)
	if err != nil {
		return nil, nil, err
	}
	if !eligible {
		return nil, nil, platform.ErrInvalidState
	}

	// For super likes, check wallet balance
	if input.Type == "super" {
		hasCredits, err := s.hasSuperLikeCredits(ctx, input.ActorUserID)
		if err != nil {
			return nil, nil, err
		}
		if !hasCredits {
			return nil, nil, platform.ErrInsufficientCredits
		}
	}

	// Create the like in a transaction
	var like *Like
	var matchResult *MatchResult

	err := s.db.RunInTx(ctx, func(tx pgx.Tx) error {
		// Insert like
		like, err = s.insertLikeTx(ctx, tx, input)
		if err != nil {
			return err
		}

		// Check for reciprocal like
		reciprocal, err := s.checkReciprocalLikeTx(ctx, tx, input.RecipientUserID, input.ActorUserID)
		if err != nil {
			return err
		}

		if reciprocal {
			// Create match
			matchResult, err = s.createMatchTx(ctx, tx, input.ActorUserID, input.RecipientUserID)
			if err != nil {
				return err
			}
		}

		// If super like, debit wallet
		if input.Type == "super" {
			if err := s.debitSuperLikeTx(ctx, tx, input.ActorUserID, like.ID); err != nil {
				return err
			}
		}

		// Publish outbox event
		if err := s.publishLikeEventTx(ctx, tx, like); err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		if platform.IsAlreadyExists(err) {
			// Race condition - fetch existing
			existing, _ := s.getExistingLike(ctx, input.ActorUserID, input.RecipientUserID)
			return existing, nil, nil
		}
		return nil, nil, err
	}

	return like, matchResult, nil
}

// CreatePass creates a pass
func (s *Service) CreatePass(ctx context.Context, actorUserID, recipientUserID uuid.UUID, idempotencyKey string) error {
	// Check if already passed
	existing, err := s.getExistingPass(ctx, actorUserID, recipientUserID)
	if err != nil {
		return err
	}
	if existing != nil {
		return nil // Idempotent
	}

	query := `
		INSERT INTO passes (actor_user_id, recipient_user_id)
		VALUES ($1, $2)
	`
	_, err = s.db.Pool.Exec(ctx, query, actorUserID, recipientUserID)
	return err
}

// GetIncomingLikes returns profiles that liked the user
func (s *Service) GetIncomingLikes(ctx context.Context, userID uuid.UUID, cursor *Cursor, limit int) ([]IncomingLike, *Cursor, bool, error) {
	query := `
		SELECT l.id, l.actor_user_id, l.recipient_user_id, l.type, l.created_at,
		       p.id, p.user_id, p.display_name,
		       EXTRACT(YEAR FROM AGE(p.date_of_birth))::int as age,
		       p.bio, p.relationship_intention, p.coarse_location_label,
		       pp.object_key, pp.sort_order
		FROM likes l
		JOIN profiles p ON p.user_id = l.actor_user_id
		LEFT JOIN profile_photos pp ON pp.profile_id = p.id AND pp.moderation_status = 'approved'
		WHERE l.recipient_user_id = $1
		ORDER BY l.created_at DESC
		LIMIT $2
	`

	rows, err := s.db.Pool.Query(ctx, query, userID, limit+1)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()

	var likes []IncomingLike
	var lastCursor *Cursor

	for rows.Next() {
		var like IncomingLike
		var photoObjectKey *string
		var photoSortOrder *int

		err := rows.Scan(
			&like.ID, &like.ActorUserID, &like.RecipientUserID, &like.Type, &like.CreatedAt,
			&like.ActorProfile.ID, &like.ActorProfile.UserID, &like.ActorProfile.DisplayName, &like.ActorProfile.Age,
			&like.ActorProfile.Bio, &like.ActorProfile.RelationshipIntention, &like.ActorProfile.CoarseLocationLabel,
			&photoObjectKey, &photoSortOrder,
		)
		if err != nil {
			return nil, nil, false, err
		}

		if photoObjectKey != nil {
			like.ActorProfile.Photos = append(like.ActorProfile.Photos, ProfilePhoto{
				ObjectKey: *photoObjectKey,
				SortOrder: *photoSortOrder,
			})
		}

		likes = append(likes, like)
	}

	hasMore := len(likes) > limit
	if hasMore {
		likes = likes[:limit]
		last := likes[len(likes)-1]
		lastCursor = &Cursor{
			LastSeenAt: last.CreatedAt,
			LastUserID: last.ActorUserID,
		}
	}

	return likes, lastCursor, hasMore, nil
}

// GetOutgoingLikes returns profiles the user liked
func (s *Service) GetOutgoingLikes(ctx context.Context, userID uuid.UUID, cursor *Cursor, limit int) ([]OutgoingLike, *Cursor, bool, error) {
	query := `
		SELECT l.id, l.actor_user_id, l.recipient_user_id, l.type, l.created_at,
		       p.id, p.user_id, p.display_name,
		       EXTRACT(YEAR FROM AGE(p.date_of_birth))::int as age,
		       p.bio, p.relationship_intention, p.coarse_location_label,
		       pp.object_key, pp.sort_order
		FROM likes l
		JOIN profiles p ON p.user_id = l.recipient_user_id
		LEFT JOIN profile_photos pp ON pp.profile_id = p.id AND pp.moderation_status = 'approved'
		WHERE l.actor_user_id = $1
		ORDER BY l.created_at DESC
		LIMIT $2
	`

	rows, err := s.db.Pool.Query(ctx, query, userID, limit+1)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()

	var likes []OutgoingLike
	var lastCursor *Cursor

	for rows.Next() {
		var like OutgoingLike
		var photoObjectKey *string
		var photoSortOrder *int

		err := rows.Scan(
			&like.ID, &like.ActorUserID, &like.RecipientUserID, &like.Type, &like.CreatedAt,
			&like.RecipientProfile.ID, &like.RecipientProfile.UserID, &like.RecipientProfile.DisplayName, &like.RecipientProfile.Age,
			&like.RecipientProfile.Bio, &like.RecipientProfile.RelationshipIntention, &like.RecipientProfile.CoarseLocationLabel,
			&photoObjectKey, &photoSortOrder,
		)
		if err != nil {
			return nil, nil, false, err
		}

		if photoObjectKey != nil {
			like.RecipientProfile.Photos = append(like.RecipientProfile.Photos, ProfilePhoto{
				ObjectKey: *photoObjectKey,
				SortOrder: *photoSortOrder,
			})
		}

		likes = append(likes, like)
	}

	hasMore := len(likes) > limit
	if hasMore {
		likes = likes[:limit]
		last := likes[len(likes)-1]
		lastCursor = &Cursor{
			LastSeenAt: last.CreatedAt,
			LastUserID: last.RecipientUserID,
		}
	}

	return likes, lastCursor, hasMore, nil
}

// Private methods

func (s *Service) validateUsers(ctx context.Context, actorID, recipientID uuid.UUID) error {
	query := `
		SELECT verification_status, account_status
		FROM users
		WHERE id IN ($1, $2)
	`
	rows, err := s.db.Pool.Query(ctx, query, actorID, recipientID)
	if err != nil {
		return err
	}
	defer rows.Close()

	found := 0
	for rows.Next() {
		var verificationStatus, accountStatus string
		if err := rows.Scan(&verificationStatus, &accountStatus); err != nil {
			return err
		}
		if verificationStatus != "verified" {
			return platform.ErrNotVerified
		}
		if accountStatus != "active" {
			return platform.ErrSuspended
		}
		found++
	}

	if found != 2 {
		return platform.ErrNotFound
	}
	return nil
}

func (s *Service) isBlocked(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM blocks WHERE blocker_user_id = $1 AND blocked_user_id = $2)`
	var exists bool
	err := s.db.Pool.QueryRow(ctx, query, blockerID, blockedID).Scan(&exists)
	return exists, err
}

func (s *Service) getExistingLike(ctx context.Context, actorID, recipientID uuid.UUID) (*Like, error) {
	query := `SELECT id, actor_user_id, recipient_user_id, type, created_at FROM likes WHERE actor_user_id = $1 AND recipient_user_id = $2`
	var like Like
	err := s.db.Pool.QueryRow(ctx, query, actorID, recipientID).Scan(&like.ID, &like.ActorUserID, &like.RecipientUserID, &like.Type, &like.CreatedAt)
	if err != nil {
		return nil, nil
	}
	return &like, nil
}

func (s *Service) getExistingPass(ctx context.Context, actorID, recipientID uuid.UUID) (*Pass, error) {
	query := `SELECT id, actor_user_id, recipient_user_id, created_at FROM passes WHERE actor_user_id = $1 AND recipient_user_id = $2`
	var pass Pass
	err := s.db.Pool.QueryRow(ctx, query, actorID, recipientID).Scan(&pass.ID, &pass.ActorUserID, &pass.RecipientUserID, &pass.CreatedAt)
	if err != nil {
		return nil, nil
	}
	return &pass, nil
}

func (s *Service) isRecipientEligible(ctx context.Context, recipientID uuid.UUID) (bool, error) {
	query := `
		SELECT u.verification_status, u.account_status, p.discoverable
		FROM users u
		JOIN profiles p ON p.user_id = u.id
		WHERE u.id = $1
	`
	var verificationStatus, accountStatus string
	var discoverable bool
	err := s.db.Pool.QueryRow(ctx, query, recipientID).Scan(&verificationStatus, &accountStatus, &discoverable)
	if err != nil {
		return false, err
	}
	return verificationStatus == "verified" && accountStatus == "active" && discoverable, nil
}

func (s *Service) hasSuperLikeCredits(ctx context.Context, userID uuid.UUID) (bool, error) {
	query := `SELECT cached_balance FROM superlike_wallets WHERE user_id = $1`
	var balance int
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&balance)
	if err != nil {
		// Wallet might not exist yet
		return false, nil
	}
	return balance > 0, nil
}

func (s *Service) insertLikeTx(ctx context.Context, tx pgx.Tx, input CreateLikeInput) (*Like, error) {
	query := `
		INSERT INTO likes (actor_user_id, recipient_user_id, type, idempotency_key)
		VALUES ($1, $2, $3, $4)
		RETURNING id, created_at
	`
	var like Like
	err := tx.QueryRow(ctx, query, input.ActorUserID, input.RecipientUserID, input.Type, input.IdempotencyKey).Scan(&like.ID, &like.CreatedAt)
	if err != nil {
		return nil, err
	}
	like.ActorUserID = input.ActorUserID
	like.RecipientUserID = input.RecipientUserID
	like.Type = input.Type
	return &like, nil
}

func (s *Service) checkReciprocalLikeTx(ctx context.Context, tx pgx.Tx, actorID, recipientID uuid.UUID) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM likes WHERE actor_user_id = $1 AND recipient_user_id = $2)`
	var exists bool
	err := tx.QueryRow(ctx, query, actorID, recipientID).Scan(&exists)
	return exists, err
}

type MatchResult struct {
	MatchID        uuid.UUID
	ConversationID uuid.UUID
	IsNewMatch     bool
}

func (s *Service) createMatchTx(ctx context.Context, tx pgx.Tx, userA, userB uuid.UUID) (*MatchResult, error) {
	// Ensure consistent ordering
	var user1, user2 uuid.UUID
	if userA.String() < userB.String() {
		user1, user2 = userA, userB
	} else {
		user1, user2 = userB, userA
	}

	// Insert match
	query := `
		INSERT INTO matches (user_a_id, user_b_id)
		VALUES ($1, $2)
		ON CONFLICT (user_a_id, user_b_id) DO UPDATE SET status = 'active'
		RETURNING id
	`
	var matchID uuid.UUID
	err := tx.QueryRow(ctx, query, user1, user2).Scan(&matchID)
	if err != nil {
		return nil, err
	}

	// Create conversation
	var conversationID uuid.UUID
	query = `
		INSERT INTO conversations (match_id)
		VALUES ($1)
		RETURNING id
	`
	err := tx.QueryRow(ctx, query, matchID).Scan(&conversationID)
	if err != nil {
		return nil, err
	}

	// Add conversation members
	query = `
		INSERT INTO conversation_members (conversation_id, user_id)
		VALUES ($1, $2), ($1, $3)
		ON CONFLICT DO NOTHING
	`
	_, err = tx.Exec(ctx, query, conversationID, userA, userB)
	if err != nil {
		return nil, err
	}

	return &MatchResult{
		MatchID:        matchID,
		ConversationID: conversationID,
		IsNewMatch:     true,
	}, nil
}

func (s *Service) debitSuperLikeTx(ctx context.Context, tx pgx.Tx, userID, likeID uuid.UUID) error {
	// Insert wallet transaction
	query := `
		INSERT INTO wallet_transactions (user_id, transaction_type, amount, reference_type, reference_id, idempotency_key)
		VALUES ($1, 'superlike_debit', -1, 'like', $2, $3)
	`
	idempotencyKey := fmt.Sprintf("superlike_debit_%s", likeID)
	_, err := tx.Exec(ctx, query, userID, likeID, idempotencyKey)
	if err != nil {
		return err
	}

	// Update cached balance
	query = `
		UPDATE superlike_wallets
		SET cached_balance = cached_balance - 1, updated_at = NOW()
		WHERE user_id = $1 AND cached_balance > 0
	`
	result, err := tx.Exec(ctx, query, userID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return platform.ErrInsufficientCredits
	}

	return nil
}

func (s *Service) publishLikeEventTx(ctx context.Context, tx pgx.Tx, like *Like) error {
	eventType := "like.created"
	if like.Type == "super" {
		eventType = "superlike.sent"
	}

	payload := map[string]interface{}{
		"like_id":            like.ID,
		"actor_user_id":      like.ActorUserID,
		"recipient_user_id":  like.RecipientUserID,
		"type":               like.Type,
	}

	payloadBytes, _ := json.Marshal(payload)

	query := `
		INSERT INTO outbox_events (aggregate_type, aggregate_id, event_type, payload, next_attempt_at)
		VALUES ('like', $1, $2, $3, NOW())
	`
	_, err := tx.Exec(ctx, query, like.ID, eventType, payloadBytes)
	return err
}

// Types

type Pass struct {
	ID              uuid.UUID
	ActorUserID     uuid.UUID
	RecipientUserID uuid.UUID
	CreatedAt       time.Time
}

type Cursor struct {
	LastSeenAt time.Time
	LastUserID uuid.UUID
}