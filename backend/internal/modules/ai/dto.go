package ai

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// HorizonDays allow-list per contract section6.3.
const (
	MinForecastHistoryDays = 30
	MaxForecastHistoryDays = 730
	MaxHorizonDays         = 90
)

var allowedHorizons = []int{7, 14, 30, 60, 90}

// ForecastRequestBase holds common request fields for all forecast types.
type ForecastRequestBase struct {
	From        string     `json:"from"        validate:"required"`
	To          string     `json:"to"          validate:"required"`
	HorizonDays int        `json:"horizon_days" validate:"required,gt=0"`
	Scope       ScopeType  `json:"scope"       validate:"required"`
	BranchID    *uuid.UUID `json:"branch_id"   validate:"omitempty"`
	MedicineID  *uuid.UUID `json:"medicine_id" validate:"omitempty"`
}

func (r *ForecastRequestBase) Validate() error {
	if r == nil {
		return errors.New("forecast request is required")
	}
	if !r.Scope.Valid() {
		return errors.New("scope must be one of: org, branch, warehouse, medicine")
	}
	if r.Scope == ScopeBranch && (r.BranchID == nil || *r.BranchID == uuid.Nil) {
		return errors.New("branch_id is required for branch scope")
	}
	if r.Scope == ScopeMedicine && (r.MedicineID == nil || *r.MedicineID == uuid.Nil) {
		return errors.New("medicine_id is required for medicine scope")
	}
	if r.HorizonDays <= 0 || r.HorizonDays > MaxHorizonDays {
		return fmt.Errorf("horizon_days must be between 1 and %d", MaxHorizonDays)
	}
	if !containsInt(allowedHorizons, r.HorizonDays) {
		return fmt.Errorf("horizon_days must be one of: %v", allowedHorizons)
	}
	from, err := time.Parse("2006-01-02", strings.TrimSpace(r.From))
	if err != nil {
		return errors.New("from must be a valid date (YYYY-MM-DD)")
	}
	to, err := time.Parse("2006-01-02", strings.TrimSpace(r.To))
	if err != nil {
		return errors.New("to must be a valid date (YYYY-MM-DD)")
	}
	if !from.Before(to) {
		return errors.New("from must be earlier than to")
	}
	days := int(to.Sub(from).Hours() / 24)
	if days < MinForecastHistoryDays {
		return fmt.Errorf("historical window must be at least %d days", MinForecastHistoryDays)
	}
	if days > MaxForecastHistoryDays {
		return fmt.Errorf("historical window must not exceed %d days", MaxForecastHistoryDays)
	}
	if from.After(time.Now().UTC()) {
		return errors.New("from must not be in the future")
	}
	return nil
}

// DemandForecastRequest is the body of POST /ai/forecast/demand.
type DemandForecastRequest struct {
	ForecastRequestBase
}

// RestockForecastRequest is the body of POST /ai/forecast/restock.
// Only scope/horizon controls are accepted; authoritative stock data is
// server-derived (contract section6.3).
type RestockForecastRequest struct {
	ForecastRequestBase
}

// BusinessSummaryForecastRequest is the body of POST /ai/forecast/business.
type BusinessSummaryForecastRequest struct {
	ForecastRequestBase
}

// ProductMixForecastRequest is the body of POST /ai/forecast/product-mix.
type ProductMixForecastRequest struct {
	ForecastRequestBase
}

// CancelRunRequest is the body of POST /ai/runs/{run_id}/cancel.
type CancelRunRequest struct {
	Reason string `json:"reason" validate:"omitempty,max=500"`
}

// ReviewRecommendationRequest is the body of POST /ai/recommendations/{id}/reviews.
type ReviewRecommendationRequest struct {
	Decision ReviewDecisionType `json:"decision" validate:"required"`
	Reason   *string            `json:"reason"    validate:"omitempty,max=1000"`
}

func (r *ReviewRecommendationRequest) Validate() error {
	if r == nil {
		return errors.New("review request is required")
	}
	if !r.Decision.Valid() {
		return errors.New("decision must be one of: accepted, rejected, deferred")
	}
	if r.Decision == ReviewDecisionReject && (r.Reason == nil || strings.TrimSpace(*r.Reason) == "") {
		return errors.New("reason is required for rejection")
	}
	return nil
}

func (d ReviewDecisionType) Valid() bool {
	switch d {
	case ReviewDecisionAccept, ReviewDecisionReject, ReviewDecisionDefer:
		return true
	default:
		return false
	}
}

// UpdateBudgetRequest is the body of PUT /ai/budget.
type UpdateBudgetRequest struct {
	BudgetPeriod time.Time     `json:"budget_period" validate:"required"`
	LimitMicros  CostMicrosUSD `json:"limit_micros"  validate:"gte=0"`
}

func (r *UpdateBudgetRequest) Validate() error {
	if r == nil {
		return errors.New("budget request is required")
	}
	if r.BudgetPeriod.IsZero() {
		return errors.New("budget_period is required")
	}
	if r.LimitMicros < 0 {
		return errors.New("limit_micros must be non-negative")
	}
	return nil
}

// ListForecastsQuery is the query for GET /ai/forecasts.
type ListForecastsQuery struct {
	ForecastType *ForecastType `form:"forecast_type"`
	BranchID     *uuid.UUID    `form:"branch_id"`
	MedicineID   *uuid.UUID    `form:"medicine_id"`
	Status       *RunStatus    `form:"status"`
	From         string        `form:"from"`
	To           string        `form:"to"`
	Page         int           `form:"page"`
	PageSize     int           `form:"page_size"`
}

func (q *ListForecastsQuery) Normalize() {
	if q == nil {
		return
	}
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 {
		q.PageSize = 20
	}
	if q.PageSize > 100 {
		q.PageSize = 100
	}
}

func (q *ListForecastsQuery) Validate() error {
	if q == nil {
		return errors.New("query is required")
	}
	if q.ForecastType != nil && !q.ForecastType.Valid() {
		return errors.New("invalid forecast_type")
	}
	if q.Status != nil && !q.Status.Valid() {
		return errors.New("invalid status")
	}
	if q.BranchID != nil && *q.BranchID == uuid.Nil {
		return errors.New("branch_id must be a valid non-nil UUID")
	}
	if q.MedicineID != nil && *q.MedicineID == uuid.Nil {
		return errors.New("medicine_id must be a valid non-nil UUID")
	}
	return nil
}

// ListRecommendationsQuery is the query for GET /ai/recommendations.
type ListRecommendationsQuery struct {
	Kind       *RecommendationKind   `form:"kind"`
	Status     *RecommendationStatus `form:"status"`
	BranchID   *uuid.UUID            `form:"branch_id"`
	MedicineID *uuid.UUID            `form:"medicine_id"`
	Page       int                   `form:"page"`
	PageSize   int                   `form:"page_size"`
}

func (q *ListRecommendationsQuery) Normalize() {
	if q == nil {
		return
	}
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 {
		q.PageSize = 20
	}
	if q.PageSize > 100 {
		q.PageSize = 100
	}
}

// --- Response DTOs ---

// QueuedRunResponse is returned when a forecast request is accepted (202).
type QueuedRunResponse struct {
	RunID        uuid.UUID    `json:"run_id"`
	Status       RunStatus    `json:"status"`
	ForecastType ForecastType `json:"forecast_type"`
	CreatedAt    time.Time    `json:"created_at"`
	StatusURL    string       `json:"status_url"`
}

// RunStatusResponse is returned by GET /ai/runs/{run_id}.
type RunStatusResponse struct {
	RunID               uuid.UUID     `json:"run_id"`
	Status              RunStatus     `json:"status"`
	ForecastType        ForecastType  `json:"forecast_type"`
	CreatedAt           time.Time     `json:"created_at"`
	Progress            int           `json:"progress"` // coarse 0-100
	AttemptCount        int           `json:"attempt_count"`
	StartedAt           *time.Time    `json:"started_at,omitempty"`
	FinishedAt          *time.Time    `json:"finished_at,omitempty"`
	ErrorCode           *string       `json:"error_code,omitempty"`
	ErrorMessage        *string       `json:"error_message,omitempty"`
	EstimatedCostMicros CostMicrosUSD `json:"estimated_cost_micros"`
	ActualCostMicros    CostMicrosUSD `json:"actual_cost_micros"`
	InputTokens         *int64        `json:"input_tokens,omitempty"`
	OutputTokens        *int64        `json:"output_tokens,omitempty"`
}

// ForecastPointResponse is one forecast output row in a completed result.
type ForecastPointResponse struct {
	BranchID         *uuid.UUID `json:"branch_id,omitempty"`
	WarehouseID      *uuid.UUID `json:"warehouse_id,omitempty"`
	MedicineID       *uuid.UUID `json:"medicine_id,omitempty"`
	ForecastDate     string     `json:"forecast_date"`
	PredictedUnits   string     `json:"predicted_units"` // Decimal as string
	LowerBound       *string    `json:"lower_bound,omitempty"`
	UpperBound       *string    `json:"upper_bound,omitempty"`
	ConfidenceLevel  *string    `json:"confidence_level,omitempty"`
	ConfidenceMethod *string    `json:"confidence_method,omitempty"`
	UnitCode         string     `json:"unit_code"`
	PredictedRevenue *string    `json:"predicted_revenue,omitempty"`
	CurrencyCode     *string    `json:"currency_code,omitempty"`
}

// FreshnessMetadata discloses projection/forecast freshness.
type FreshnessMetadata struct {
	GeneratedAt         time.Time  `json:"generated_at"`
	DataAsOf            *time.Time `json:"data_as_of,omitempty"`
	FreshnessLagSeconds *int64     `json:"freshness_lag_seconds,omitempty"`
	ProjectionVersion   string     `json:"projection_version,omitempty"`
	SourceStatus        string     `json:"source_status,omitempty"`
	Timezone            string     `json:"timezone"`
	Currency            string     `json:"currency,omitempty"`
}

// ForecastResultResponse is returned by GET /ai/runs/{run_id}/result.
type ForecastResultResponse struct {
	RunID                uuid.UUID               `json:"run_id"`
	Status               RunStatus               `json:"status"`
	ForecastType         ForecastType            `json:"forecast_type"`
	Scope                ScopeType               `json:"scope"`
	BranchID             *uuid.UUID              `json:"branch_id,omitempty"`
	MedicineID           *uuid.UUID              `json:"medicine_id,omitempty"`
	PeriodFrom           string                  `json:"period_from"`
	PeriodTo             string                  `json:"period_to"`
	HorizonDays          int                     `json:"horizon_days"`
	ModelName            string                  `json:"model_name"`
	ModelVersion         string                  `json:"model_version"`
	ProviderKey          string                  `json:"provider_key"`
	FeatureSchemaVersion string                  `json:"feature_schema_version"`
	DataCutoffAt         *time.Time              `json:"data_cutoff_at,omitempty"`
	SourceWatermarks     JSONPayload             `json:"source_watermarks,omitempty"`
	ForecastPoints       []ForecastPointResponse `json:"forecast_points"`
	PredictionInterval   string                  `json:"prediction_interval,omitempty"`
	ConfidenceMethod     string                  `json:"confidence_method,omitempty"`
	Warnings             []string                `json:"warnings,omitempty"`
	Limitations          []string                `json:"limitations,omitempty"`
	GeneratedAt          time.Time               `json:"generated_at"`
	ExpiresAt            *time.Time              `json:"expires_at,omitempty"`
	Freshness            FreshnessMetadata       `json:"freshness"`
	InputTokens          *int64                  `json:"input_tokens,omitempty"`
	OutputTokens         *int64                  `json:"output_tokens,omitempty"`
	EstimatedCostMicros  CostMicrosUSD           `json:"estimated_cost_micros"`
	ActualCostMicros     CostMicrosUSD           `json:"actual_cost_micros"`
}

// ForecastListItem is one item in the forecast history list.
type ForecastListItem struct {
	RunID        uuid.UUID    `json:"run_id"`
	ForecastType ForecastType `json:"forecast_type"`
	Status       RunStatus    `json:"status"`
	Scope        ScopeType    `json:"scope"`
	BranchID     *uuid.UUID   `json:"branch_id,omitempty"`
	MedicineID   *uuid.UUID   `json:"medicine_id,omitempty"`
	PeriodFrom   string       `json:"period_from"`
	PeriodTo     string       `json:"period_to"`
	HorizonDays  int          `json:"horizon_days"`
	ModelName    string       `json:"model_name"`
	ModelVersion string       `json:"model_version"`
	CreatedAt    time.Time    `json:"created_at"`
	ExpiresAt    *time.Time   `json:"expires_at,omitempty"`
}

// RecommendationResponse is the DTO for a recommendation.
type RecommendationResponse struct {
	ID               uuid.UUID            `json:"id"`
	RunID            uuid.UUID            `json:"run_id"`
	Kind             RecommendationKind   `json:"kind"`
	BranchID         *uuid.UUID           `json:"branch_id,omitempty"`
	WarehouseID      *uuid.UUID           `json:"warehouse_id,omitempty"`
	MedicineID       *uuid.UUID           `json:"medicine_id,omitempty"`
	ProposedQuantity *string              `json:"proposed_quantity,omitempty"` // Decimal as string
	UnitCode         *string              `json:"unit_code,omitempty"`
	RationaleCode    string               `json:"rationale_code"`
	RationaleText    string               `json:"rationale_text"`
	ConfidenceClass  *string              `json:"confidence_class,omitempty"`
	Evidence         JSONPayload          `json:"evidence,omitempty"`
	ExpiresAt        *time.Time           `json:"expires_at,omitempty"`
	Status           RecommendationStatus `json:"status"`
	Version          int64                `json:"version"`
	CreatedAt        time.Time            `json:"created_at"`
	UpdatedAt        time.Time            `json:"updated_at"`
}

// ReviewDecisionResponse is the DTO for a review decision.
type ReviewDecisionResponse struct {
	ID                    uuid.UUID          `json:"id"`
	RecommendationID      uuid.UUID          `json:"recommendation_id"`
	ReviewerID            uuid.UUID          `json:"reviewer_id"`
	Decision              ReviewDecisionType `json:"decision"`
	Reason                *string            `json:"reason,omitempty"`
	RecommendationVersion int64              `json:"recommendation_version"`
	CreatedAt             time.Time          `json:"created_at"`
}

// BudgetResponse is the DTO for GET /ai/budget.
type BudgetResponse struct {
	OrganizationID  uuid.UUID     `json:"organization_id"`
	BudgetPeriod    string        `json:"budget_period"`
	LimitMicros     CostMicrosUSD `json:"limit_micros"`
	ReservedMicros  CostMicrosUSD `json:"reserved_micros"`
	SpentMicros     CostMicrosUSD `json:"spent_micros"`
	RemainingMicros CostMicrosUSD `json:"remaining_micros"`
	Version         int64         `json:"version"`
	UpdatedAt       time.Time     `json:"updated_at"`
}

// ModelDefinitionResponse is the DTO for listing model definitions.
type ModelDefinitionResponse struct {
	ID                   uuid.UUID    `json:"id"`
	Code                 string       `json:"code"`
	Version              string       `json:"version"`
	Capability           ForecastType `json:"capability"`
	ProviderKey          string       `json:"provider_key"`
	ModelName            string       `json:"model_name"`
	InputSchemaVersion   string       `json:"input_schema_version"`
	OutputSchemaVersion  string       `json:"output_schema_version"`
	FeatureSchemaVersion string       `json:"feature_schema_version"`
	IsEnabled            bool         `json:"is_enabled"`
	CreatedAt            time.Time    `json:"created_at"`
	UpdatedAt            time.Time    `json:"updated_at"`
}

// Valid reports whether the RunStatus is a known value.
func (s RunStatus) Valid() bool {
	switch s {
	case RunStatusQueued, RunStatusPreparingFeatures, RunStatusRunning,
		RunStatusValidating, RunStatusSucceeded, RunStatusSucceededFallback,
		RunStatusFailed, RunStatusCancelRequested, RunStatusCancelled,
		RunStatusExpired:
		return true
	default:
		return false
	}
}

// Valid reports whether the RecommendationStatus is a known value.
func (s RecommendationStatus) Valid() bool {
	switch s {
	case RecommendationPendingReview, RecommendationAccepted, RecommendationRejected,
		RecommendationDeferred, RecommendationExpired, RecommendationSuperseded:
		return true
	default:
		return false
	}
}

// containsInt reports whether val is in slice.
func containsInt(slice []int, val int) bool {
	for _, v := range slice {
		if v == val {
			return true
		}
	}
	return false
}
