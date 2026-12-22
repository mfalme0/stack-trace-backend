package platform

import (
	"errors"
	"fmt"
	"net/http"
)

var (
	ErrNotFound             = NewAppError("NOT_FOUND", "Resource not found", http.StatusNotFound, errors.New("not found"))
	ErrAlreadyExists        = NewAppError("ALREADY_EXISTS", "Resource already exists", http.StatusConflict, errors.New("already exists"))
	ErrInvalidInput         = NewAppError("INVALID_INPUT", "Invalid input", http.StatusBadRequest, errors.New("invalid input"))
	ErrUnauthorized         = NewAppError("UNAUTHORIZED", "Unauthorized", http.StatusUnauthorized, errors.New("unauthorized"))
	ErrForbidden            = NewAppError("FORBIDDEN", "Forbidden", http.StatusForbidden, errors.New("forbidden"))
	ErrRateLimited          = NewAppError("RATE_LIMITED", "Rate limited", http.StatusTooManyRequests, errors.New("rate limited"))
	ErrInternal             = NewAppError("INTERNAL_ERROR", "Internal server error", http.StatusInternalServerError, errors.New("internal error"))
	ErrVerificationRequired = NewAppError("VERIFICATION_REQUIRED", "Verification required", http.StatusForbidden, errors.New("verification required"))
	ErrNotVerified          = NewAppError("NOT_VERIFIED", "User not verified", http.StatusForbidden, errors.New("user not verified"))
	ErrBlocked              = NewAppError("BLOCKED", "User blocked", http.StatusForbidden, errors.New("user blocked"))
	ErrSuspended            = NewAppError("SUSPENDED", "Account suspended", http.StatusForbidden, errors.New("account suspended"))
	ErrDeleted              = NewAppError("DELETED", "Account deleted", http.StatusForbidden, errors.New("account deleted"))
	ErrInsufficientCredits  = NewAppError("INSUFFICIENT_CREDITS", "Insufficient credits", http.StatusPaymentRequired, errors.New("insufficient credits"))
	ErrDuplicateAction      = NewAppError("DUPLICATE_ACTION", "Duplicate action", http.StatusConflict, errors.New("duplicate action"))
	ErrInvalidState         = NewAppError("INVALID_STATE", "Invalid state", http.StatusBadRequest, errors.New("invalid state"))
	ErrProviderError        = NewAppError("PROVIDER_ERROR", "Provider error", http.StatusBadGateway, errors.New("provider error"))
	ErrPaymentFailed        = NewAppError("PAYMENT_FAILED", "Payment failed", http.StatusBadRequest, errors.New("payment failed"))
	ErrIdempotencyConflict  = NewAppError("IDEMPOTENCY_CONFLICT", "Idempotency conflict", http.StatusConflict, errors.New("idempotency conflict"))
	ErrValidation           = NewAppError("VALIDATION_ERROR", "Validation error", http.StatusBadRequest, errors.New("validation error"))
	ErrAccountSuspended     = NewAppError("ACCOUNT_SUSPENDED", "Account suspended", http.StatusForbidden, errors.New("account suspended"))
	ErrAccountDeleted       = NewAppError("ACCOUNT_DELETED", "Account deleted", http.StatusForbidden, errors.New("account deleted"))
	ErrAccountPaused        = NewAppError("ACCOUNT_PAUSED", "Account paused", http.StatusForbidden, errors.New("account paused"))
	ErrConflict             = NewAppError("CONFLICT", "Conflict", http.StatusConflict, errors.New("conflict"))
)

type AppError struct {
	Code       string
	Message    string
	StatusCode int
	Err        error
	Details    map[string]interface{}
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

func NewAppError(code, message string, statusCode int, err error) *AppError {
	return &AppError{
		Code:       code,
		Message:    message,
		StatusCode: statusCode,
		Err:        err,
		Details:    make(map[string]interface{}),
	}
}

func (e *AppError) WithError(err error) *AppError {
	e.Err = err
	return e
}

func (e *AppError) WithDetail(key string, value interface{}) *AppError {
	e.Details[key] = value
	return e
}

func IsAppError(err error) (*AppError, bool) {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr, true
	}
	return nil, false
}

func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound)
}

func IsAlreadyExists(err error) bool {
	return errors.Is(err, ErrAlreadyExists)
}

func IsUnauthorized(err error) bool {
	return errors.Is(err, ErrUnauthorized)
}

func IsForbidden(err error) bool {
	return errors.Is(err, ErrForbidden)
}

func IsRateLimited(err error) bool {
	return errors.Is(err, ErrRateLimited)
}

func IsVerificationRequired(err error) bool {
	return errors.Is(err, ErrVerificationRequired)
}

func IsNotVerified(err error) bool {
	return errors.Is(err, ErrNotVerified)
}

func IsBlocked(err error) bool {
	return errors.Is(err, ErrBlocked)
}

func IsSuspended(err error) bool {
	return errors.Is(err, ErrSuspended)
}

func IsDeleted(err error) bool {
	return errors.Is(err, ErrDeleted)
}

func IsInsufficientCredits(err error) bool {
	return errors.Is(err, ErrInsufficientCredits)
}

func IsDuplicateAction(err error) bool {
	return errors.Is(err, ErrDuplicateAction)
}

func IsInvalidState(err error) bool {
	return errors.Is(err, ErrInvalidState)
}

func IsProviderError(err error) bool {
	return errors.Is(err, ErrProviderError)
}

func IsPaymentFailed(err error) bool {
	return errors.Is(err, ErrPaymentFailed)
}

func IsIdempotencyConflict(err error) bool {
	return errors.Is(err, ErrIdempotencyConflict)
}