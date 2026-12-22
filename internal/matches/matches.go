package matches

import (
	"context"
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

type Match struct {
	ID        uuid.UUID
	UserAID   uuid.UUID
	UserBID   uuid.UUID
	CreatedAt time.Time
	Status    string
	OtherUser *MatchUser
}

type MatchUser struct {
	ID                   uuid.UUID
	DisplayName          string
	Age                  int
	Photos               []ProfilePhoto
	RelationshipIntention *string
	CoarseLocationLabel  *string
}

type ProfilePhoto struct {
	ID        uuid.UUID
	ObjectKey string
	SortOrder int
}

type Cursor struct {
	LastSeenAt time.Time
	LastMatchID uuid.UUID
}

// GetMatches returns all matches for a user
func (s *Service) GetMatches(ctx context.Context, userID uuid.UUID, cursor *Cursor, limit int) ([]Match, *Cursor, bool, error) {
	query := `
		SELECT m.id, m.user_a_id, m.user_b_id, m.created_at, m.status,
		       p.id, p.user_id, p.display_name,
		       EXTRACT(YEAR FROM AGE(p.date_of_birth))::int as age,
		       p.relationship_intention, p.coarse_location_label,
		       pp.object_key, pp.sort_order
		FROM matches m
		JOIN profiles p ON p.user_id = CASE WHEN m.user_a_id = $1 THEN m.user_b_id ELSE m.user_a_id END
		LEFT JOIN profile_photos pp ON pp.profile_id = p.id AND pp.moderation_status = 'approved'
		WHERE (m.user_a_id = $1 OR m.user_b_id = $1)
		  AND m.status = 'active'
		ORDER BY m.created_at DESC
		LIMIT $2
	`

	rows, err := s.db.Pool.Query(ctx, query, userID, limit+1)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()

	var matches []Match
	var lastCursor *Cursor

	for rows.Next() {
		var match Match
		var photoObjectKey *string
		var photoSortOrder *int

		err := rows.Scan(
			&match.ID, &match.UserAID, &match.UserBID, &match.CreatedAt, &match.Status,
			&match.OtherUser.ID, &match.OtherUser.UserID, &match.OtherUser.DisplayName, &match.OtherUser.Age,
			&match.OtherUser.RelationshipIntention, &match.OtherUser.CoarseLocationLabel,
			&photoObjectKey, &photoSortOrder,
		)
		if err != nil {
			return nil, nil, false, err
		}

		if photoObjectKey != nil {
			match.OtherUser.Photos = append(match.OtherUser.Photos, ProfilePhoto{
				ObjectKey: *photoObjectKey,
				SortOrder: *photoSortOrder,
			})
		}

		matches = append(matches, match)
	}

	hasMore := len(matches) > limit
	if hasMore {
		matches = matches[:limit]
		last := matches[len(matches)-1]
		lastCursor = &Cursor{
			LastSeenAt: last.CreatedAt,
			LastMatchID: last.ID,
		}
	}

	return matches, lastCursor, hasMore, nil
}

// Unmatch removes a match
func (s *Service) Unmatch(ctx context.Context, userID, matchID uuid.UUID) error {
	// Verify user is part of this match
	query := `
		SELECT user_a_id, user_b_id FROM matches WHERE id = $1 AND status = 'active'
	`
	var userA, userB uuid.UUID
	err := s.db.Pool.QueryRow(ctx, query, matchID).Scan(&userA, &userB)
	if err != nil {
		return platform.ErrNotFound
	}

	if userA != userID && userB != userID {
		return platform.ErrForbidden
	}

	// Update match status
	query = `UPDATE matches SET status = 'unmatched' WHERE id = $1`
	_, err = s.db.Pool.Exec(ctx, query, matchID)
	if err != nil {
		return err
	}

	// Archive conversation
	query = `UPDATE conversations SET status = 'archived' WHERE match_id = $1`
	_, err = s.db.Pool.Exec(ctx, query, matchID)

	return err
}

// GetMatch returns a single match
func (s *Service) GetMatch(ctx context.Context, userID, matchID uuid.UUID) (*Match, error) {
	query := `
		SELECT m.id, m.user_a_id, m.user_b_id, m.created_at, m.status,
		       p.id, p.user_id, p.display_name,
		       EXTRACT(YEAR FROM AGE(p.date_of_birth))::int as age,
		       p.relationship_intention, p.coarse_location_label,
		       pp.object_key, pp.sort_order
		FROM matches m
		JOIN profiles p ON p.user_id = CASE WHEN m.user_a_id = $1 THEN m.user_b_id ELSE m.user_a_id END
		LEFT JOIN profile_photos pp ON pp.profile_id = p.id AND pp.moderation_status = 'approved'
		WHERE m.id = $2 AND (m.user_a_id = $1 OR m.user_b_id = $1)
	`
	var match Match
	var photoObjectKey *string
	var photoSortOrder *int

	err := s.db.Pool.QueryRow(ctx, query, userID, matchID).Scan(
		&match.ID, &match.UserAID, &match.UserBID, &match.CreatedAt, &match.Status,
		&match.OtherUser.ID, &match.OtherUser.UserID, &match.OtherUser.DisplayName, &match.OtherUser.Age,
		&match.OtherUser.RelationshipIntention, &match.OtherUser.CoarseLocationLabel,
		&photoObjectKey, &photoSortOrder,
	)
	if err != nil {
		return nil, platform.ErrNotFound
	}

	if photoObjectKey != nil {
		match.OtherUser.Photos = append(match.OtherUser.Photos, ProfilePhoto{
			ObjectKey: *photoObjectKey,
			SortOrder: *photoSortOrder,
		})
	}

	return &match, nil
}