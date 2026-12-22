package platform

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound           = errors.New("not found")
	ErrAlreadyExists      = errors.New("already exists")
	ErrInvalidInput       = errors.New("invalid input")
	ErrUnauthorized       = errors.New("unauthorized")
	ErrForbidden          = errors.New("forbidden")
	ErrRateLimited        = errors.New("rate limited")
	ErrInternal           = errors.New("internal error")
	ErrVerificationRequired = errors.New("verification required")
	ErrNotVerified        = errors.New("user not verified")
	ErrBlocked            = errors.New("user blocked")
	ErrSuspended          = errors.New("account suspended")
	ErrDeleted            = errors.New("account deleted")
	ErrInsufficientCredits = errors.New("insufficient credits")
	ErrDuplicateAction    = errors.New("duplicate action")
	ErrInvalidState       = errors.New("invalid state")
	ErrProviderError      = errors.New("provider error")
	ErrPaymentFailed      = errors.New("payment failed")
	ErrIdempotencyConflict = errors.New("idempotency conflict")
)

type AppError struct {
	Code    string
	Message string
	Err     error
	Details map[string]interface{}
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

func NewAppError(code, message string, err error) *AppError {
	return &AppError{
		Code:    code,
		Message: message,
		Err:     err,
		Details: make(map[string]interface{}),
	}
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