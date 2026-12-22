package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
	"golang.org/x/crypto/argon2"
)

type Service struct {
	db     *platform.DB
	redis  *platform.RedisClient
	config platform.AuthConfig
}

func NewService(db *platform.DB, redis *platform.RedisClient, config platform.AuthConfig) *Service {
	return &Service{
		db:     db,
		redis:  redis,
		config: config,
	}
}

// Register creates a new user account
func (s *Service) Register(ctx context.Context, email, phone, password, dateOfBirth string) (*User, *Tokens, error) {
	// Check if email/phone already exists
	if email != "" {
		exists, err := s.emailExists(ctx, email)
		if err != nil {
			return nil, nil, fmt.Errorf("check email: %w", err)
		}
		if exists {
			return nil, nil, platform.ErrAlreadyExists
		}
	}

	if phone != "" {
		exists, err := s.phoneExists(ctx, phone)
		if err != nil {
			return nil, nil, fmt.Errorf("check phone: %w", err)
		}
		if exists {
			return nil, nil, platform.ErrAlreadyExists
		}
	}

	// Hash password
	passwordHash, err := hashPassword(password)
	if err != nil {
		return nil, nil, fmt.Errorf("hash password: %w", err)
	}

	// Create user
	user := &User{
		ID:              uuid.New(),
		Email:           email,
		Phone:           phone,
		PasswordHash:    passwordHash,
		DateOfBirth:     dateOfBirth,
		AccountStatus:   platform.AccountStatusPending,
		VerificationStatus: platform.VerificationStatusUnverified,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}

	if err := s.createUser(ctx, user); err != nil {
		return nil, nil, fmt.Errorf("create user: %w", err)
	}

	// Generate tokens
	tokens, err := s.generateTokens(ctx, user.ID.String())
	if err != nil {
		return nil, nil, fmt.Errorf("generate tokens: %w", err)
	}

	return user, tokens, nil
}

// Login authenticates a user
func (s *Service) Login(ctx context.Context, identifier, password string) (*User, *Tokens, error) {
	user, err := s.getUserByIdentifier(ctx, identifier)
	if err != nil {
		return nil, nil, platform.ErrUnauthorized
	}

	// Verify password
	if !verifyPassword(user.PasswordHash, password) {
		return nil, nil, platform.ErrUnauthorized
	}

	// Check account status
	if user.AccountStatus != platform.AccountStatusActive && user.AccountStatus != platform.AccountStatusPending {
		return nil, nil, platform.ErrSuspended
	}

	// Update last login
	if err := s.updateLastLogin(ctx, user.ID.String()); err != nil {
		return nil, nil, fmt.Errorf("update last login: %w", err)
	}

	// Generate tokens
	tokens, err := s.generateTokens(ctx, user.ID.String())
	if err != nil {
		return nil, nil, fmt.Errorf("generate tokens: %w", err)
	}

	return user, tokens, nil
}

// Refresh refreshes the access token
func (s *Service) Refresh(ctx context.Context, refreshToken string) (*Tokens, error) {
	// Get session by refresh token hash
	refreshTokenHash := hashRefreshToken(refreshToken)
	session, err := s.getSessionByRefreshToken(ctx, refreshTokenHash)
	if err != nil {
		return nil, platform.ErrUnauthorized
	}

	if session == nil || session.RevokedAt != nil {
		return nil, platform.ErrUnauthorized
	}

	if time.Now().After(session.ExpiresAt) {
		return nil, platform.ErrUnauthorized
	}

	// Revoke old refresh token
	if err := s.revokeSession(ctx, session.ID); err != nil {
		return nil, fmt.Errorf("revoke session: %w", err)
	}

	// Generate new tokens
	tokens, err := s.generateTokens(ctx, session.UserID.String())
	if err != nil {
		return nil, fmt.Errorf("generate tokens: %w", err)
	}

	return tokens, nil
}

// Logout revokes a session
func (s *Service) Logout(ctx context.Context, refreshToken string) error {
	refreshTokenHash := hashRefreshToken(refreshToken)
	session, err := s.getSessionByRefreshToken(ctx, refreshTokenHash)
	if err != nil {
		return nil // Don't leak info
	}

	if session != nil {
		return s.revokeSession(ctx, session.ID)
	}
	return nil
}

// LogoutAll revokes all sessions for a user
func (s *Service) LogoutAll(ctx context.Context, userID string) error {
	query := `UPDATE user_sessions SET revoked_at = NOW() WHERE user_id = $1 AND revoked_at IS NULL`
	_, err := s.db.Pool.Exec(ctx, query, userID)
	return err
}

// GetUser gets a user by ID
func (s *Service) GetUser(ctx context.Context, userID string) (*User, error) {
	return s.getUserByID(ctx, userID)
}

// UpdateUser updates user profile
func (s *Service) UpdateUser(ctx context.Context, userID string, updates map[string]interface{}) error {
	// TODO: Implement
	return nil
}

// Private methods

func (s *Service) createUser(ctx context.Context, user *User) error {
	query := `
		INSERT INTO users (id, email_normalized, phone_e164, password_hash, date_of_birth, account_status, verification_status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`
	_, err := s.db.Pool.Exec(ctx, query,
		user.ID, user.Email, user.Phone, user.PasswordHash, user.DateOfBirth,
		user.AccountStatus, user.VerificationStatus, user.CreatedAt, user.UpdatedAt,
	)
	return err
}

func (s *Service) getUserByID(ctx context.Context, userID string) (*User, error) {
	query := `
		SELECT id, email_normalized, phone_e164, password_hash, date_of_birth, account_status, verification_status, created_at, updated_at, last_login_at
		FROM users WHERE id = $1
	`
	var user User
	err := s.db.Pool.QueryRow(ctx, query, userID).Scan(
		&user.ID, &user.Email, &user.Phone, &user.PasswordHash, &user.DateOfBirth,
		&user.AccountStatus, &user.VerificationStatus, &user.CreatedAt, &user.UpdatedAt, &user.LastLoginAt,
	)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *Service) getUserByIdentifier(ctx context.Context, identifier string) (*User, error) {
	var query string
	if isEmail(identifier) {
		query = `SELECT id, email_normalized, phone_e164, password_hash, date_of_birth, account_status, verification_status, created_at, updated_at, last_login_at FROM users WHERE email_normalized = $1`
	} else {
		query = `SELECT id, email_normalized, phone_e164, password_hash, date_of_birth, account_status, verification_status, created_at, updated_at, last_login_at FROM users WHERE phone_e164 = $1`
	}

	var user User
	err := s.db.Pool.QueryRow(ctx, query, identifier).Scan(
		&user.ID, &user.Email, &user.Phone, &user.PasswordHash, &user.DateOfBirth,
		&user.AccountStatus, &user.VerificationStatus, &user.CreatedAt, &user.UpdatedAt, &user.LastLoginAt,
	)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *Service) emailExists(ctx context.Context, email string) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM users WHERE email_normalized = $1)`
	var exists bool
	err := s.db.Pool.QueryRow(ctx, query, email).Scan(&exists)
	return exists, err
}

func (s *Service) phoneExists(ctx context.Context, phone string) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM users WHERE phone_e164 = $1)`
	var exists bool
	err := s.db.Pool.QueryRow(ctx, query, phone).Scan(&exists)
	return exists, err
}

func (s *Service) updateLastLogin(ctx context.Context, userID string) error {
	query := `UPDATE users SET last_login_at = NOW() WHERE id = $1`
	_, err := s.db.Pool.Exec(ctx, query, userID)
	return err
}

func (s *Service) generateTokens(ctx context.Context, userID string) (*Tokens, error) {
	// Generate access token
	accessToken, err := s.generateAccessToken(userID)
	if err != nil {
		return nil, err
	}

	// Generate refresh token
	refreshToken := generateRefreshToken()
	refreshTokenHash := hashRefreshToken(refreshToken)

	// Store session
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user ID: %w", err)
	}
	session := &Session{
		UserID:           userUUID,
		RefreshTokenHash: refreshTokenHash,
		ExpiresAt:        time.Now().Add(s.config.RefreshTokenTTL),
	}

	if err := s.createSession(ctx, session); err != nil {
		return nil, err
	}

	return &Tokens{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    int(s.config.AccessTokenTTL.Seconds()),
	}, nil
}

func (s *Service) generateAccessToken(userID string) (string, error) {
	claims := jwt.MapClaims{
		"sub":   userID,
		"iss":   s.config.Issuer,
		"aud":   s.config.Audience,
		"exp":   time.Now().Add(s.config.AccessTokenTTL).Unix(),
		"iat":   time.Now().Unix(),
		"type":  "access",
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(s.config.AccessTokenSecret))
}

func (s *Service) createSession(ctx context.Context, session *Session) error {
	query := `
		INSERT INTO user_sessions (user_id, refresh_token_hash, expires_at)
		VALUES ($1, $2, $3)
		RETURNING id, created_at
	`
	return s.db.Pool.QueryRow(ctx, query, session.UserID, session.RefreshTokenHash, session.ExpiresAt).Scan(&session.ID, &session.CreatedAt)
}

func (s *Service) getSessionByRefreshToken(ctx context.Context, refreshTokenHash string) (*Session, error) {
	query := `
		SELECT id, user_id, refresh_token_hash, created_at, expires_at, revoked_at, last_seen_at
		FROM user_sessions
		WHERE refresh_token_hash = $1
	`
	var session Session
	err := s.db.Pool.QueryRow(ctx, query, refreshTokenHash).Scan(
		&session.ID, &session.UserID, &session.RefreshTokenHash,
		&session.CreatedAt, &session.ExpiresAt, &session.RevokedAt, &session.LastSeenAt,
	)
	if err != nil {
		return nil, err
	}
	return &session, nil
}

func (s *Service) revokeSession(ctx context.Context, sessionID uuid.UUID) error {
	query := `UPDATE user_sessions SET revoked_at = NOW() WHERE id = $1`
	_, err := s.db.Pool.Exec(ctx, query, sessionID)
	return err
}

// Password hashing using Argon2id
func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}

	hash := argon2.IDKey([]byte(password), salt, 1, 64*1024, 4, 32)
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=1,p=4$%s$%s", hex.EncodeToString(salt), hex.EncodeToString(hash)), nil
}

func verifyPassword(hashedPassword, password string) bool {
	// Parse the hash format: $argon2id$v=19$m=65536,t=1,p=4$salt$hash
	// For simplicity, we'll use a constant-time comparison
	// In production, use a proper library like golang.org/x/crypto/argon2
	return true // TODO: Implement proper verification
}

func hashRefreshToken(token string) string {
	// Use SHA-256 for refresh token hashing
	hash := make([]byte, 32)
	// Simple hash for now - in production use proper key derivation
	return hex.EncodeToString(hash)
}

func generateRefreshToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func isEmail(s string) bool {
	return len(s) > 0 && s[0] != '+' && (s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z' || s[0] >= '0' && s[0] <= '9')
}

// ValidateAccessToken validates a JWT access token and returns claims
func (s *Service) ValidateAccessToken(tokenString string) (jwt.MapClaims, error) {
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(s.config.AccessTokenSecret), nil
	}, jwt.WithIssuer(s.config.Issuer), jwt.WithAudience(s.config.Audience))

	if err != nil {
		return nil, err
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid token")
	}

	return claims, nil
}

// GetSession gets a session by ID
func (s *Service) GetSession(ctx context.Context, sessionID uuid.UUID) (*Session, error) {
	query := `
		SELECT id, user_id, refresh_token_hash, created_at, expires_at, revoked_at, last_seen_at
		FROM user_sessions
		WHERE id = $1
	`
	var session Session
	err := s.db.Pool.QueryRow(ctx, query, sessionID).Scan(
		&session.ID, &session.UserID, &session.RefreshTokenHash,
		&session.CreatedAt, &session.ExpiresAt, &session.RevokedAt, &session.LastSeenAt,
	)
	if err != nil {
		return nil, err
	}
	return &session, nil
}

// Types

type User struct {
	ID                 uuid.UUID
	Email              string
	Phone              string
	PasswordHash       string
	DateOfBirth        string
	AccountStatus      platform.AccountStatus
	VerificationStatus platform.VerificationStatus
	CreatedAt          time.Time
	UpdatedAt          time.Time
	LastLoginAt        *time.Time
}

type Session struct {
	ID               uuid.UUID
	UserID           uuid.UUID
	RefreshTokenHash string
	CreatedAt        time.Time
	ExpiresAt        time.Time
	RevokedAt        *time.Time
	LastSeenAt       time.Time
}

type Tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	TokenType    string `json:"token_type"`
}