package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/mfalme0/stack-trace-backend/internal/accounts"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

func AuthMiddleware(authService *Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()

			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				platform.WriteError(w, r, platform.ErrUnauthorized)
				return
			}

			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
				platform.WriteError(w, r, platform.ErrUnauthorized.WithDetail("reason", "invalid authorization header format"))
				return
			}

			tokenString := parts[1]
			claims, err := authService.ValidateAccessToken(tokenString)
			if err != nil {
				platform.WriteError(w, r, platform.ErrUnauthorized.WithError(err))
				return
			}

			session, err := authService.GetSession(ctx, claims.SessionID)
			if err != nil {
				platform.WriteError(w, r, err)
				return
			}

			if !session.IsValid() {
				platform.WriteError(w, r, platform.ErrUnauthorized.WithDetail("reason", "session expired or revoked"))
				return
			}

			ctx = platform.SetUserContext(ctx, claims.UserID)
			ctx = platform.SetSessionContext(ctx, claims.SessionID)

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func VerifiedOnlyMiddleware(accountsService *accounts.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()

			userID, ok := platform.GetUserID(ctx)
			if !ok {
				platform.WriteError(w, r, platform.ErrUnauthorized)
				return
			}

			user, err := accountsService.RequireVerifiedUser(ctx, userID)
			if err != nil {
				platform.WriteError(w, r, err)
				return
			}

			ctx = context.WithValue(ctx, "verified_user", user)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func OptionalAuthMiddleware(authService *Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()

			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				next.ServeHTTP(w, r)
				return
			}

			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
				next.ServeHTTP(w, r)
				return
			}

			tokenString := parts[1]
			claims, err := authService.ValidateAccessToken(tokenString)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}

			session, err := authService.GetSession(ctx, claims.SessionID)
			if err != nil || !session.IsValid() {
				next.ServeHTTP(w, r)
				return
			}

			ctx = platform.SetUserContext(ctx, claims.UserID)
			ctx = platform.SetSessionContext(ctx, claims.SessionID)

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func GetVerifiedUser(ctx context.Context) (*accounts.User, bool) {
	user, ok := ctx.Value("verified_user").(*accounts.User)
	return user, ok
}

func AccountStatusMiddleware(accountsService *accounts.Service, allowedStatuses ...platform.AccountStatus) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()

			userID, ok := platform.GetUserID(ctx)
			if !ok {
				platform.WriteError(w, r, platform.ErrUnauthorized)
				return
			}

			user, err := accountsService.GetUser(ctx, userID)
			if err != nil {
				platform.WriteError(w, r, err)
				return
			}

			allowed := false
			for _, status := range allowedStatuses {
				if user.AccountStatus == status {
					allowed = true
					break
				}
			}

			if !allowed {
				platform.WriteError(w, r, platform.ErrForbidden.WithDetail("reason", "account status not allowed"))
				return
			}

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}