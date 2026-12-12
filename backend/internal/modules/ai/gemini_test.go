package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGeminiProviderUsesGenerateContentAndMapsUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1beta/models/gemini-test:generateContent" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
		}
		if r.Header.Get("x-goog-api-key") != "test-key" {
			t.Error("Gemini key was not sent in the API-key header")
		}
		if r.URL.Query().Has("key") {
			t.Error("Gemini key must not be sent in the URL")
		}
		var request struct {
			Contents []struct {
				Role string `json:"role"`
			} `json:"contents"`
			GenerationConfig struct {
				ResponseMIME string `json:"responseMimeType"`
			} `json:"generationConfig"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if len(request.Contents) != 1 || request.Contents[0].Role != "user" {
			t.Errorf("unexpected Gemini contents: %+v", request.Contents)
		}
		if request.GenerationConfig.ResponseMIME != "application/json" {
			t.Errorf("response MIME type = %q", request.GenerationConfig.ResponseMIME)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"candidates":[{"content":{"parts":[{"text":"[{\"forecast_date\":\"2026-01-01\"}]"}]},"finishReason":"STOP"}],
			"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":7}
		}`))
	}))
	defer server.Close()

	provider, err := NewProvider(ProviderConfig{
		ProviderKey: "gemini",
		BaseURL:     server.URL + "/v1beta",
		APIKey:      "test-key",
		ModelName:   "gemini-test",
		MaxRetries:  1,
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	output, usage, err := provider.Forecast(context.Background(), ForecastInput{
		ModelName: "gemini-test", SystemPrompt: "system", UserPrompt: "user",
		MaxOutputTokens: 100, Temperature: 0.2,
	})
	if err != nil {
		t.Fatalf("forecast: %v", err)
	}
	if output.Content != `[{"forecast_date":"2026-01-01"}]` {
		t.Fatalf("content = %q", output.Content)
	}
	if usage.InputTokens != 12 || usage.OutputTokens != 7 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestGeminiProviderDoesNotExposeProviderErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"secret tenant data"}}`, http.StatusBadRequest)
	}))
	defer server.Close()

	provider, err := NewGeminiProvider(HTTPProviderConfig{
		BaseURL: server.URL, APIKey: "test-key", MaxRetries: 1,
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	_, _, err = provider.Forecast(context.Background(), ForecastInput{
		ModelName: "gemini-test", SystemPrompt: "system", UserPrompt: "user",
		MaxOutputTokens: 10,
	})
	if err == nil || strings.Contains(err.Error(), "secret tenant data") {
		t.Fatalf("provider error leaked response body: %v", err)
	}
}

func TestProviderFactoryRejectsUnimplementedProvider(t *testing.T) {
	_, err := NewProvider(ProviderConfig{
		ProviderKey: "anthropic", BaseURL: "https://example.com", APIKey: "test-key",
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported provider") {
		t.Fatalf("unexpected error: %v", err)
	}
}
