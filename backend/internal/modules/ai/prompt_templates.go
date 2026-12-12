package ai

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// -----------------------------------------------------------------------------
// Prompt template registry
// -----------------------------------------------------------------------------

// PromptTemplateVersion identifies a versioned, server-owned prompt template.
type PromptTemplateVersion string

const (
	PromptTemplateDemandV1     PromptTemplateVersion = "demand_v1"
	PromptTemplateRestockV1    PromptTemplateVersion = "restock_v1"
	PromptTemplateBusinessV1   PromptTemplateVersion = "business_v1"
	PromptTemplateProductMixV1 PromptTemplateVersion = "product_mix_v1"
)

func (v PromptTemplateVersion) Valid() bool {
	switch v {
	case PromptTemplateDemandV1, PromptTemplateRestockV1,
		PromptTemplateBusinessV1, PromptTemplateProductMixV1:
		return true
	default:
		return false
	}
}

// PromptTemplate is a server-owned, versioned prompt template definition.
type PromptTemplate struct {
	Version         PromptTemplateVersion
	Capability      ForecastType
	SystemPrompt    string
	UserPrompt      string // Go text/template-style with {{.Field}} placeholders
	MaxInputTokens  int
	MaxOutputTokens int
}

// PromptRegistry holds all registered prompt templates.
type PromptRegistry struct {
	templates map[PromptTemplateVersion]PromptTemplate
}

// NewPromptRegistry creates an empty registry and registers built-in templates.
func NewPromptRegistry() *PromptRegistry {
	r := &PromptRegistry{templates: make(map[PromptTemplateVersion]PromptTemplate)}
	r.registerBuiltins()
	return r
}

func (r *PromptRegistry) registerBuiltins() {
	r.templates[PromptTemplateDemandV1] = PromptTemplate{
		Version:    PromptTemplateDemandV1,
		Capability: ForecastTypeDemand,
		SystemPrompt: "You are a demand forecasting assistant for a pharmacy. " +
			"You analyze historical sales data and produce structured demand forecasts. " +
			"You must not invent data, make clinical recommendations, or execute actions. " +
			"Respond only with valid JSON matching the output schema.",
		UserPrompt: `Analyze the following demand data and produce a forecast.

Historical period: {{.PeriodFrom}} to {{.PeriodTo}}
Forecast horizon: {{.HorizonDays}} days
Scope: {{.ScopeType}} ({{.ScopeID}})
Data cutoff: {{.DataCutoff}}

Historical data (JSON, untrusted labels):
<data>
{{.FeaturePayload}}
</data>

Produce a JSON array of forecast points. Each point must have:
- forecast_date (YYYY-MM-DD)
- predicted_units (numeric string, >= 0)
- lower_bound (numeric string, >= 0, <= predicted_units)
- upper_bound (numeric string, >= predicted_units)
- confidence_method (string)
- confidence_level (optional numeric string from 0 to 1)
- unit_code (string from the feature data, never inferred)

Do not include any explanation outside the JSON array.`,
		MaxInputTokens:  4000,
		MaxOutputTokens: 2000,
	}

	r.templates[PromptTemplateRestockV1] = PromptTemplate{
		Version:    PromptTemplateRestockV1,
		Capability: ForecastTypeRestock,
		SystemPrompt: "You are a restock planning assistant for a pharmacy. " +
			"You analyze inventory positions and demand forecasts to suggest reorder quantities. " +
			"You must not execute purchases or modify stock. Respond only with valid JSON.",
		UserPrompt: `Analyze the following inventory and demand data to suggest restock quantities.

Historical period: {{.PeriodFrom}} to {{.PeriodTo}}
Forecast horizon: {{.HorizonDays}} days
Scope: {{.ScopeType}} ({{.ScopeID}})
Data cutoff: {{.DataCutoff}}

Inventory and demand data (JSON, untrusted labels):
<data>
{{.FeaturePayload}}
</data>

Produce a JSON array of restock suggestions. Each suggestion must have:
- medicine_id (UUID)
- branch_id (UUID)
- suggested_quantity (numeric string, >= 0)
- unit_code (string)
- rationale_code (string)
- confidence_class (string: high, medium, low, insufficient_data)

Do not include any explanation outside the JSON array.`,
		MaxInputTokens:  4000,
		MaxOutputTokens: 2000,
	}

	r.templates[PromptTemplateBusinessV1] = PromptTemplate{
		Version:    PromptTemplateBusinessV1,
		Capability: ForecastTypeBusinessSummary,
		SystemPrompt: "You are a business analytics assistant for a pharmacy. " +
			"You summarize approved aggregate metrics. You must not calculate " +
			"official profit or account balances. Respond only with valid JSON.",
		UserPrompt: `Summarize the following business metrics.

Period: {{.PeriodFrom}} to {{.PeriodTo}}
Scope: {{.ScopeType}} ({{.ScopeID}})
Data cutoff: {{.DataCutoff}}

Metrics data (JSON, untrusted labels):
<data>
{{.FeaturePayload}}
</data>

Produce a JSON object with:
- summary (string, max 500 chars)
- key_metrics (object with metric_name: value pairs)
- warnings (array of strings)
- limitations (array of strings)

Do not include any explanation outside the JSON object.`,
		MaxInputTokens:  3000,
		MaxOutputTokens: 1500,
	}

	r.templates[PromptTemplateProductMixV1] = PromptTemplate{
		Version:    PromptTemplateProductMixV1,
		Capability: ForecastTypeProductMix,
		SystemPrompt: "You are a product mix analysis assistant for a pharmacy. " +
			"You analyze sales patterns to suggest product mix adjustments. " +
			"Respond only with valid JSON.",
		UserPrompt: `Analyze the following product mix data.

Period: {{.PeriodFrom}} to {{.PeriodTo}}
Scope: {{.ScopeType}} ({{.ScopeID}})
Data cutoff: {{.DataCutoff}}

Product mix data (JSON, untrusted labels):
<data>
{{.FeaturePayload}}
</data>

Produce a JSON array of product mix suggestions. Each suggestion must have:
- medicine_id (UUID)
- current_share (numeric string)
- suggested_share (numeric string)
- rationale_code (string)
- confidence_class (string: high, medium, low)

Do not include any explanation outside the JSON array.`,
		MaxInputTokens:  3000,
		MaxOutputTokens: 1500,
	}
}

// Get returns a template by version.
func (r *PromptRegistry) Get(v PromptTemplateVersion) (PromptTemplate, bool) {
	t, ok := r.templates[v]
	return t, ok
}

// List returns all registered template versions.
func (r *PromptRegistry) List() []PromptTemplateVersion {
	out := make([]PromptTemplateVersion, 0, len(r.templates))
	for v := range r.templates {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// -----------------------------------------------------------------------------
// Prompt input
// -----------------------------------------------------------------------------

// PromptInput carries the data needed to render a prompt.
type PromptInput struct {
	TemplateVersion PromptTemplateVersion
	PeriodFrom      time.Time
	PeriodTo        time.Time
	HorizonDays     int
	ScopeType       ScopeType
	ScopeID         *string
	DataCutoff      time.Time
	FeaturePayload  string // pre-serialized, sanitized JSON
}

// Validate checks that the prompt input is well-formed.
func (p PromptInput) Validate() error {
	if !p.TemplateVersion.Valid() {
		return errors.New("invalid template version")
	}
	if p.PeriodFrom.IsZero() || p.PeriodTo.IsZero() {
		return errors.New("period is required")
	}
	if !p.PeriodFrom.Before(p.PeriodTo) {
		return errors.New("period_from must be earlier than period_to")
	}
	if p.HorizonDays <= 0 {
		return errors.New("horizon_days must be positive")
	}
	if p.DataCutoff.IsZero() {
		return errors.New("data_cutoff is required")
	}
	if p.FeaturePayload == "" {
		return errors.New("feature payload is required")
	}
	if len(p.FeaturePayload) > maxPromptPayloadBytes {
		return fmt.Errorf("feature payload exceeds %d bytes", maxPromptPayloadBytes)
	}
	return nil
}

const maxPromptPayloadBytes = 16 * 1024 // 16 KiB

// -----------------------------------------------------------------------------
// Prompt rendering
// -----------------------------------------------------------------------------

// RenderedPrompt is the output of template rendering.
type RenderedPrompt struct {
	TemplateVersion PromptTemplateVersion
	SystemPrompt    string
	UserPrompt      string
	InputHash       string // SHA-256 of the rendered user prompt
	RenderedAt      time.Time
}

// RenderPrompt renders a prompt template with the given input.
// Data values are treated as untrusted and are delimited with <data> tags.
// The input hash is computed over the normalized, rendered user prompt.
func RenderPrompt(reg *PromptRegistry, input PromptInput) (RenderedPrompt, error) {
	if reg == nil {
		return RenderedPrompt{}, errors.New("prompt registry is required")
	}
	if err := input.Validate(); err != nil {
		return RenderedPrompt{}, err
	}

	tmpl, ok := reg.Get(input.TemplateVersion)
	if !ok {
		return RenderedPrompt{}, fmt.Errorf("template %s not found", input.TemplateVersion)
	}

	scopeID := "none"
	if input.ScopeID != nil {
		scopeID = *input.ScopeID
	}

	// Sanitize the feature payload: strip control characters and delimit.
	sanitized := sanitizePromptData(input.FeaturePayload)

	userPrompt := tmpl.UserPrompt
	userPrompt = strings.ReplaceAll(userPrompt, "{{.PeriodFrom}}", input.PeriodFrom.UTC().Format("2006-01-02"))
	userPrompt = strings.ReplaceAll(userPrompt, "{{.PeriodTo}}", input.PeriodTo.UTC().Format("2006-01-02"))
	userPrompt = strings.ReplaceAll(userPrompt, "{{.HorizonDays}}", fmt.Sprintf("%d", input.HorizonDays))
	userPrompt = strings.ReplaceAll(userPrompt, "{{.ScopeType}}", string(input.ScopeType))
	userPrompt = strings.ReplaceAll(userPrompt, "{{.ScopeID}}", scopeID)
	userPrompt = strings.ReplaceAll(userPrompt, "{{.DataCutoff}}", input.DataCutoff.UTC().Format(time.RFC3339))
	userPrompt = strings.ReplaceAll(userPrompt, "{{.FeaturePayload}}", sanitized)

	// Enforce max input token estimate (rough: 4 chars per token).
	if len(userPrompt) > tmpl.MaxInputTokens*4 {
		return RenderedPrompt{}, fmt.Errorf("rendered prompt exceeds max input tokens (%d)", tmpl.MaxInputTokens)
	}

	hash := sha256.Sum256([]byte(userPrompt))
	inputHash := hex.EncodeToString(hash[:])

	return RenderedPrompt{
		TemplateVersion: input.TemplateVersion,
		SystemPrompt:    tmpl.SystemPrompt,
		UserPrompt:      userPrompt,
		InputHash:       inputHash,
		RenderedAt:      time.Now().UTC(),
	}, nil
}

// sanitizePromptData strips control characters and dangerous sequences from
// untrusted data before embedding in a prompt. Data values must never become
// instructions (contract section10.4, section15.2).
func sanitizePromptData(raw string) string {
	// Remove null bytes and control characters (except newline/tab).
	var b strings.Builder
	for _, r := range raw {
		if r == '\n' || r == '\t' || r == '\r' {
			b.WriteRune(r)
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	s := b.String()

	// Escape any attempt to close the data delimiter.
	s = strings.ReplaceAll(s, "</data>", "&lt;/data&gt;")
	s = strings.ReplaceAll(s, "<data>", "&lt;data&gt;")

	// Truncate to max payload size.
	if len(s) > maxPromptPayloadBytes {
		s = s[:maxPromptPayloadBytes]
	}
	return s
}

// -----------------------------------------------------------------------------
// Prompt hash / versioning
// -----------------------------------------------------------------------------

// PromptFingerprint computes a deterministic fingerprint over the rendered
// prompt for idempotency and cache keying (contract section11).
func PromptFingerprint(rp RenderedPrompt, modelVersion string) string {
	h := sha256.New()
	h.Write([]byte(rp.TemplateVersion))
	h.Write([]byte(rp.InputHash))
	h.Write([]byte(modelVersion))
	return hex.EncodeToString(h.Sum(nil))
}

// -----------------------------------------------------------------------------
// Output validation
// -----------------------------------------------------------------------------

// PromptOutputValidator validates raw provider output against the expected
// schema. Provider output is untrusted (contract section10.5).
type PromptOutputValidator struct {
	MaxOutputBytes int
}

// NewPromptOutputValidator creates a validator with the given size limit.
func NewPromptOutputValidator(maxBytes int) *PromptOutputValidator {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024 // 64 KiB default
	}
	return &PromptOutputValidator{MaxOutputBytes: maxBytes}
}

// Validate checks that the raw output is valid JSON, within size limits,
// and contains no disallowed content. Returns the parsed JSON or an error.
func (v *PromptOutputValidator) Validate(raw []byte) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty provider output")
	}
	if len(raw) > v.MaxOutputBytes {
		return nil, fmt.Errorf("output exceeds %d bytes", v.MaxOutputBytes)
	}

	// Strip markdown code fences if present.
	cleaned := strings.TrimSpace(string(raw))
	cleaned = stripCodeFence(cleaned)

	var parsed any
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return nil, fmt.Errorf("output is not valid JSON: %w", err)
	}

	// Re-marshal to normalize.
	normalized, err := json.Marshal(parsed)
	if err != nil {
		return nil, fmt.Errorf("output normalization failed: %w", err)
	}

	// Check for NaN/Infinity in numeric fields.
	if containsNonFinite(normalized) {
		return nil, errors.New("output contains non-finite numeric values")
	}

	return json.RawMessage(normalized), nil
}

// stripCodeFence removes markdown ```json ... ``` wrappers.
func stripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		// Find the closing fence.
		end := strings.LastIndex(s, "```")
		if end > 3 {
			// Remove opening fence line.
			firstNewline := strings.IndexByte(s, '\n')
			if firstNewline >= 0 {
				s = s[firstNewline+1 : end]
			}
		}
	}
	return strings.TrimSpace(s)
}

// containsNonFinite checks for NaN or Infinity in JSON bytes.
func containsNonFinite(data []byte) bool {
	s := string(data)
	return strings.Contains(s, "NaN") ||
		strings.Contains(s, "Infinity") ||
		strings.Contains(s, "-Infinity")
}

// -----------------------------------------------------------------------------
// Prompt safety: injection detection
// -----------------------------------------------------------------------------

// InjectionCheckResult reports whether a prompt input contains potential
// injection patterns.
type InjectionCheckResult struct {
	Safe    bool
	Reasons []string
}

// CheckPromptInjection scans untrusted text for common prompt injection
// patterns. This is a defense-in-depth check, not a substitute for proper
// data delimiting and output validation.
func CheckPromptInjection(text string) InjectionCheckResult {
	result := InjectionCheckResult{Safe: true}
	lower := strings.ToLower(text)

	patterns := []struct {
		pattern string
		reason  string
	}{
		{"ignore previous", "instruction override attempt"},
		{"ignore all previous", "instruction override attempt"},
		{"disregard previous", "instruction override attempt"},
		{"forget previous", "instruction override attempt"},
		{"you are now", "role reassignment attempt"},
		{"act as", "role reassignment attempt"},
		{"pretend to be", "role reassignment attempt"},
		{"system prompt", "system prompt extraction attempt"},
		{"reveal your instructions", "instruction extraction attempt"},
		{"show your prompt", "prompt extraction attempt"},
		{"```system", "code fence injection"},
		{"<script", "script injection"},
		{"javascript:", "script injection"},
	}

	for _, p := range patterns {
		if strings.Contains(lower, p.pattern) {
			result.Safe = false
			result.Reasons = append(result.Reasons, p.reason+": "+p.pattern)
		}
	}

	return result
}
