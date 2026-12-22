package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mfalme0/stack-trace-backend/internal/outbox"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Service struct {
	pool        *pgxpool.Pool
	config      *platform.Config
	redis       *platform.Redis
	outbox      *outbox.Outbox
	accessTTL   time.Duration
	refreshTTL  time.Duration
}

type TokenPair struct {
	AccessToken  string
	RefreshToken string
	AccessExp    int64
	RefreshExp   int64
}

type Claims struct {
	UserID    platform.UUID `json:"sub"`
	SessionID platform.UUID `json:"sid"`
	DeviceID  string        `json:"did,omitempty"`
	Verified  bool          `json:"verified"`
	jwt.RegisteredClaims
}

type RefreshClaims struct {
	UserID    platform.UUID `json:"sub"`
	SessionID platform.UUID `json:"sid"`
	DeviceID  string        `json:"did,omitempty"`
	jwt.RegisteredClaims
}

func NewService(pool *pgxpool.Pool, redis *platform.Redis, outbox *outbox.Outbox, config *platform.Config) *Service {
	return &Service{
		pool:        pool,
		config:      config,
		redis:       redis,
		outbox:      outbox,
		accessTTL:   config.Auth.AccessTokenTTL,
		refreshTTL:  config.Auth.RefreshTokenTTL,
	}
}

func (s *Service) GenerateTokenPair(ctx context.Context, userID platform.UUID, sessionID platform.UUID, deviceID string, verified bool) (*TokenPair, error) {
	now := time.Now().UTC()
	accessExp := now.Add(s.accessTTL)
	refreshExp := now.Add(s.refreshTTL)

	accessClaims := Claims{
		UserID:    userID,
		SessionID: sessionID,
		DeviceID:  deviceID,
		Verified:  verified,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.New().String(),
			Subject:   userID.String(),
			Issuer:    s.config.Auth.Issuer,
			Audience:  jwt.ClaimStrings{s.config.Auth.Audience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(accessExp),
		},
	}

	accessToken := jwt.NewWithClaims(jwt.SigningMethodHS256, accessClaims)
	accessTokenString, err := accessToken.SignedString([]byte(s.config.Auth.AccessTokenSecret))
	if err != nil {
		return nil, fmt.Errorf("sign access token: %w", err)
	}

	refreshTokenBytes := make([]byte, 32)
	if _, err := rand.Read(refreshTokenBytes); err != nil {
		return nil, fmt.Errorf("generate refresh token: %w", err)
	}
	refreshToken := hex.EncodeToString(refreshTokenBytes)

	refreshHash := hashToken(refreshToken)

	refreshClaims := RefreshClaims{
		UserID:    userID,
		SessionID: sessionID,
		DeviceID:  deviceID,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.New().String(),
			Subject:   userID.String(),
			Issuer:    s.config.Auth.Issuer,
			Audience:  jwt.ClaimStrings{s.config.Auth.Audience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(refreshExp),
		},
	}

	refreshTokenJWT := jwt.NewWithClaims(jwt.SigningMethodHS256, refreshClaims)
	refreshTokenString, err := refreshTokenJWT.SignedString([]byte(s.config.Auth.RefreshTokenSecret))
	if err != nil {
		return nil, fmt.Errorf("sign refresh token: %w", err)
	}

	err = s.storeRefreshToken(ctx, sessionID, refreshHash, refreshExp)
	if err != nil {
		return nil, fmt.Errorf("store refresh token: %w", err)
	}

	return &TokenPair{
		AccessToken:  accessTokenString,
		RefreshToken: refreshTokenString,
		AccessExp:    accessExp.Unix(),
		RefreshExp:   refreshExp.Unix(),
	}, nil
}

func (s *Service) ValidateAccessToken(tokenString string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(s.config.Auth.AccessTokenSecret), nil
	}, jwt.WithIssuer(s.config.Auth.Issuer), jwt.WithAudience(s.config.Auth.Audience))

	if err != nil {
		return nil, fmt.Errorf("parse access token: %w", err)
	}

	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, errors.New("invalid access token")
	}

	return claims, nil
}

func (s *Service) ValidateRefreshToken(ctx context.Context, tokenString string) (*RefreshClaims, platform.UUID, error) {
	token, err := jwt.ParseWithClaims(tokenString, &RefreshClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(s.config.Auth.RefreshTokenSecret), nil
	}, jwt.WithIssuer(s.config.Auth.Issuer), jwt.WithAudience(s.config.Auth.Audience))

	if err != nil {
		return nil, platform.UUID{}, fmt.Errorf("parse refresh token: %w", err)
	}

	claims, ok := token.Claims.(*RefreshClaims)
	if !ok || !token.Valid {
		return nil, platform.UUID{}, errors.New("invalid refresh token")
	}

	refreshHash := hashToken(tokenString)

	storedHash, err := s.getRefreshTokenHash(ctx, claims.SessionID)
	if err != nil {
		return nil, platform.UUID{}, fmt.Errorf("get stored refresh token: %w", err)
	}

	if storedHash != refreshHash {
		await s.revokeAllUserSessions(ctx, claims.UserID)
		return nil, platform.UUID{}, errors.New("refresh token mismatch - possible token reuse")
	}

	return claims, claims.SessionID, nil
}

func (s *Service) RotateRefreshToken(ctx context.Context, sessionID platform.UUID) (string, error) {
	refreshTokenBytes := make([]byte, 32)
	if _, err := rand.Read(refreshTokenBytes); err != nil {
		return "", fmt.Errorf("generate refresh token: %w", err)
	}
	refreshToken := hex.EncodeToString(refreshTokenBytes)
	refreshHash := hashToken(refreshToken)

	refreshExp := time.Now().UTC().Add(s.refreshTTL)

	err := s.updateRefreshToken(ctx, sessionID, refreshHash, refreshExp)
	if err != nil {
		return "", fmt.Errorf("update refresh token: %w", err)
	}

	refreshClaims := RefreshClaims{
		UserID:    platform.UUID{}, // Will be filled from session
		SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.New().String(),
			Issuer:    s.config.Auth.Issuer,
			Audience:  jwt.ClaimStrings{s.config.Auth.Audience},
			IssuedAt:  jwt.NewNumericDate(time.Now().UTC()),
			ExpiresAt: jwt.NewNumericDate(refreshExp),
		},
	}

	refreshTokenJWT := jwt.NewWithClaims(jwt.SigningMethodHS256, refreshClaims)
	refreshTokenString, err := refreshTokenJWT.SignedString([]byte(s.config.Auth.RefreshTokenSecret))
	if err != nil {
		return "", fmt.Errorf("sign refresh token: %w", err)
	}

	return refreshTokenString, nil
}

func (s *Service) RevokeSession(ctx context.Context, sessionID platform.UUID) error {
	query := `UPDATE user_sessions SET revoked_at = NOW() WHERE id = $1`
	_, err := s.pool.Exec(ctx, query, sessionID)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}

	err = s.deleteRefreshToken(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("delete refresh token: %w", err)
	}

	return nil
}

func (s *Service) RevokeAllUserSessions(ctx context.Context, userID platform.UUID) error {
	query := `UPDATE user_sessions SET revoked_at = NOW() WHERE user_id = $1 AND revoked_at IS NULL`
	_, err := s.pool.Exec(ctx, query, userID)
	if err != nil {
		return fmt.Errorf("revoke all sessions: %w", err)
	}

	pattern := fmt.Sprintf("refresh_token:%s:*", userID.String())
	keys, err := s.redis.Client.Keys(ctx, pattern).Result()
	if err != nil {
		return fmt.Errorf("get redis keys: %w", err)
	}
	if len(keys) > 0 {
		if err := s.redis.Client.Del(ctx, keys...).Err(); err != nil {
			return fmt.Errorf("delete redis keys: %w", err)
		}
	}

	return nil
}

func (s *Service) CreateSession(ctx context.Context, userID platform.UUID, deviceID string, deviceInfo *platform.DeviceInfo) (platform.UUID, error) {
	sessionID := platform.NewUUID()
	deviceIDHash := hashString(deviceID)
	expiresAt := time.Now().UTC().Add(s.refreshTTL)

	query := `
		INSERT INTO user_sessions (id, user_id, device_id_hash, expires_at, created_at)
		VALUES ($1, $2, $3, $4, NOW())
	`
	_, err := s.pool.Exec(ctx, query, sessionID, userID, deviceIDHash, expiresAt)
	if err != nil {
		return platform.UUID{}, fmt.Errorf("create session: %w", err)
	}

	return sessionID, nil
}

func (s *Service) GetSession(ctx context.Context, sessionID platform.UUID) (*Session, error) {
	query := `
		SELECT id, user_id, device_id_hash, created_at, expires_at, revoked_at, last_seen_at
		FROM user_sessions
		WHERE id = $1
	`
	var session Session
	err := s.pool.QueryRow(ctx, query, sessionID).Scan(
		&session.ID, &session.UserID, &session.DeviceIDHash,
		&session.CreatedAt, &session.ExpiresAt, &session.RevokedAt, &session.LastSeenAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, platform.ErrNotFound
		}
		return nil, fmt.Errorf("get session: %w", err)
	}
	return &session, nil
}

func (s *Service) UpdateSessionLastSeen(ctx context.Context, sessionID platform.UUID) error {
	query := `UPDATE user_sessions SET last_seen_at = NOW() WHERE id = $1`
	_, err := s.pool.Exec(ctx, query, sessionID)
	return err
}

func (s *Service) storeRefreshToken(ctx context.Context, sessionID platform.UUID, hash string, expiresAt time.Time) error {
	key := fmt.Sprintf("refresh_token:%s", sessionID.String())
	return s.redis.Set(ctx, key, hash, time.Until(expiresAt))
}

func (s *Service) getRefreshTokenHash(ctx context.Context, sessionID platform.UUID) (string, error) {
	key := fmt.Sprintf("refresh_token:%s", sessionID.String())
	return s.redis.Get(ctx, key)
}

func (s *Service) updateRefreshToken(ctx context.Context, sessionID platform.UUID, hash string, expiresAt time.Time) error {
	key := fmt.Sprintf("refresh_token:%s", sessionID.String())
	return s.redis.Set(ctx, key, hash, time.Until(expiresAt))
}

func (s *Service) deleteRefreshToken(ctx context.Context, sessionID platform.UUID) error {
	key := fmt.Sprintf("refresh_token:%s", sessionID.String())
	return s.redis.Del(ctx, key)
}

func hashToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func hashString(s string) string {
	hash := sha256.Sum256([]byte(s))
	return hex.EncodeToString(hash[:])
}

type Session struct {
	ID             platform.UUID
	UserID         platform.UUID
	DeviceIDHash   string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	RevokedAt      *time.Time
	LastSeenAt     *time.Time
}

func (s *Session) IsValid() bool {
	return s.RevokedAt == nil && time.Now().UTC().Before(s.ExpiresAt)
}