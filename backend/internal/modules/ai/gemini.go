package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// GeminiProvider adapts Google's generateContent API to the internal provider
// port without putting credentials in URLs or leaking provider response bodies.
type GeminiProvider struct {
	cfg    HTTPProviderConfig
	client *http.Client
	cb     *CircuitBreaker
}

// NewGeminiProvider creates a Gemini provider client.
func NewGeminiProvider(cfg HTTPProviderConfig) (*GeminiProvider, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, fmt.Errorf("ai: Gemini API key is required")
	}
	if err := validateProviderURL(cfg.BaseURL); err != nil {
		return nil, err
	}
	if cfg.MaxRetries < 0 {
		return nil, fmt.Errorf("ai: max retries must not be negative")
	}
	if cfg.MaxRetries == 0 {
		cfg.MaxRetries = 3
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.RetryBaseDelay <= 0 {
		cfg.RetryBaseDelay = 500 * time.Millisecond
	}
	if cfg.CircuitBreaker == nil {
		cfg.CircuitBreaker = NewCircuitBreaker(DefaultCircuitBreakerConfig())
	}
	return &GeminiProvider{
		cfg: cfg,
		client: &http.Client{
			Timeout: cfg.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		cb: cfg.CircuitBreaker,
	}, nil
}

func (p *GeminiProvider) ProviderKey() string { return "gemini" }

// Forecast calls Gemini with a bounded retry policy and provider circuit breaker.
func (p *GeminiProvider) Forecast(ctx context.Context, input ForecastInput) (ForecastOutput, ProviderUsage, error) {
	if strings.TrimSpace(input.ModelName) == "" {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorInvalidReq, Message: "model name is required",
		}
	}
	if !p.cb.Allow() {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorCircuitOpen, Message: "provider circuit breaker is open",
		}
	}

	started := time.Now()
	var lastErr error
	for attempt := 0; attempt <= p.cfg.MaxRetries; attempt++ {
		if attempt > 0 {
			delay := p.cfg.RetryBaseDelay * time.Duration(1<<uint(attempt-1))
			if delay > 10*time.Second {
				delay = 10 * time.Second
			}
			if pe, ok := lastErr.(*ProviderError); ok && pe.RetryAfter > 0 {
				delay = pe.RetryAfter
				if delay > 30*time.Second {
					delay = 30 * time.Second
				}
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ForecastOutput{}, ProviderUsage{}, ctx.Err()
			case <-timer.C:
			}
		}

		output, usage, err := p.doRequest(ctx, input)
		if err == nil {
			p.cb.RecordSuccess()
			usage.LatencyMs = time.Since(started).Milliseconds()
			return output, usage, nil
		}
		lastErr = err
		pe, ok := err.(*ProviderError)
		if !ok || !pe.Retryable || attempt == p.cfg.MaxRetries {
			p.cb.RecordFailure()
			return ForecastOutput{}, ProviderUsage{}, err
		}
	}
	p.cb.RecordFailure()
	return ForecastOutput{}, ProviderUsage{}, lastErr
}

func (p *GeminiProvider) doRequest(ctx context.Context, input ForecastInput) (ForecastOutput, ProviderUsage, error) {
	endpoint := strings.TrimRight(p.cfg.BaseURL, "/") +
		"/models/" + url.PathEscape(input.ModelName) + ":generateContent"
	body, err := json.Marshal(struct {
		SystemInstruction struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"systemInstruction"`
		Contents []struct {
			Role  string `json:"role"`
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"contents"`
		GenerationConfig struct {
			Temperature     float64 `json:"temperature"`
			MaxOutputTokens int     `json:"maxOutputTokens"`
			ResponseMIME    string  `json:"responseMimeType"`
		} `json:"generationConfig"`
	}{
		SystemInstruction: struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		}{Parts: []struct {
			Text string `json:"text"`
		}{{Text: input.SystemPrompt}}},
		Contents: []struct {
			Role  string `json:"role"`
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		}{{Role: "user", Parts: []struct {
			Text string `json:"text"`
		}{{Text: input.UserPrompt}}}},
		GenerationConfig: struct {
			Temperature     float64 `json:"temperature"`
			MaxOutputTokens int     `json:"maxOutputTokens"`
			ResponseMIME    string  `json:"responseMimeType"`
		}{Temperature: input.Temperature, MaxOutputTokens: input.MaxOutputTokens, ResponseMIME: "application/json"},
	})
	if err != nil {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorParse, Message: "failed to marshal request body",
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorNetwork, Message: "failed to create request",
		}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", p.cfg.APIKey)
	resp, err := p.client.Do(req)
	if err != nil {
		class := ProviderErrorNetwork
		if ctx.Err() != nil {
			class = ProviderErrorTimeout
		}
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: class, Message: "network error contacting provider", Retryable: ctx.Err() == nil,
		}
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorNetwork, Message: "failed to read provider response", Retryable: true,
		}
	}
	if len(respBody) > 1<<20 {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorParse, Message: "provider response exceeds size limit",
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ForecastOutput{}, ProviderUsage{}, classifyHTTPError(resp.StatusCode, respBody, resp.Header)
	}

	var response struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int64 `json:"promptTokenCount"`
			CandidatesTokenCount int64 `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(respBody, &response); err != nil {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorParse, Message: "failed to parse provider response",
		}
	}
	if len(response.Candidates) == 0 {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorParse, Message: "provider returned no candidates",
		}
	}
	var content strings.Builder
	for _, part := range response.Candidates[0].Content.Parts {
		content.WriteString(part.Text)
	}
	if strings.TrimSpace(content.String()) == "" {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorParse, Message: "provider returned empty content",
		}
	}
	inputTokens := response.UsageMetadata.PromptTokenCount
	outputTokens := response.UsageMetadata.CandidatesTokenCount
	if inputTokens < 0 || outputTokens < 0 {
		return ForecastOutput{}, ProviderUsage{}, &ProviderError{
			Class: ProviderErrorParse, Message: "provider returned invalid token usage",
		}
	}
	output := ForecastOutput{
		Content: content.String(), InputTokens: inputTokens, OutputTokens: outputTokens,
		FinishReason: response.Candidates[0].FinishReason,
	}
	usage := ProviderUsage{
		InputTokens: inputTokens, OutputTokens: outputTokens,
		CostMicros: CostMicrosUSD(int64(p.cfg.CostPerInputToken)*inputTokens +
			int64(p.cfg.CostPerOutputToken)*outputTokens),
	}
	return output, usage, nil
}
