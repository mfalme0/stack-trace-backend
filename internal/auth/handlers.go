package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
	"golang.org/x/crypto/bcrypt"
)

type Handler struct {
	service *Service
	logger  *platform.Logger
}

func NewHandler(service *Service, logger *platform.Logger) *Handler {
	return &Handler{service: service, logger: logger}
}

type RegisterRequest struct {
	Email           string `json:"email,omitempty"`
	Phone           string `json:"phone,omitempty"`
	Password        string `json:"password,omitempty"`
	DeviceID        string `json:"device_id"`
	Platform        string `json:"platform"`
	AppVersion      string `json:"app_version"`
	OSVersion       string `json:"os_version"`
	PushToken       string `json:"push_token,omitempty"`
	LegalAcceptances []LegalAcceptanceInput `json:"legal_acceptances"`
}

type LegalAcceptanceInput struct {
	DocumentType string `json:"document_type"`
	Version      string `json:"version"`
	Locale       string `json:"locale"`
}

type LoginRequest struct {
	Email    string `json:"email,omitempty"`
	Phone    string `json:"phone,omitempty"`
	Password string `json:"password,omitempty"`
	DeviceID string `json:"device_id"`
	Platform string `json:"platform"`
	AppVersion string `json:"app_version"`
	OSVersion string `json:"os_version"`
	PushToken string `json:"push_token,omitempty"`
}

type RefreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type AuthResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	AccessExp    int64  `json:"access_exp"`
	RefreshExp   int64  `json:"refresh_exp"`
	User         UserInfo `json:"user"`
}

type UserInfo struct {
	ID               platform.UUID `json:"id"`
	Email            string        `json:"email,omitempty"`
	Phone            string        `json:"phone,omitempty"`
	AccountStatus    string        `json:"account_status"`
	VerificationStatus string      `json:"verification_status"`
	Verified         bool          `json:"verified"`
}

func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req RegisterRequest
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	if req.Email == "" && req.Phone == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "email or phone required"))
		return
	}

	if req.Password == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "password required"))
		return
	}

	if req.DeviceID == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "device_id required"))
		return
	}

	if len(req.LegalAcceptances) == 0 {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "legal_acceptances required"))
		return
	}

	userID := platform.NewUUID()
	emailNorm := normalizeEmail(req.Email)
	phoneNorm := normalizePhone(req.Phone)
	passwordHash, err := hashPassword(req.Password)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	err = platform.WithTransaction(ctx, h.service.pool, func(ctx context.Context, tx pgx.Tx) error {
		query := `
			INSERT INTO users (id, email_normalized, phone_e164, password_hash, account_status, verification_status, created_at)
			VALUES ($1, $2, $3, $4, 'pending', 'unverified', NOW())
		`
		_, err := tx.Exec(ctx, query, userID, emailNorm, phoneNorm, passwordHash)
		if err != nil {
			return fmt.Errorf("create user: %w", err)
		}

		for _, la := range req.LegalAcceptances {
			docVersionID, err := getLegalDocumentVersionID(ctx, tx, la.DocumentType, la.Version, la.Locale)
			if err != nil {
				return fmt.Errorf("get legal document version: %w", err)
			}

			acceptanceQuery := `
				INSERT INTO user_legal_acceptances (id, user_id, document_version_id, accepted_at, capture_context)
				VALUES ($1, $2, $3, NOW(), $4)
			`
			_, err = tx.Exec(ctx, acceptanceQuery, platform.NewUUID(), userID, docVersionID, "mobile_app_registration")
			if err != nil {
				return fmt.Errorf("insert legal acceptance: %w", err)
			}
		}

		sessionID, err := h.service.CreateSession(ctx, userID, req.DeviceID, &platform.DeviceInfo{
			DeviceID:   req.DeviceID,
			Platform:   req.Platform,
			AppVersion: req.AppVersion,
			OSVersion:  req.OSVersion,
			PushToken:  req.PushToken,
		})
		if err != nil {
			return fmt.Errorf("create session: %w", err)
		}

		tokenPair, err := h.service.GenerateTokenPair(ctx, userID, sessionID, req.DeviceID, false)
		if err != nil {
			return fmt.Errorf("generate tokens: %w", err)
		}

		outboxErr := h.service.outbox.AddEvent(ctx, tx, "user", userID, platform.OutboxEventAccountCreated, platform.JSONB{
			"user_id": userID.String(),
			"email":   emailNorm,
			"phone":   phoneNorm,
		})
		if outboxErr != nil {
			return fmt.Errorf("add outbox event: %w", outboxErr)
		}

		h.logger.WithContext(ctx).Info().Str("user_id", userID.String()).Msg("User registered")

		resp := AuthResponse{
			AccessToken:  tokenPair.AccessToken,
			RefreshToken: tokenPair.RefreshToken,
			AccessExp:    tokenPair.AccessExp,
			RefreshExp:   tokenPair.RefreshExp,
			User: UserInfo{
				ID:                userID,
				Email:             req.Email,
				Phone:             req.Phone,
				AccountStatus:     "pending",
				VerificationStatus: "unverified",
				Verified:          false,
			},
		}

		platform.WriteCreated(w, r, resp)
		return nil
	})

	if err != nil {
		h.logger.WithContext(ctx).Error().Err(err).Msg("Registration failed")
		platform.WriteError(w, r, err)
	}
}

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req LoginRequest
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	if req.Email == "" && req.Phone == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "email or phone required"))
		return
	}

	if req.Password == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "password required"))
		return
	}

	if req.DeviceID == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "device_id required"))
		return
	}

	emailNorm := normalizeEmail(req.Email)
	phoneNorm := normalizePhone(req.Phone)

	var userID platform.UUID
	var passwordHash string
	var accountStatus string
	var verificationStatus string

	query := `
		SELECT id, password_hash, account_status, verification_status
		FROM users
		WHERE (email_normalized = $1 AND $1 != '') OR (phone_e164 = $2 AND $2 != '')
	`
	err := h.service.pool.QueryRow(ctx, query, emailNorm, phoneNorm).Scan(&userID, &passwordHash, &accountStatus, &verificationStatus)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			platform.WriteError(w, r, platform.ErrUnauthorized.WithDetail("reason", "invalid credentials"))
			return
		}
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	if !checkPassword(passwordHash, req.Password) {
		platform.WriteError(w, r, platform.ErrUnauthorized.WithDetail("reason", "invalid credentials"))
		return
	}

	if accountStatus == "deleted" || accountStatus == "deletion_pending" {
		platform.WriteError(w, r, platform.ErrAccountDeleted)
		return
	}

	if accountStatus == "suspended" {
		platform.WriteError(w, r, platform.ErrAccountSuspended)
		return
	}

	if accountStatus == "paused" {
		platform.WriteError(w, r, platform.ErrAccountPaused)
		return
	}

	sessionID, err := h.service.CreateSession(ctx, userID, req.DeviceID, &platform.DeviceInfo{
		DeviceID:   req.DeviceID,
		Platform:   req.Platform,
		AppVersion: req.AppVersion,
		OSVersion:  req.OSVersion,
		PushToken:  req.PushToken,
	})
	if err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	verified := verificationStatus == "verified"
	tokenPair, err := h.service.GenerateTokenPair(ctx, userID, sessionID, req.DeviceID, verified)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	_, err = h.service.pool.Exec(ctx, `UPDATE users SET last_login_at = NOW() WHERE id = $1`, userID)
	if err != nil {
		h.logger.WithContext(ctx).Warn().Err(err).Msg("Failed to update last_login_at")
	}

	resp := AuthResponse{
		AccessToken:  tokenPair.AccessToken,
		RefreshToken: tokenPair.RefreshToken,
		AccessExp:    tokenPair.AccessExp,
		RefreshExp:   tokenPair.RefreshExp,
		User: UserInfo{
			ID:                 userID,
			Email:              req.Email,
			Phone:              req.Phone,
			AccountStatus:      accountStatus,
			VerificationStatus: verificationStatus,
			Verified:           verified,
		},
	}

	platform.WriteOK(w, r, resp)
}

func (h *Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req RefreshRequest
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	if req.RefreshToken == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "refresh_token required"))
		return
	}

	claims, sessionID, err := h.service.ValidateRefreshToken(ctx, req.RefreshToken)
	if err != nil {
		platform.WriteError(w, r, platform.ErrUnauthorized.WithError(err))
		return
	}

	session, err := h.service.GetSession(ctx, sessionID)
	if err != nil {
		platform.WriteError(w, r, err)
		return
	}

	if !session.IsValid() {
		platform.WriteError(w, r, platform.ErrUnauthorized.WithDetail("reason", "session expired or revoked"))
		return
	}

	newRefreshToken, err := h.service.RotateRefreshToken(ctx, sessionID)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	accessToken, err := h.service.GenerateAccessToken(ctx, claims.UserID, sessionID, claims.DeviceID, claims.Verified)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	resp := AuthResponse{
		AccessToken:  accessToken,
		RefreshToken: newRefreshToken,
		AccessExp:    time.Now().UTC().Add(h.service.accessTTL).Unix(),
		RefreshExp:   time.Now().UTC().Add(h.service.refreshTTL).Unix(),
		User: UserInfo{
			ID:       claims.UserID,
			Verified: claims.Verified,
		},
	}

	platform.WriteOK(w, r, resp)
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	sessionID, ok := platform.GetSessionID(ctx)
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	err := h.service.RevokeSession(ctx, sessionID)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteNoContent(w, r)
}

func (h *Handler) LogoutAll(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	userID, ok := platform.GetUserID(ctx)
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	err := h.service.RevokeAllUserSessions(ctx, userID)
	if err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteNoContent(w, r)
}

func (h *Service) GenerateAccessToken(ctx context.Context, userID platform.UUID, sessionID platform.UUID, deviceID string, verified bool) (string, error) {
	now := time.Now().UTC()
	accessExp := now.Add(h.accessTTL)

	accessClaims := Claims{
		UserID:    userID,
		SessionID: sessionID,
		DeviceID:  deviceID,
		Verified:  verified,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.New().String(),
			Subject:   userID.String(),
			Issuer:    h.config.Auth.Issuer,
			Audience:  jwt.ClaimStrings{h.config.Auth.Audience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(accessExp),
		},
	}

	accessToken := jwt.NewWithClaims(jwt.SigningMethodHS256, accessClaims)
	return accessToken.SignedString([]byte(h.config.Auth.AccessTokenSecret))
}

func normalizeEmail(email string) string {
	if email == "" {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(email))
}

func normalizePhone(phone string) string {
	if phone == "" {
		return ""
	}
	return strings.TrimSpace(phone)
}

func hashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

func checkPassword(hash, password string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

func getLegalDocumentVersionID(ctx context.Context, tx pgx.Tx, docType, version, locale string) (platform.UUID, error) {
	var id platform.UUID
	query := `SELECT id FROM legal_document_versions WHERE document_type = $1 AND version = $2 AND locale = $3`
	err := tx.QueryRow(ctx, query, docType, version, locale).Scan(&id)
	return id, err
}