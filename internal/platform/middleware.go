package platform

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

type contextKey string

const (
	RequestIDKey     contextKey = "request_id"
	UserIDKey        contextKey = "user_id"
	SessionIDKey     contextKey = "session_id"
	VerifiedKey      contextKey = "verified"
)

// MiddlewareChain holds the middleware chain
type MiddlewareChain struct {
	handler http.Handler
}

func NewMiddlewareChain(handler http.Handler) *MiddlewareChain {
	return &MiddlewareChain{handler: handler}
}

func (c *MiddlewareChain) Use(middleware func(http.Handler) http.Handler) *MiddlewareChain {
	c.handler = middleware(c.handler)
	return c
}

func (c *MiddlewareChain) Handler() http.Handler {
	return c.handler
}

// RequestIDMiddleware adds a request ID to each request
func RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := r.Header.Get("X-Request-ID")
		if requestID == "" {
			requestID = uuid.New().String()
		}
		w.Header().Set("X-Request-ID", requestID)
		ctx := context.WithValue(r.Context(), RequestIDKey, requestID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// LoggingMiddleware logs requests
func LoggingMiddleware(logger *zerolog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
			next.ServeHTTP(wrapped, r)
			duration := time.Since(start)

			requestID := r.Context().Value(RequestIDKey)
			logger.Info().
				Str("request_id", requestID.(string)).
				Str("method", r.Method).
				Str("path", r.URL.Path).
				Int("status", wrapped.statusCode).
				Dur("duration", duration).
				Msg("HTTP request")
		})
	}
}

// RateLimitMiddleware applies rate limiting
func RateLimitMiddleware(redis *RedisClient, limit int, window time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Get client identifier (IP or user ID)
			clientID := r.Header.Get("X-Forwarded-For")
			if clientID == "" {
				clientID = r.RemoteAddr
			}

			key := "ratelimit:" + clientID
			ctx := r.Context()

			current, err := redis.Client.Incr(ctx, key).Result()
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}

			if current == 1 {
				redis.Client.Expire(ctx, key, window)
			}

			w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%d", limit))
			w.Header().Set("X-RateLimit-Remaining", fmt.Sprintf("%d", max(0, limit-int(current))))

			if current > int64(limit) {
				WriteError(w, r, ErrRateLimited)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// AuthMiddleware validates the access token
func AuthMiddleware(cfg AuthConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				WriteError(w, r, ErrUnauthorized)
				return
			}

			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
				WriteError(w, r, ErrUnauthorized.WithDetail("reason", "invalid authorization header format"))
				return
			}

			token := parts[1]
			// TODO: Validate JWT token
			// For now, extract user_id from token (in real implementation, validate signature, expiry, etc.)
			userID := validateToken(token, cfg.AccessTokenSecret)
			if userID == "" {
				WriteError(w, r, ErrUnauthorized.WithDetail("reason", "invalid or expired token"))
				return
			}

			ctx := context.WithValue(r.Context(), UserIDKey, userID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// VerifiedMiddleware ensures the user is verified
func VerifiedMiddleware(db *DB) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			userID := r.Context().Value(UserIDKey)
			if userID == nil {
				WriteError(w, r, ErrUnauthorized)
				return
			}

			// Check verification status
			query := `SELECT verification_status FROM users WHERE id = $1`
			var status string
			err := db.Pool.QueryRow(r.Context(), query, userID).Scan(&status)
			if err != nil {
				WriteError(w, r, ErrInternal.WithError(err))
				return
			}

			if status != "verified" {
				WriteError(w, r, ErrVerificationRequired)
				return
			}

			ctx := context.WithValue(r.Context(), VerifiedKey, true)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// ValidateMiddleware validates request body against schema
func ValidateMiddleware(schema interface{}) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// TODO: Implement request validation
			next.ServeHTTP(w, r)
		})
	}
}

// responseWriter wraps http.ResponseWriter to capture status code
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// GetUserID extracts user ID from context
func GetUserID(ctx context.Context) (uuid.UUID, bool) {
	if v := ctx.Value(UserIDKey); v != nil {
		if uid, ok := v.(uuid.UUID); ok {
			return uid, true
		}
		if uidStr, ok := v.(string); ok {
			if uid, err := uuid.Parse(uidStr); err == nil {
				return uid, true
			}
		}
	}
	return uuid.Nil, false
}

// IsVerified checks if user is verified
func IsVerified(ctx context.Context) bool {
	if v := ctx.Value(VerifiedKey); v != nil {
		return v.(bool)
	}
	return false
}

// SetUserContext sets user ID in context
func SetUserContext(ctx context.Context, userID uuid.UUID) context.Context {
	return context.WithValue(ctx, UserIDKey, userID)
}

// SetSessionContext sets session ID in context
func SetSessionContext(ctx context.Context, sessionID uuid.UUID) context.Context {
	return context.WithValue(ctx, SessionIDKey, sessionID)
}

// GetRequestID extracts request ID from context
func GetRequestID(ctx context.Context) string {
	if v := ctx.Value(RequestIDKey); v != nil {
		return v.(string)
	}
	return ""
}

// validateToken validates JWT token (simplified)
func validateToken(token, secret string) string {
	// TODO: Implement proper JWT validation
	// For now, return a mock user ID for development
	if strings.HasPrefix(token, "dev-") {
		return strings.TrimPrefix(token, "dev-")
	}
	return ""
}