package platform

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"
)

type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	RequestID string         `json:"request_id"`
	Details   map[string]any `json:"details,omitempty"`
}

func WriteJSON(w http.ResponseWriter, statusCode int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if data != nil {
		json.NewEncoder(w).Encode(data)
	}
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	requestID := ""
	if rid, ok := r.Context().Value(RequestIDKey{}).(string); ok {
		requestID = rid
	}

	var appErr *AppError
	if !errors.As(err, &appErr) {
		appErr = ErrInternal.WithError(err)
	}

	resp := ErrorResponse{
		Error: ErrorDetail{
			Code:      appErr.Code,
			Message:   appErr.Message,
			RequestID: requestID,
			Details:   appErr.Details,
		},
	}

	WriteJSON(w, appErr.StatusCode, resp)
}

func WriteSuccess(w http.ResponseWriter, r *http.Request, data any, statusCode int) {
	requestID := ""
	if rid, ok := r.Context().Value(RequestIDKey{}).(string); ok {
		requestID = rid
	}
	w.Header().Set("X-Request-ID", requestID)
	WriteJSON(w, statusCode, data)
}

func WriteCreated(w http.ResponseWriter, r *http.Request, data any) {
	WriteSuccess(w, r, data, http.StatusCreated)
}

func WriteOK(w http.ResponseWriter, r *http.Request, data any) {
	WriteSuccess(w, r, data, http.StatusOK)
}

func WriteNoContent(w http.ResponseWriter, r *http.Request) {
	requestID := ""
	if rid, ok := r.Context().Value(RequestIDKey{}).(string); ok {
		requestID = rid
	}
	w.Header().Set("X-Request-ID", requestID)
	w.WriteHeader(http.StatusNoContent)
}

type HealthResponse struct {
	Status    string            `json:"status"`
	Version   string            `json:"version"`
	Timestamp string            `json:"timestamp"`
	Checks    map[string]string `json:"checks,omitempty"`
}

func NewHealthResponse(version string, checks map[string]string) HealthResponse {
	return HealthResponse{
		Status:    "healthy",
		Version:   version,
		Timestamp: uuid.New().String(),
		Checks:    checks,
	}
}

func DecodeJSON(r *http.Request, v interface{}) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(v)
}