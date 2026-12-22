package auth

import (
	"encoding/json"
	"net/http"

	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Handlers struct {
	service *Service
}

func NewHandlers(service *Service) *Handlers {
	return &Handlers{service: service}
}

func (h *Handlers) RegisterHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email       string `json:"email"`
		Phone       string `json:"phone"`
		Password    string `json:"password"`
		DateOfBirth string `json:"date_of_birth"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	if req.Password == "" || req.DateOfBirth == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "password and date_of_birth required"))
		return
	}

	if req.Email == "" && req.Phone == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "email or phone required"))
		return
	}

	user, tokens, err := h.service.Register(r.Context(), req.Email, req.Phone, req.Password, req.DateOfBirth)
	if err != nil {
		if platform.IsAlreadyExists(err) {
			platform.WriteError(w, r, platform.ErrConflict.WithDetail("reason", "account already exists"))
			return
		}
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteCreated(w, r, map[string]any{
		"user":   user,
		"tokens": tokens,
	})
}

func (h *Handlers) LoginHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Identifier string `json:"identifier"`
		Password   string `json:"password"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	if req.Identifier == "" || req.Password == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "identifier and password required"))
		return
	}

	user, tokens, err := h.service.Login(r.Context(), req.Identifier, req.Password)
	if err != nil {
		if platform.IsUnauthorized(err) {
			platform.WriteError(w, r, platform.ErrUnauthorized)
			return
		}
		if platform.IsSuspended(err) {
			platform.WriteError(w, r, platform.ErrForbidden.WithDetail("reason", "account suspended"))
			return
		}
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteOK(w, r, map[string]any{
		"user":   user,
		"tokens": tokens,
	})
}

func (h *Handlers) RefreshHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	if req.RefreshToken == "" {
		platform.WriteError(w, r, platform.ErrValidation.WithDetail("field", "refresh_token required"))
		return
	}

	tokens, err := h.service.Refresh(r.Context(), req.RefreshToken)
	if err != nil {
		if platform.IsUnauthorized(err) {
			platform.WriteError(w, r, platform.ErrUnauthorized)
			return
		}
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteOK(w, r, tokens)
}

func (h *Handlers) LogoutHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	if err := h.service.Logout(r.Context(), req.RefreshToken); err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteOK(w, r, map[string]string{"status": "logged_out"})
}

func (h *Handlers) LogoutAllHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	if err := h.service.LogoutAll(r.Context(), userID.String()); err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteOK(w, r, map[string]string{"status": "all_sessions_revoked"})
}

func (h *Handlers) MeHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	user, err := h.service.GetUser(r.Context(), userID.String())
	if err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteOK(w, r, user)
}

func (h *Handlers) UpdateMeHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := platform.GetUserID(r.Context())
	if !ok {
		platform.WriteError(w, r, platform.ErrUnauthorized)
		return
	}

	var req map[string]interface{}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	if err := h.service.UpdateUser(r.Context(), userID.String(), req); err != nil {
		platform.WriteError(w, r, platform.ErrInternal.WithError(err))
		return
	}

	platform.WriteOK(w, r, map[string]string{"status": "updated"})
}

func (h *Handlers) EmailVerifyHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	// TODO: Implement email verification
	platform.WriteOK(w, r, map[string]string{"status": "email_verified"})
}

func (h *Handlers) PhoneVerifyHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	// TODO: Implement phone verification
	platform.WriteOK(w, r, map[string]string{"status": "phone_verified"})
}

func (h *Handlers) RecoveryHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Identifier string `json:"identifier"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, platform.ErrValidation.WithError(err))
		return
	}

	// TODO: Implement account recovery
	platform.WriteOK(w, r, map[string]string{"status": "recovery_initiated"})
}