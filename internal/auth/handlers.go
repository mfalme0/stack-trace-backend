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
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	if req.Password == "" || req.DateOfBirth == "" {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Password and date of birth are required")
		return
	}

	if req.Email == "" && req.Phone == "" {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Email or phone is required")
		return
	}

	user, tokens, err := h.service.Register(r.Context(), req.Email, req.Phone, req.Password, req.DateOfBirth)
	if err != nil {
		if platform.IsAlreadyExists(err) {
			platform.WriteError(w, r, http.StatusConflict, "ALREADY_EXISTS", "Account already exists")
			return
		}
		platform.WriteError(w, r, http.StatusInternalServerError, "REGISTRATION_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusCreated, map[string]interface{}{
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
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	if req.Identifier == "" || req.Password == "" {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Identifier and password are required")
		return
	}

	user, tokens, err := h.service.Login(r.Context(), req.Identifier, req.Password)
	if err != nil {
		if platform.IsUnauthorized(err) {
			platform.WriteError(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid credentials")
			return
		}
		if platform.IsSuspended(err) {
			platform.WriteError(w, r, http.StatusForbidden, "ACCOUNT_SUSPENDED", "Account is suspended")
			return
		}
		platform.WriteError(w, r, http.StatusInternalServerError, "LOGIN_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]interface{}{
		"user":   user,
		"tokens": tokens,
	})
}

func (h *Handlers) RefreshHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	if req.RefreshToken == "" {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Refresh token is required")
		return
	}

	tokens, err := h.service.Refresh(r.Context(), req.RefreshToken)
	if err != nil {
		if platform.IsUnauthorized(err) {
			platform.WriteError(w, r, http.StatusUnauthorized, "INVALID_REFRESH_TOKEN", "Invalid or expired refresh token")
			return
		}
		platform.WriteError(w, r, http.StatusInternalServerError, "REFRESH_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, tokens)
}

func (h *Handlers) LogoutHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	if err := h.service.Logout(r.Context(), req.RefreshToken); err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "LOGOUT_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "logged_out"})
}

func (h *Handlers) LogoutAllHandler(w http.ResponseWriter, r *http.Request) {
	userID := platform.GetUserID(r)
	if userID == "" {
		platform.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing user ID")
		return
	}

	if err := h.service.LogoutAll(r.Context(), userID); err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "LOGOUT_ALL_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "all_sessions_revoked"})
}

func (h *Handlers) MeHandler(w http.ResponseWriter, r *http.Request) {
	userID := platform.GetUserID(r)
	if userID == "" {
		platform.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing user ID")
		return
	}

	user, err := h.service.GetUser(r.Context(), userID)
	if err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "USER_NOT_FOUND", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, user)
}

func (h *Handlers) UpdateMeHandler(w http.ResponseWriter, r *http.Request) {
	userID := platform.GetUserID(r)
	if userID == "" {
		platform.WriteError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "Missing user ID")
		return
	}

	var req map[string]interface{}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	if err := h.service.UpdateUser(r.Context(), userID, req); err != nil {
		platform.WriteError(w, r, http.StatusInternalServerError, "UPDATE_FAILED", err.Error())
		return
	}

	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

func (h *Handlers) EmailVerifyHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	// TODO: Implement email verification
	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "email_verified"})
}

func (h *Handlers) PhoneVerifyHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	// TODO: Implement phone verification
	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "phone_verified"})
}

func (h *Handlers) RecoveryHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Identifier string `json:"identifier"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		platform.WriteError(w, r, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
		return
	}

	// TODO: Implement account recovery
	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "recovery_initiated"})
}