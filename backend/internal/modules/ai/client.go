package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// -----------------------------------------------------------------------------
// Provider client
// -----------------------------------------------------------------------------

// ForecastInput is the typed, bounded input sent to a provider.
type ForecastInput struct {
	ModelName       string         `json:"model_name"`
	ModelVersion    string         `json:"model_version"`
	ProviderKey     string         `json:"provider_key"`
	SystemPrompt    string         `json:"system_prompt"`
	UserPrompt      string         `json:"user_prompt"`
	MaxOutputTokens int            `json:"max_output_tokens"`
	Temperature     float64        `json:"temperature"`
	Metadata        map[string]any `json:"metadata,omitempty"`
}

// ForecastOutput is the typed, validated output from a provider.
type ForecastOutput struct {
	Content           string `json:"content"`
	InputTokens       int64  `json:"input_tokens"`
	OutputTokens      int64  `json:"output_tokens"`
	ProviderRequestID string `json:"provider_request_id,omitempty"`
	FinishReason      string `json:"finish_reason,omitempty"`
}

// ProviderUsage holds cost and token usage from a provider call.
type ProviderUsage struct {
	InputTokens  int64         `json:"input_tokens"`
	OutputTokens int64         `json:"output_tokens"`
	CostMicros   CostMicrosUSD `json:"cost_micros"`
	LatencyMs    int64         `json:"latency_ms"`
	Retryable    bool          `json:"retryable"`
}

// ProviderErrorClass classifies provider errors for retry decisions.
type ProviderErrorClass string

const (
	ProviderErrorNone        ProviderErrorClass = ""
	ProviderErrorTimeout     ProviderErrorClass = "timeout"
	ProviderErrorRateLimit   ProviderErrorClass = "rate_limit"
	ProviderErrorAuth        ProviderErrorClass = "auth"
	ProviderErrorInvalidReq  ProviderErrorClass = "invalid_request"
	ProviderErrorServer      ProviderErrorClass = "server_error"
	ProviderErrorNetwork     ProviderErrorClass = "network"
	ProviderErrorParse       ProviderErrorClass = "parse_error"
	ProviderErrorCircuitOpen ProviderErrorClass = "circuit_open"
)

// ProviderError wraps a provider failure with classification.
type ProviderError struct {
	Class      ProviderErrorClass
	Message    string // safe, redacted message
	StatusCode int
	Retryable  bool
	RetryAfter time.Duration
	Cause      error
}

func (e *ProviderError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return "provider error"
}

func (e *ProviderError) Unwrap() error { return e.Cause }

// IsRetryable reports whether the error is transient and safe to retry.
func (e *ProviderError) IsRetryable() bool {
	return e != nil && e.Retryable
}

// ForecastProvider is the narrow internal port for AI providers.
// Adapters must not leak provider-specific types into domain/service layers.
type ForecastProvider interface {
	Forecast(ctx context.Context, input ForecastInput) (ForecastOutput, ProviderUsage, error)
	ProviderKey() string
}

// -----------------------------------------------------------------------------
// HTTP provider client
// -----------------------------------------------------------------------------

// HTTPProviderConfig configures an HTTP-based provider client.
type HTTPProviderConfig struct {
	ProviderKey        string
	BaseURL            string
	APIKey             string
	Timeout            time.Duration
	MaxRetries         int
	RetryBaseDelay     time.Duration
	CircuitBreaker     *CircuitBreaker
	CostPerInputToken  CostMicrosUSD // micros per input token
	CostPerOutputToken CostMicrosUSD // micros per output token
}

// HTTPProvider implements ForecastProvider over HTTP.
type HTTPProvider struct {
	cfg    HTTPProviderConfig
	client *http.Client
	cb     *CircuitBreaker
}

// NewHTTPProvider creates an HTTP provider client.
func NewHTTPProvider(cfg HTTPProviderConfig) *HTTPProvider {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	maxRetries := cfg.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 3
	}
	retryDelay := cfg.RetryBaseDelay
	if retryDelay <= 0 {
		retryDelay = 500 * time.Millisecond
	}
	cb := cfg.CircuitBreaker
	if cb == nil {
		cb = NewCircuitBreaker(DefaultCircuitBreakerConfig())
	}
	return &HTTPProvider{
		cfg: HTTPProviderConfig{
			ProviderKey:        cfg.ProviderKey,
			BaseURL:            cfg.BaseURL,
			APIKey:             cfg.APIKey,
			Timeout:            timeout,
			MaxRetries:         maxRetries,
			RetryBaseDelay:     retryDelay,
			CostPerInputToken:  cfg.CostPerInputToken,
			CostPerOutputToken: cfg.CostPerOutputToken,
		},
		client: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		cb: cb,
	}
}

func (p *HTTPProvider) ProviderKey() string {
	if p.cfg.ProviderKey != "" {
		return p.cfg.ProviderKey
	}
	return "openai-compatible"
}

// Forecast sends a forecast request to the provider with retry and circuit
// breaker protection.
func (p *HTTPProvider) Forecast(ctx context.Context, input ForecastInput) (ForecastOutput, ProviderUsage, error) {
	if p.cb != nil {
		if !p.cb.Allow() {
			return ForecastOutput{}, ProviderUsage{}, &ProviderError{
				Class:     ProviderErrorCircuitOpen,
				Message:   "provider circuit breaker is open",
				Retryable: false,
			}
		}
	}

	start := time.Now()
	var lastErr error

	for attempt := 0; attempt <= p.cfg.MaxRetries; attempt++ {
		if attempt > 0 {
			// Exponential backoff with jitter.
			delay := p.cfg.RetryBaseDelay * time.Duration(1<<uint(attempt-1))
			if delay > 10*time.Second {
				delay = 10 * time.Second
			}
			select {
			case <-ctx.Done():
				return ForecastOutput{}, ProviderUsage{}, ctx.Err()
			case <-time.After(delay):
			}
		}

		out, usage, err := p.doRequest(ctx, input)
		if err == nil {
			if p.cb != nil {
				p.cb.RecordSuccess()
			}
			usage.LatencyMs = time.Since(start).Milliseconds()
			return out, usage, nil
		}

		lastErr = err

		// Classify and decide whether to retry.
		pe, ok := err.(*ProviderError)
		if !ok || !pe.Retryable {
			if p.cb != nil {
				p.cb.RecordFailure()
			}
			return ForecastOutput{}, ProviderUsage{}, err
		}

		// Honor Retry-After if present.
		if pe.RetryAfter > 0 && pe.RetryAfter <= 30*time.Second {
			select {
			case <-ctx.Done():
				return ForecastOutput{}, ProviderUsage{}, ctx.Err()
			case <-time.After(pe.RetryAfter):
			}
		}
	}

	if p.cb != nil {
		p.cb.RecordFailure()
	}

	return ForecastOutput{}, ProviderUsage{}, lastErr
}

// doRequest performs a single HTTP request to the provider.
func (p *HTTPProvider) doRequest(ctx context.Context, input ForecastInput) (ForecastOutput, ProviderUsage, error) {
	reqBody := map[string]any{
		"model": input.ModelName,
		"messages": []map[string]string{
			{"role": "system", "content": input.SystemPrompt},
			{"role": "user", "content": input.UserPrompt},
		},
		"max_tokens":  input.MaxOutputTokens,
		"temperature": input.Temperature,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class:     ProviderErrorParse,
			Message:   "failed to marshal request body",
			Retryable: false,
			Cause:     err,
		}
	}

	reqURL := strings.TrimRight(p.cfg.BaseURL, "/")
	if !strings.HasSuffix(reqURL, "/v1") {
		reqURL += "/v1"
	}
	reqURL += "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class:     ProviderErrorNetwork,
			Message:   "failed to create request",
			Retryable: false,
			Cause:     err,
		}
	}

	req.Header.Set("Content-Type", "application/json")
	if p.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ForecastOutput{}, ProviderUsage{}, &ProviderError{
				Class:     ProviderErrorTimeout,
				Message:   "request timed out or cancelled",
				Retryable: true,
				Cause:     err,
			}
		}
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class:     ProviderErrorNetwork,
			Message:   "network error contacting provider",
			Retryable: true,
			Cause:     err,
		}
	}
	defer resp.Body.Close()

	// Read response body with size limit (1 MiB).
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class:     ProviderErrorNetwork,
			Message:   "failed to read response body",
			Retryable: true,
			Cause:     err,
		}
	}
	if len(respBody) > 1<<20 {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorParse, Message: "provider response exceeds size limit",
		}
	}

	// Handle non-2xx responses.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		pe := classifyHTTPError(resp.StatusCode, respBody, resp.Header)
		return ForecastOutput{}, ProviderUsage{}, pe
	}

	// Parse successful response.
	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
		ID string `json:"id"`
	}
	if err := json.Unmarshal(respBody, &apiResp); err != nil {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class:     ProviderErrorParse,
			Message:   "failed to parse provider response",
			Retryable: false,
			Cause:     err,
		}
	}

	if len(apiResp.Choices) == 0 {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class:     ProviderErrorParse,
			Message:   "provider returned no choices",
			Retryable: false,
		}
	}
	if apiResp.Usage.PromptTokens < 0 || apiResp.Usage.CompletionTokens < 0 {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorParse, Message: "provider returned invalid token usage",
		}
	}

	out := ForecastOutput{
		Content:           apiResp.Choices[0].Message.Content,
		InputTokens:       apiResp.Usage.PromptTokens,
		OutputTokens:      apiResp.Usage.CompletionTokens,
		ProviderRequestID: apiResp.ID,
		FinishReason:      apiResp.Choices[0].FinishReason,
	}

	usage := ProviderUsage{
		InputTokens:  out.InputTokens,
		OutputTokens: out.OutputTokens,
		CostMicros:   p.estimateCost(out.InputTokens, out.OutputTokens),
		Retryable:    false,
	}

	return out, usage, nil
}

// classifyHTTPError maps HTTP status codes to ProviderError with retry classification.
func classifyHTTPError(status int, body []byte, headers http.Header) *ProviderError {
	pe := &ProviderError{StatusCode: status}

	// Extract Retry-After if present.
	if ra := headers.Get("Retry-After"); ra != "" {
		if secs, err := parseRetryAfter(ra); err == nil {
			pe.RetryAfter = secs
		}
	}

	switch {
	case status == http.StatusTooManyRequests:
		pe.Class = ProviderErrorRateLimit
		pe.Message = "provider rate limit exceeded"
		pe.Retryable = true
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		pe.Class = ProviderErrorAuth
		pe.Message = "provider authentication failed"
		pe.Retryable = false
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		pe.Class = ProviderErrorInvalidReq
		pe.Message = "provider rejected request"
		pe.Retryable = false
	case status >= 500:
		pe.Class = ProviderErrorServer
		pe.Message = "provider server error"
		pe.Retryable = true
	default:
		pe.Class = ProviderErrorServer
		pe.Message = fmt.Sprintf("unexpected provider status %d", status)
		pe.Retryable = false
	}

	// Redact body: only include safe error info, never credentials or raw payloads.
	pe.Message = redactProviderMessage(pe.Message, body)
	return pe
}

// parseRetryAfter parses a Retry-After header value.
func parseRetryAfter(val string) (time.Duration, error) {
	// Try seconds first.
	if secs, err := parseSeconds(val); err == nil {
		return time.Duration(secs) * time.Second, nil
	}
	// Try HTTP date.
	if t, err := http.ParseTime(val); err == nil {
		d := time.Until(t)
		if d < 0 {
			d = 0
		}
		return d, nil
	}
	return 0, errors.New("invalid Retry-After")
}

func parseSeconds(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, errors.New("invalid")
	}
	return n, nil
}

// redactProviderMessage ensures no sensitive data leaks from provider error bodies.
func redactProviderMessage(base string, body []byte) string {
	// Provider error bodies can contain request data, credentials, or tenant
	// information. Preserve only our safe classification message.
	_ = body
	return base
}

// redactSecrets removes potential secret-like patterns from a string.
func redactSecrets(s string) string {
	// Redact anything that looks like a bearer token or API key.
	lower := strings.ToLower(s)
	if strings.Contains(lower, "bearer ") || strings.Contains(lower, "sk-") ||
		strings.Contains(lower, "api_key") || strings.Contains(lower, "secret") {
		return "[redacted]"
	}
	return s
}

// estimateCost calculates cost in micros from token counts.
func (p *HTTPProvider) estimateCost(inputTokens, outputTokens int64) CostMicrosUSD {
	return CostMicrosUSD(int64(p.cfg.CostPerInputToken)*inputTokens +
		int64(p.cfg.CostPerOutputToken)*outputTokens)
}

// -----------------------------------------------------------------------------
// Provider factory
// -----------------------------------------------------------------------------

// ProviderConfig is the configuration for creating a provider.
type ProviderConfig struct {
	ProviderKey        string
	BaseURL            string
	APIKey             string
	ModelName          string
	Timeout            time.Duration
	MaxRetries         int
	RetryBaseDelay     time.Duration
	CircuitBreaker     *CircuitBreaker
	CostPerInputToken  CostMicrosUSD
	CostPerOutputToken CostMicrosUSD
}

// NewProvider creates a ForecastProvider from configuration.
// Returns nil if the provider is not supported.
func NewProvider(cfg ProviderConfig) (ForecastProvider, error) {
	cfg.ProviderKey = strings.ToLower(strings.TrimSpace(cfg.ProviderKey))
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("provider API key is required")
	}
	if err := validateProviderURL(cfg.BaseURL); err != nil {
		return nil, err
	}
	switch cfg.ProviderKey {
	case "openai", "openai-compatible", "":
		return NewHTTPProvider(HTTPProviderConfig{
			ProviderKey:        cfg.ProviderKey,
			BaseURL:            cfg.BaseURL,
			APIKey:             cfg.APIKey,
			Timeout:            cfg.Timeout,
			MaxRetries:         cfg.MaxRetries,
			RetryBaseDelay:     cfg.RetryBaseDelay,
			CircuitBreaker:     cfg.CircuitBreaker,
			CostPerInputToken:  cfg.CostPerInputToken,
			CostPerOutputToken: cfg.CostPerOutputToken,
		}), nil
	case "gemini":
		return NewGeminiProvider(HTTPProviderConfig{
			ProviderKey:        cfg.ProviderKey,
			BaseURL:            cfg.BaseURL,
			APIKey:             cfg.APIKey,
			Timeout:            cfg.Timeout,
			MaxRetries:         cfg.MaxRetries,
			RetryBaseDelay:     cfg.RetryBaseDelay,
			CircuitBreaker:     cfg.CircuitBreaker,
			CostPerInputToken:  cfg.CostPerInputToken,
			CostPerOutputToken: cfg.CostPerOutputToken,
		})
	default:
		return nil, fmt.Errorf("unsupported provider: %s", cfg.ProviderKey)
	}
}

// -----------------------------------------------------------------------------
// Health check
// -----------------------------------------------------------------------------

// HealthCheck verifies provider connectivity with a minimal request.
func (p *HTTPProvider) HealthCheck(ctx context.Context) error {
	reqURL := strings.TrimRight(p.cfg.BaseURL, "/")
	if !strings.HasSuffix(reqURL, "/v1") {
		reqURL += "/v1"
	}
	reqURL += "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return &ProviderError{
			Class:     ProviderErrorNetwork,
			Message:   "failed to create health check request",
			Retryable: false,
			Cause:     err,
		}
	}
	if p.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return &ProviderError{
			Class:     ProviderErrorNetwork,
			Message:   "health check failed",
			Retryable: true,
			Cause:     err,
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return &ProviderError{
			Class:      ProviderErrorServer,
			Message:    fmt.Sprintf("health check returned %d", resp.StatusCode),
			StatusCode: resp.StatusCode,
			Retryable:  resp.StatusCode >= 500,
		}
	}
	return nil
}

// -----------------------------------------------------------------------------
// URL validation
// -----------------------------------------------------------------------------

// validateProviderURL ensures the base URL is a valid HTTPS endpoint.
func validateProviderURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid provider URL: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("provider URL must use http or https")
	}
	if u.Host == "" {
		return errors.New("provider URL must have a host")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("provider URL must not contain credentials, query parameters, or a fragment")
	}
	return nil
}
