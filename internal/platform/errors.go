package platform

import (
	"errors"
	"fmt"
	"net/http"
)

type AppError struct {
	Code       string
	Message    string
	StatusCode int
	Details    map[string]any
	Err        error
}

func (e *AppError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Err)
	}
	return e.Message
}

func (e *AppError) Unwrap() error {
	return e.Err
}

func NewAppError(code, message string, statusCode int) *AppError {
	return &AppError{
		Code:       code,
		Message:    message,
		StatusCode: statusCode,
		Details:    make(map[string]any),
	}
}

func (e *AppError) WithDetail(key string, value any) *AppError {
	e.Details[key] = value
	return e
}

func (e *AppError) WithError(err error) *AppError {
	e.Err = err
	return e
}

var (
	ErrUnauthorized       = NewAppError("UNAUTHORIZED", "Authentication required", http.StatusUnauthorized)
	ErrForbidden          = NewAppError("FORBIDDEN", "Access denied", http.StatusForbidden)
	ErrNotFound           = NewAppError("NOT_FOUND", "Resource not found", http.StatusNotFound)
	ErrConflict           = NewAppError("CONFLICT", "Resource conflict", http.StatusConflict)
	ErrValidation         = NewAppError("VALIDATION_ERROR", "Invalid input", http.StatusBadRequest)
	ErrInternal           = NewAppError("INTERNAL_ERROR", "Internal server error", http.StatusInternalServerError)
	ErrRateLimited        = NewAppError("RATE_LIMITED", "Too many requests", http.StatusTooManyRequests)
	ErrVerificationRequired = NewAppError("VERIFICATION_REQUIRED", "Complete identity verification to continue", http.StatusForbidden)
	ErrAccountSuspended   = NewAppError("ACCOUNT_SUSPENDED", "Account is suspended", http.StatusForbidden)
	ErrAccountDeleted     = NewAppError("ACCOUNT_DELETED", "Account has been deleted", http.StatusForbidden)
	ErrAccountPaused      = NewAppError("ACCOUNT_PAUSED", "Account is paused", http.StatusForbidden)
	ErrIdempotencyKey     = NewAppError("IDEMPOTENCY_KEY_REQUIRED", "Idempotency key required", http.StatusBadRequest)
	ErrIdempotencyConflict = NewAppError("IDEMPOTENCY_CONFLICT", "Idempotency key already used", http.StatusConflict)
)

func IsAppError(err error) (*AppError, bool) {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr, true
	}
	return nil, false
}

func WrapError(err error, code, message string, statusCode int) *AppError {
	return NewAppError(code, message, statusCode).WithError(err)
}

func IsNotFound(err error) bool {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.StatusCode == http.StatusNotFound
	}
	return false
}

func IsConflict(err error) bool {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.StatusCode == http.StatusConflict
	}
	return false
}

func IsValidation(err error) bool {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.StatusCode == http.StatusBadRequest && appErr.Code == "VALIDATION_ERROR"
	}
	return false
}