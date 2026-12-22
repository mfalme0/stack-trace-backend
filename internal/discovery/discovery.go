package discovery

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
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

// DiscoveryProfile represents a profile in the discovery feed
type DiscoveryProfile struct {
	ID                   uuid.UUID
	UserID               uuid.UUID
	DisplayName          string
	Age                  int
	Bio                  *string
	RelationshipIntention *string
	CoarseLocationLabel  *string
	DistanceBand         *string
	Photos               []ProfilePhoto
	SharedInterestsCount int
	CompatibilityNotes   []string
}

type ProfilePhoto struct {
	ID        uuid.UUID
	ObjectKey string
	SortOrder int
}

// DiscoveryParams holds pagination and filter parameters
type DiscoveryParams struct {
	Cursor *Cursor
	Limit  int
}

type Cursor struct {
	LastSharedInterests int
	LastProfileID       uuid.UUID
}

// GetDiscoveryFeed returns a page of eligible profiles for the user
func (s *Service) GetDiscoveryFeed(ctx context.Context, userID uuid.UUID, params DiscoveryParams) ([]DiscoveryProfile, *Cursor, bool, error) {
	// Get user's discovery preferences
	prefs, err := s.getDiscoveryPreferences(ctx, userID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("get preferences: %w", err)
	}

	// Get user's profile for age/location
	userProfile, err := s.getUserProfile(ctx, userID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("get user profile: %w", err)
	}

	// Get blocked user IDs (both directions)
	blockedIDs, err := s.getBlockedUserIDs(ctx, userID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("get blocked: %w", err)
	}

	// Build the query
	query, args := s.buildDiscoveryQuery(userID, userProfile, prefs, blockedIDs, params)

	rows, err := s.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, false, fmt.Errorf("query discovery: %w", err)
	}
	defer rows.Close()

	var profiles []DiscoveryProfile
	var lastSharedInterests int
	var lastProfileID uuid.UUID

	for rows.Next() {
		var p DiscoveryProfile
		var photoObjectKey *string
		var photoSortOrder *int
		var distanceBand *string
		var sharedInterestsCount int

		err := rows.Scan(
			&p.ID, &p.UserID, &p.DisplayName, &p.Age, &p.Bio, &p.RelationshipIntention,
			&p.CoarseLocationLabel, &distanceBand,
			&photoObjectKey, &photoSortOrder,
			&sharedInterestsCount,
			&lastSharedInterests, &lastProfileID,
		)
		if err != nil {
			return nil, nil, false, fmt.Errorf("scan profile: %w", err)
		}

		if distanceBand != nil {
			p.DistanceBand = distanceBand
		}

		if photoObjectKey != nil {
			p.Photos = append(p.Photos, ProfilePhoto{
				ObjectKey: *photoObjectKey,
				SortOrder: *photoSortOrder,
			})
		}

		p.SharedInterestsCount = sharedInterestsCount
		profiles = append(profiles, p)
	}

	// Check if there are more results
	hasMore := len(profiles) >= params.Limit

	var nextCursor *Cursor
	if hasMore && len(profiles) > 0 {
		last := profiles[len(profiles)-1]
		nextCursor = &Cursor{
			LastSharedInterests: last.SharedInterestsCount,
			LastProfileID:       last.ID,
		}
		// Remove the last item since it's the cursor for next page
		profiles = profiles[:len(profiles)-1]
	}

	// Record impressions with feed session
	if len(profiles) > 0 {
		feedSessionID := uuid.New()
		if err := s.recordImpressions(ctx, userID, profiles, feedSessionID); err != nil {
			// Log but don't fail
			fmt.Printf("Failed to record impressions: %v\n", err)
		}
		_ = feedSessionID
	}

	return profiles, nextCursor, hasMore, nil
}

// GetProfileDetail returns a full profile by user ID
func (s *Service) GetProfileDetail(ctx context.Context, viewerID, targetUserID uuid.UUID) (*DiscoveryProfile, error) {
	// Check if target is blocked
	blocked, err := s.isBlocked(ctx, viewerID, targetUserID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, platform.ErrNotFound
	}

	// Check if viewer is blocked by target
	blockedByTarget, err := s.isBlocked(ctx, targetUserID, viewerID)
	if err != nil {
		return nil, err
	}
	if blockedByTarget {
		return nil, platform.ErrNotFound
	}

	// Check if target is verified and active
	status, err := s.getUserVerificationStatus(ctx, targetUserID)
	if err != nil {
		return nil, err
	}
	if status != "verified" {
		return nil, platform.ErrNotFound
	}

	// Check if target is suspended
	accountStatus, err := s.getUserAccountStatus(ctx, targetUserID)
	if err != nil {
		return nil, err
	}
	if accountStatus != "active" {
		return nil, platform.ErrNotFound
	}

	// Check if target is discoverable
	discoverable, err := s.isDiscoverable(ctx, targetUserID)
	if err != nil {
		return nil, err
	}
	if !discoverable {
		return nil, platform.ErrNotFound
	}

	// Get profile
	return s.getDiscoveryProfileByUserID(ctx, targetUserID, viewerID)
}

// RecordImpression records that a user viewed a profile
func (s *Service) RecordImpression(ctx context.Context, viewerID, viewedUserID uuid.UUID, feedSessionID uuid.UUID) error {
	query := `
		INSERT INTO discovery_impressions (viewer_user_id, viewed_user_id, feed_session_id)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
	`
	_, err := s.db.Pool.Exec(ctx, query, viewerID, viewedUserID, feedSessionID)
	return err
}

// Private helper methods

func (s *Service) getDiscoveryPreferences(ctx context.Context, userID uuid.UUID) (*DiscoveryPreferences, error) {
	query := `
		SELECT minimum_age, maximum_age, max_distance, relationship_intentions, location_mode
		FROM discovery_preferences WHERE user_id = $1
	`
	var prefs DiscoveryPreferences
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(
		&prefs.MinimumAge, &prefs.MaximumAge, &prefs.MaxDistance,
		&prefs.RelationshipIntentions, &prefs.LocationMode,
	)
	if err != nil {
		// Return defaults if not set
		return &DiscoveryPreferences{
			MinimumAge: 18, MaximumAge: 100, MaxDistance: intPtr(50), LocationMode: "approximate",
		}, nil
	}
	return &prefs, nil
}

type DiscoveryPreferences struct {
	MinimumAge            int
	MaximumAge            int
	MaxDistance           *int
	RelationshipIntentions []string
	LocationMode          string
}

func (s *Service) getUserProfile(ctx context.Context, userID uuid.UUID) (*UserProfile, error) {
	query := `
		SELECT p.display_name, p.date_of_birth, p.coarse_location_label, p.location,
		       u.verification_status
		FROM profiles p
		JOIN users u ON u.id = p.user_id
		WHERE p.user_id = $1
	`
	var profile UserProfile
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(
		&profile.DisplayName, &profile.DateOfBirth, &profile.CoarseLocationLabel,
		&profile.Location, &profile.VerificationStatus,
	)
	if err != nil {
		return nil, err
	}
	return &profile, nil
}

type UserProfile struct {
	DisplayName         string
	DateOfBirth         time.Time
	CoarseLocationLabel *string
	Location            *pgtype.Point
	VerificationStatus  string
}

func (s *Service) getBlockedUserIDs(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]bool, error) {
	query := `
		SELECT blocked_user_id FROM blocks WHERE blocker_user_id = $1
		UNION
		SELECT blocker_user_id FROM blocks WHERE blocked_user_id = $1
	`
	rows, err := s.db.Pool.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	blocked := make(map[uuid.UUID]bool)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		blocked[id] = true
	}
	return blocked, nil
}

func (s *Service) isBlocked(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM blocks WHERE blocker_user_id = $1 AND blocked_user_id = $2)`
	var exists bool
	err := s.db.Pool.QueryRow(ctx, query, blockerID, blockedID).Scan(&exists)
	return exists, err
}

func (s *Service) getUserVerificationStatus(ctx context.Context, userID uuid.UUID) (string, error) {
	query := `SELECT verification_status FROM users WHERE id = $1`
	var status string
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&status)
	return status, err
}

func (s *Service) getUserAccountStatus(ctx context.Context, userID uuid.UUID) (string, error) {
	query := `SELECT account_status FROM users WHERE id = $1`
	var status string
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&status)
	return status, err
}

func (s *Service) isDiscoverable(ctx context.Context, userID uuid.UUID) (bool, error) {
	query := `SELECT discoverable FROM profiles WHERE user_id = $1`
	var discoverable bool
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(&discoverable)
	if err != nil {
		return false, err
	}
	return discoverable, nil
}

func (s *Service) getDiscoveryProfileByUserID(ctx context.Context, targetUserID, viewerID uuid.UUID) (*DiscoveryProfile, error) {
	query := `
		SELECT p.id, p.user_id, p.display_name,
		       EXTRACT(YEAR FROM AGE(p.date_of_birth))::int as age,
		       p.bio, p.relationship_intention, p.coarse_location_label,
		       NULL as distance_band
		FROM profiles p
		WHERE p.user_id = $1
	`
	var p DiscoveryProfile
	err := s.db.Pool.QueryRow(ctx, query, targetUserID).Scan(
		&p.ID, &p.UserID, &p.DisplayName, &p.Age, &p.Bio, &p.RelationshipIntention,
		&p.CoarseLocationLabel, &p.DistanceBand,
	)
	if err != nil {
		return nil, err
	}

	// Get photos
	p.Photos, _ = s.getProfilePhotos(ctx, targetUserID)

	// Get shared interests count
	p.SharedInterestsCount, _ = s.getSharedInterestsCount(ctx, viewerID, targetUserID)

	// Get compatibility notes
	p.CompatibilityNotes = s.getCompatibilityNotes(ctx, viewerID, targetUserID)

	return &p, nil
}

func (s *Service) getProfilePhotos(ctx context.Context, userID uuid.UUID) ([]ProfilePhoto, error) {
	query := `
		SELECT id, object_key, sort_order
		FROM profile_photos
		WHERE profile_id = (SELECT id FROM profiles WHERE user_id = $1)
		AND moderation_status = 'approved'
		ORDER BY sort_order
	`
	rows, err := s.db.Pool.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var photos []ProfilePhoto
	for rows.Next() {
		var photo ProfilePhoto
		if err := rows.Scan(&photo.ID, &photo.ObjectKey, &photo.SortOrder); err != nil {
			return nil, err
		}
		photos = append(photos, photo)
	}
	return photos, nil
}

func (s *Service) getSharedInterestsCount(ctx context.Context, userID1, userID2 uuid.UUID) (int, error) {
	query := `
		SELECT COUNT(*) FROM user_interests ui1
		JOIN user_interests ui2 ON ui1.interest_id = ui2.interest_id
		WHERE ui1.user_id = $1 AND ui2.user_id = $2
	`
	var count int
	err := s.db.Pool.QueryRow(ctx, query, userID1, userID2).Scan(&count)
	return count, err
}

func (s *Service) getCompatibilityNotes(ctx context.Context, userID1, userID2 uuid.UUID) []string {
	var notes []string

	// Check shared interests
	count, _ := s.getSharedInterestsCount(ctx, userID1, userID2)
	if count > 0 {
		notes = append(notes, fmt.Sprintf("You share %d interest%s", count, pluralize(count)))
	}

	// Check communication preferences
	commNotes := s.getCommunicationCompatibility(ctx, userID1, userID2)
	notes = append(notes, commNotes...)

	// Check relationship intention compatibility
	intentionNotes := s.getRelationshipIntentionCompatibility(ctx, userID1, userID2)
	notes = append(notes, intentionNotes...)

	return notes
}

func (s *Service) getCommunicationCompatibility(ctx context.Context, userID1, userID2 uuid.UUID) []string {
	query := `
		SELECT cp1.directness, cp2.directness,
		       cp1.preferred_channels, cp2.preferred_channels
		FROM communication_preferences cp1
		JOIN communication_preferences cp2 ON TRUE
		WHERE cp1.user_id = $1 AND cp2.user_id = $2
	`
	var directness1, directness2 *string
	var channels1, channels2 []string
	err := s.db.Pool.QueryRow(ctx, query, userID1, userID2).Scan(
		&directness1, &directness2, &channels1, &channels2,
	)
	if err != nil {
		return nil
	}

	var notes []string
	if directness1 != nil && directness2 != nil && *directness1 == *directness2 {
		notes = append(notes, fmt.Sprintf("You both prefer %s communication", *directness1))
	}

	// Check shared channels
	sharedChannels := intersect(channels1, channels2)
	if len(sharedChannels) > 0 {
		notes = append(notes, fmt.Sprintf("You both use %s", sharedChannels[0]))
	}

	return notes
}

func (s *Service) getRelationshipIntentionCompatibility(ctx context.Context, userID1, userID2 uuid.UUID) []string {
	query := `
		SELECT p1.relationship_intention, p2.relationship_intention
		FROM profiles p1
		JOIN profiles p2 ON TRUE
		WHERE p1.user_id = $1 AND p2.user_id = $2
	`
	var intention1, intention2 *string
	err := s.db.Pool.QueryRow(ctx, query, userID1, userID2).Scan(&intention1, &intention2)
	if err != nil {
		return nil
	}

	var notes []string
	if intention1 != nil && intention2 != nil && *intention1 == *intention2 {
		notes = append(notes, fmt.Sprintf("You both want %s", *intention1))
	}
	return notes
}

func (s *Service) buildDiscoveryQuery(
	userID uuid.UUID,
	userProfile *UserProfile,
	prefs *DiscoveryPreferences,
	blockedIDs map[uuid.UUID]bool,
	params DiscoveryParams,
) (string, []interface{}) {
	// Build blocked IDs list for query
	blockedList := make([]uuid.UUID, 0, len(blockedIDs))
	for id := range blockedIDs {
		blockedList = append(blockedList, id)
	}

	// Calculate age bounds
	now := time.Now()
	minBirthDate := now.AddDate(-prefs.MaximumAge, 0, 0)
	maxBirthDate := now.AddDate(-prefs.MinimumAge, 0, 0)

	// Determine max distance in meters
	maxDistanceMeters := 50000 // default 50km
	if prefs.MaxDistance != nil {
		maxDistanceMeters = *prefs.MaxDistance * 1000
	}

	// Build query with CTEs
	// Order by shared_interests_count DESC, profile_id for stable pagination
	query := `
		WITH eligible_users AS (
			SELECT u.id, p.id as profile_id, p.user_id, p.display_name,
			       EXTRACT(YEAR FROM AGE(p.date_of_birth))::int as age,
			       p.bio, p.relationship_intention, p.coarse_location_label,
			       p.location,
			       CASE
			         WHEN p.location IS NOT NULL AND $1::geography IS NOT NULL THEN
			           CASE
			             WHEN ST_Distance(p.location, $1::geography) < 10000 THEN 'nearby'
			             WHEN ST_Distance(p.location, $1::geography) < 50000 THEN 'same_area'
			             WHEN ST_Distance(p.location, $1::geography) < 200000 THEN 'nearby_city'
			             WHEN ST_Distance(p.location, $1::geography) < 500000 THEN 'same_region'
			             ELSE 'far'
			           END
			         ELSE NULL
			       END as distance_band
			FROM users u
			JOIN profiles p ON p.user_id = u.id
			WHERE u.id != $2
			  AND u.verification_status = 'verified'
			  AND u.account_status = 'active'
			  AND p.discoverable = true
			  AND p.date_of_birth BETWEEN $3 AND $4
			  AND ($5 = 0 OR ST_Distance(p.location, $1::geography) <= $5)
		),
		filtered AS (
			SELECT eu.*, 
			       (SELECT COUNT(*) FROM user_interests ui1
			        JOIN user_interests ui2 ON ui1.interest_id = ui2.interest_id
			        WHERE ui1.user_id = eu.user_id AND ui2.user_id = $2) as shared_interests_count
			FROM eligible_users eu
			WHERE ($6 = 0 OR eu.user_id NOT IN (SELECT unnest($6::uuid[])))
		)
		SELECT f.profile_id, f.user_id, f.display_name, f.age, f.bio,
		       f.relationship_intention, f.coarse_location_label, f.distance_band,
		       pp.object_key, pp.sort_order,
		       f.shared_interests_count,
		       f.shared_interests_count, f.profile_id
		FROM filtered f
		LEFT JOIN profile_photos pp ON pp.profile_id = f.profile_id AND pp.moderation_status = 'approved'
		ORDER BY f.shared_interests_count DESC, f.profile_id
		LIMIT $7
	`

	args := []interface{}{
		userProfile.Location, // $1 - user location for distance calculation
		userID,               // $2 - current user ID
		minBirthDate,         // $3 - min birth date
		maxBirthDate,         // $4 - max birth date
		maxDistanceMeters,    // $5 - max distance in meters
		blockedList,          // $6 - blocked user IDs
		params.Limit + 1,     // $7 - limit + 1 for pagination
	}

	if params.Cursor != nil {
		// Add cursor condition before LIMIT
		query = `
			WITH eligible_users AS (
				SELECT u.id, p.id as profile_id, p.user_id, p.display_name,
				       EXTRACT(YEAR FROM AGE(p.date_of_birth))::int as age,
				       p.bio, p.relationship_intention, p.coarse_location_label,
				       p.location,
				       CASE
				         WHEN p.location IS NOT NULL AND $1::geography IS NOT NULL THEN
				           CASE
				             WHEN ST_Distance(p.location, $1::geography) < 10000 THEN 'nearby'
				             WHEN ST_Distance(p.location, $1::geography) < 50000 THEN 'same_area'
				             WHEN ST_Distance(p.location, $1::geography) < 200000 THEN 'nearby_city'
				             WHEN ST_Distance(p.location, $1::geography) < 500000 THEN 'same_region'
				             ELSE 'far'
				           END
				         ELSE NULL
				       END as distance_band
				FROM users u
				JOIN profiles p ON p.user_id = u.id
				WHERE u.id != $2
				  AND u.verification_status = 'verified'
				  AND u.account_status = 'active'
				  AND p.discoverable = true
				  AND p.date_of_birth BETWEEN $3 AND $4
				  AND ($5 = 0 OR ST_Distance(p.location, $1::geography) <= $5)
			),
			filtered AS (
				SELECT eu.*, 
				       (SELECT COUNT(*) FROM user_interests ui1
				        JOIN user_interests ui2 ON ui1.interest_id = ui2.interest_id
				        WHERE ui1.user_id = eu.user_id AND ui2.user_id = $2) as shared_interests_count
				FROM eligible_users eu
				WHERE ($6 = 0 OR eu.user_id NOT IN (SELECT unnest($6::uuid[])))
			)
			SELECT f.profile_id, f.user_id, f.display_name, f.age, f.bio,
			       f.relationship_intention, f.coarse_location_label, f.distance_band,
			       pp.object_key, pp.sort_order,
			       f.shared_interests_count,
			       f.shared_interests_count, f.profile_id
			FROM filtered f
			LEFT JOIN profile_photos pp ON pp.profile_id = f.profile_id AND pp.moderation_status = 'approved'
			WHERE (f.shared_interests_count, f.profile_id) < ($8, $9)
			ORDER BY f.shared_interests_count DESC, f.profile_id
			LIMIT $7
		`
		args = append(args, params.Cursor.LastSharedInterests, params.Cursor.LastProfileID)
	}

	return query, args
}

func (s *Service) recordImpressions(ctx context.Context, viewerID uuid.UUID, profiles []DiscoveryProfile, feedSessionID uuid.UUID) error {
	if len(profiles) == 0 {
		return nil
	}

	query := `
		INSERT INTO discovery_impressions (viewer_user_id, viewed_user_id, feed_session_id)
		SELECT $1, unnest($2::uuid[]), $3
		ON CONFLICT DO NOTHING
	`

	viewedIDs := make([]uuid.UUID, len(profiles))
	for i, p := range profiles {
		viewedIDs[i] = p.UserID
	}

	_, err := s.db.Pool.Exec(ctx, query, viewerID, viewedIDs, feedSessionID)
	return err
}

// Helper functions
func pluralize(count int) string {
	if count == 1 {
		return ""
	}
	return "s"
}

func intersect(a, b []string) []string {
	set := make(map[string]bool)
	for _, v := range a {
		set[v] = true
	}
	var result []string
	for _, v := range b {
		if set[v] {
			result = append(result, v)
		}
	}
	return result
}

func intPtr(i int) *int {
	return &i
}