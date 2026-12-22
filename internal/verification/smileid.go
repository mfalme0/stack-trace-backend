package verification

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// SmileIDProvider implements the Provider interface for Smile ID
type SmileIDProvider struct {
	config     ProviderConfig
	httpClient *http.Client
}

func NewSmileIDProvider(cfg ProviderConfig, httpClient *http.Client) (*SmileIDProvider, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &SmileIDProvider{
		config:     cfg,
		httpClient: httpClient,
	}, nil
}

func (p *SmileIDProvider) Name() string {
	return "smileid"
}

func (p *SmileIDProvider) CreateSession(ctx context.Context, userID, purpose, returnURL string) (*SessionResult, error) {
	// Prepare request payload
	payload := map[string]any{
		"user_id":      userID,
		"job_type":     5, // Document + Face verification
		"return_url":   returnURL,
		"callback_url": fmt.Sprintf("%s/webhooks/verification/smileid", p.config.Options["webhook_base_url"]),
		"metadata": map[string]string{
			"purpose": purpose,
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal payload: %w", err)
	}

	// Create signed request
	signature := p.generateSignature(string(body))
	req, err := http.NewRequestWithContext(ctx, "POST", p.config.BaseURL+"/v1/verify", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.config.APIKey)
	req.Header.Set("X-Signature", signature)
	req.Header.Set("X-Timestamp", fmt.Sprintf("%d", time.Now().Unix()))

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("do request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("provider error: %s - %s", resp.Status, string(respBody))
	}

	var result struct {
		SmileJobID string `json:"smile_job_id"`
		ResultURL  string `json:"result_url"`
		ExpiresAt  string `json:"expires_at"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	expiresAt, _ := time.Parse(time.RFC3339, result.ExpiresAt)
	if expiresAt.IsZero() {
		expiresAt = time.Now().Add(24 * time.Hour)
	}

	return &SessionResult{
		SessionID:         result.SmileJobID,
		ProviderReference: result.SmileJobID,
		ProviderURL:       result.ResultURL,
		ExpiresAt:         expiresAt,
	}, nil
}

func (p *SmileIDProvider) GetSessionStatus(ctx context.Context, providerReference string) (*SessionStatus, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/v1/job/%s", p.config.BaseURL, providerReference), nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+p.config.APIKey)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("do request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("provider error: %s - %s", resp.Status, string(respBody))
	}

	var result struct {
		Status string `json:"status"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	verificationResult := &VerificationResult{}
	if result.Result != nil {
		// Parse the result JSON
		var parsed struct {
			DocumentCountry      string `json:"document_country"`
			DocumentType         string `json:"document_type"`
			AgeEligible          bool   `json:"age_eligible"`
			DocumentCheckResult  string `json:"document_check_result"`
			LivenessResult       string `json:"liveness_result"`
			FaceMatchResult      string `json:"face_match_result"`
			DuplicateCheckResult string `json:"duplicate_check_result"`
			ResultCode           string `json:"result_code"`
			VerifiedAt           string `json:"verified_at"`
		}
		if err := json.Unmarshal(result.Result, &parsed); err == nil {
			verificationResult.DocumentCountry = parsed.DocumentCountry
			verificationResult.DocumentType = parsed.DocumentType
			verificationResult.AgeEligible = parsed.AgeEligible
			verificationResult.DocumentCheckResult = parsed.DocumentCheckResult
			verificationResult.LivenessResult = parsed.LivenessResult
			verificationResult.FaceMatchResult = parsed.FaceMatchResult
			verificationResult.DuplicateCheckResult = parsed.DuplicateCheckResult
			verificationResult.ProviderResultCode = parsed.ResultCode
			if parsed.VerifiedAt != "" {
				if t, err := time.Parse(time.RFC3339, parsed.VerifiedAt); err == nil {
					verificationResult.VerifiedAt = &t
				}
			}
		}
	}

	return &SessionStatus{
		ProviderReference: providerReference,
		Status:            result.Status,
		Result:            verificationResult,
	}, nil
}

func (p *SmileIDProvider) VerifyWebhook(r *http.Request) (*WebhookEvent, error) {
	// Read body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}

	// Verify signature
	signature := r.Header.Get("X-Signature")
	timestamp := r.Header.Get("X-Timestamp")
	eventID := r.Header.Get("X-Event-ID")

	if signature == "" || timestamp == "" || eventID == "" {
		return nil, fmt.Errorf("missing required headers")
	}

	// Check timestamp (prevent replay attacks)
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid timestamp")
	}
	if time.Since(time.Unix(ts, 0)) > 5*time.Minute {
		return nil, fmt.Errorf("timestamp too old")
	}

	expectedSig := p.generateWebhookSignature(string(body), timestamp)
	if !hmac.Equal([]byte(signature), []byte(expectedSig)) {
		return nil, fmt.Errorf("invalid signature")
	}

	// Parse payload
	var payload json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse payload: %w", err)
	}

	// Extract event type from payload
	var event struct {
		EventType string `json:"event_type"`
		JobID     string `json:"job_id"`
	}
	if err := json.Unmarshal(payload, &event); err != nil {
		return nil, fmt.Errorf("parse event: %w", err)
	}

	return &WebhookEvent{
		EventID:        eventID,
		EventType:      event.EventType,
		ProviderRef:    event.JobID,
		Payload:        payload,
		ReceivedAt:     time.Now(),
		SignatureValid: true,
	}, nil
}

func (p *SmileIDProvider) ParseResult(event *WebhookEvent) (*VerificationResult, error) {
	var result struct {
		DocumentCountry      string `json:"document_country"`
		DocumentType         string `json:"document_type"`
		AgeEligible          bool   `json:"age_eligible"`
		DocumentCheckResult  string `json:"document_check_result"`
		LivenessResult       string `json:"liveness_result"`
		FaceMatchResult      string `json:"face_match_result"`
		DuplicateCheckResult string `json:"duplicate_check_result"`
		ResultCode           string `json:"result_code"`
		VerifiedAt           string `json:"verified_at"`
	}

	if err := json.Unmarshal(event.Payload, &result); err != nil {
		return nil, fmt.Errorf("parse result: %w", err)
	}

	verificationResult := &VerificationResult{
		DocumentCountry:      result.DocumentCountry,
		DocumentType:         result.DocumentType,
		AgeEligible:          result.AgeEligible,
		DocumentCheckResult:  result.DocumentCheckResult,
		LivenessResult:       result.LivenessResult,
		FaceMatchResult:      result.FaceMatchResult,
		DuplicateCheckResult: result.DuplicateCheckResult,
		ProviderResultCode:   result.ResultCode,
	}

	if result.VerifiedAt != "" {
		if t, err := time.Parse(time.RFC3339, result.VerifiedAt); err == nil {
			verificationResult.VerifiedAt = &t
		}
	}

	return verificationResult, nil
}

func (p *SmileIDProvider) RequestDeletion(ctx context.Context, providerReference string) error {
	req, err := http.NewRequestWithContext(ctx, "DELETE", fmt.Sprintf("%s/v1/job/%s", p.config.BaseURL, providerReference), nil)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+p.config.APIKey)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("do request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("provider error: %s - %s", resp.Status, string(body))
	}

	return nil
}

func (p *SmileIDProvider) generateSignature(payload string) string {
	message := payload + p.config.APISecret
	h := hmac.New(sha256.New, []byte(p.config.APISecret))
	h.Write([]byte(message))
	return hex.EncodeToString(h.Sum(nil))
}

func (p *SmileIDProvider) generateWebhookSignature(payload, timestamp string) string {
	message := payload + timestamp + p.config.WebhookSecret
	h := hmac.New(sha256.New, []byte(p.config.WebhookSecret))
	h.Write([]byte(message))
	return hex.EncodeToString(h.Sum(nil))
}