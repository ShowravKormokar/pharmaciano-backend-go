// Package ai contains the AI module's persistence/domain models.
//
// IMPORTANT INTEGRATION NOTE:
// This file deliberately uses explicit ID/timestamp fields instead of embedding
// an assumed BaseModel. The repository's actual BaseModel/UUID/JSON conventions
// were not available in the supplied workspace. Before merging, reconcile these
// fields and the UUID import with the existing shared project conventions; do
// not add a second BaseModel or JSONMap if the repository already defines them.
package ai

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Decimal is a base-10 decimal represented as a string so quantities and money
// are not silently rounded through binary floating-point. Persist it in
// PostgreSQL NUMERIC columns. Validate/parse it with the project's established
// decimal package at service/repository boundaries.
type Decimal string

// CostMicrosUSD stores USD cost in integer micro-dollars (1 USD = 1,000,000
// micros). This avoids float64 accounting drift. Convert to/from PostgreSQL
// NUMERIC(20,6) in the repository layer.
type CostMicrosUSD int64

// JSON payloads are normalized, bounded and redacted before persistence.
// Never place provider credentials, raw authorization headers, or unnecessary
// customer/prescription PII in these fields.
type JSONPayload = json.RawMessage

// -----------------------------------------------------------------------------
// Enumerations
// -----------------------------------------------------------------------------

type ForecastType string

const (
	ForecastTypeDemand          ForecastType = "demand"
	ForecastTypeRestock         ForecastType = "restock"
	ForecastTypeBusinessSummary ForecastType = "business_summary"
	ForecastTypeProductMix      ForecastType = "product_mix"
	ForecastTypeExpiryRisk      ForecastType = "expiry_risk" // later capability; enable only when supported
)

func (t ForecastType) Valid() bool {
	switch t {
	case ForecastTypeDemand, ForecastTypeRestock, ForecastTypeBusinessSummary,
		ForecastTypeProductMix, ForecastTypeExpiryRisk:
		return true
	default:
		return false
	}
}

type ScopeType string

const (
	ScopeOrganization ScopeType = "org"
	ScopeBranch       ScopeType = "branch"
	ScopeWarehouse    ScopeType = "warehouse"
	ScopeMedicine     ScopeType = "medicine"
)

func (s ScopeType) Valid() bool {
	switch s {
	case ScopeOrganization, ScopeBranch, ScopeWarehouse, ScopeMedicine:
		return true
	default:
		return false
	}
}

type RunStatus string

const (
	RunStatusQueued            RunStatus = "queued"
	RunStatusPreparingFeatures RunStatus = "preparing_features"
	RunStatusRunning           RunStatus = "running"
	RunStatusValidating        RunStatus = "validating"
	RunStatusSucceeded         RunStatus = "succeeded"
	RunStatusSucceededFallback RunStatus = "succeeded_with_fallback"
	RunStatusFailed            RunStatus = "failed"
	RunStatusCancelRequested   RunStatus = "cancel_requested"
	RunStatusCancelled         RunStatus = "cancelled"
	RunStatusExpired           RunStatus = "expired"
)

func (s RunStatus) Terminal() bool {
	switch s {
	case RunStatusSucceeded, RunStatusSucceededFallback, RunStatusFailed,
		RunStatusCancelled, RunStatusExpired:
		return true
	default:
		return false
	}
}

// CanTransitionTo is the canonical in-memory state transition guard. The
// repository must additionally enforce transitions atomically in SQL using the
// current status and lease generation (this method is not a concurrency guard).
func (s RunStatus) CanTransitionTo(next RunStatus) bool {
	switch s {
	case RunStatusQueued:
		return next == RunStatusPreparingFeatures || next == RunStatusFailed || next == RunStatusCancelRequested
	case RunStatusPreparingFeatures:
		return next == RunStatusRunning || next == RunStatusFailed || next == RunStatusCancelRequested
	case RunStatusRunning:
		return next == RunStatusValidating || next == RunStatusFailed || next == RunStatusCancelRequested
	case RunStatusValidating:
		return next == RunStatusSucceeded || next == RunStatusSucceededFallback || next == RunStatusFailed || next == RunStatusCancelRequested
	case RunStatusCancelRequested:
		return next == RunStatusCancelled
	case RunStatusSucceeded, RunStatusSucceededFallback:
		return next == RunStatusExpired
	default:
		return false
	}
}

type RecommendationKind string

const (
	RecommendationReorder       RecommendationKind = "reorder"
	RecommendationExpiryRisk    RecommendationKind = "expiry_risk"
	RecommendationProductMix    RecommendationKind = "product_mix"
	RecommendationAnomalyReview RecommendationKind = "anomaly_review"
)

func (k RecommendationKind) Valid() bool {
	switch k {
	case RecommendationReorder, RecommendationExpiryRisk, RecommendationProductMix, RecommendationAnomalyReview:
		return true
	default:
		return false
	}
}

type RecommendationStatus string

const (
	RecommendationPendingReview RecommendationStatus = "pending_review"
	RecommendationAccepted      RecommendationStatus = "accepted"
	RecommendationRejected      RecommendationStatus = "rejected"
	RecommendationDeferred      RecommendationStatus = "deferred"
	RecommendationExpired       RecommendationStatus = "expired"
	RecommendationSuperseded    RecommendationStatus = "superseded"
)

type ReviewDecisionType string

const (
	ReviewDecisionAccept ReviewDecisionType = "accepted"
	ReviewDecisionReject ReviewDecisionType = "rejected"
	ReviewDecisionDefer  ReviewDecisionType = "deferred"
)

// -----------------------------------------------------------------------------
// Model registry
// -----------------------------------------------------------------------------

// AIModelDefinition is an allow-listed, versioned model configuration. Provider
// secrets and credentials must live in secret management/configuration, never
// in Policy or any persisted field here.
type AIModelDefinition struct {
	ID                   uuid.UUID    `db:"id" json:"id"`
	Code                 string       `db:"code" json:"code"`
	Version              string       `db:"version" json:"version"`
	Capability           ForecastType `db:"capability" json:"capability"`
	ProviderKey          string       `db:"provider_key" json:"provider_key"`
	ModelName            string       `db:"model_name" json:"model_name"`
	InputSchemaVersion   string       `db:"input_schema_version" json:"input_schema_version"`
	OutputSchemaVersion  string       `db:"output_schema_version" json:"output_schema_version"`
	FeatureSchemaVersion string       `db:"feature_schema_version" json:"feature_schema_version"`
	IsEnabled            bool         `db:"is_enabled" json:"is_enabled"`
	Policy               JSONPayload  `db:"policy_json" json:"policy,omitempty"`
	CreatedAt            time.Time    `db:"created_at" json:"created_at"`
	UpdatedAt            time.Time    `db:"updated_at" json:"updated_at"`
}

// -----------------------------------------------------------------------------
// Immutable feature snapshot and source lineage
// -----------------------------------------------------------------------------

// AIFeatureSnapshot records the exact, tenant-scoped Analytics dataset version
// and feature payload consumed by a run. Once referenced by a run, its content
// and checksum must be immutable.
type AIFeatureSnapshot struct {
	ID                   uuid.UUID   `db:"id" json:"id"`
	OrganizationID       uuid.UUID   `db:"organization_id" json:"organization_id"`
	ScopeType            ScopeType   `db:"scope_type" json:"scope_type"`
	ScopeID              *uuid.UUID  `db:"scope_id" json:"scope_id,omitempty"`
	DatasetName          string      `db:"dataset_name" json:"dataset_name"`
	DatasetVersion       string      `db:"dataset_version" json:"dataset_version"`
	FeatureSchemaVersion string      `db:"feature_schema_version" json:"feature_schema_version"`
	DataCutoffAt         time.Time   `db:"data_cutoff_at" json:"data_cutoff_at"`
	PeriodFrom           time.Time   `db:"period_from" json:"period_from"`
	PeriodTo             time.Time   `db:"period_to" json:"period_to"`
	HorizonDays          int         `db:"horizon_days" json:"horizon_days"`
	SourceWatermarks     JSONPayload `db:"source_watermarks" json:"source_watermarks,omitempty"`
	FeaturePayload       JSONPayload `db:"feature_payload" json:"-"`
	ArtifactKey          *string     `db:"artifact_key" json:"-"` // private object key; never a public URL
	ArtifactVersion      *string     `db:"artifact_version" json:"-"`
	InputChecksum        string      `db:"input_checksum" json:"input_checksum"`
	RowCount             int64       `db:"row_count" json:"row_count"`
	CreatedAt            time.Time   `db:"created_at" json:"created_at"`
	ExpiresAt            *time.Time  `db:"expires_at" json:"expires_at,omitempty"`
}

// -----------------------------------------------------------------------------
// Durable AI run / execution lifecycle
// -----------------------------------------------------------------------------

// AIRun is the durable request and execution record. Forecast output rows are
// stored separately in AIForecast. Provider execution must never occur while a
// database transaction is held open.
type AIRun struct {
	ID                     uuid.UUID     `db:"id" json:"id"`
	OrganizationID         uuid.UUID     `db:"organization_id" json:"organization_id"`
	RequestedBy            uuid.UUID     `db:"requested_by" json:"requested_by"`
	RequestedScopeType     ScopeType     `db:"requested_scope_type" json:"requested_scope_type"`
	RequestedScopeID       *uuid.UUID    `db:"requested_scope_id" json:"requested_scope_id,omitempty"`
	EffectiveScopeSnapshot JSONPayload   `db:"effective_scope_snapshot" json:"effective_scope_snapshot"`
	ForecastType           ForecastType  `db:"forecast_type" json:"forecast_type"`
	PeriodFrom             time.Time     `db:"period_from" json:"period_from"`
	PeriodTo               time.Time     `db:"period_to" json:"period_to"`
	HorizonDays            int           `db:"horizon_days" json:"horizon_days"`
	RequestPayload         JSONPayload   `db:"request_payload" json:"request_payload"`
	FeatureSnapshotID      *uuid.UUID    `db:"feature_snapshot_id" json:"feature_snapshot_id,omitempty"`
	ModelDefinitionID      *uuid.UUID    `db:"model_definition_id" json:"model_definition_id,omitempty"`
	ModelName              string        `db:"model_name" json:"model_name"`
	ModelVersion           string        `db:"model_version" json:"model_version"`
	ProviderKey            string        `db:"provider_key" json:"provider_key"`
	PromptTemplateVersion  *string       `db:"prompt_template_version" json:"prompt_template_version,omitempty"`
	Status                 RunStatus     `db:"status" json:"status"`
	OperationID            uuid.UUID     `db:"operation_id" json:"operation_id"`
	IdempotencyKeyHash     *string       `db:"idempotency_key_hash" json:"-"`
	RequestFingerprint     string        `db:"request_fingerprint" json:"request_fingerprint"`
	AttemptCount           int           `db:"attempt_count" json:"attempt_count"`
	LeaseOwner             *string       `db:"lease_owner" json:"-"`
	LeaseGeneration        int64         `db:"lease_generation" json:"-"`
	LeaseExpiresAt         *time.Time    `db:"lease_expires_at" json:"-"`
	QueuedAt               time.Time     `db:"queued_at" json:"queued_at"`
	StartedAt              *time.Time    `db:"started_at" json:"started_at,omitempty"`
	FinishedAt             *time.Time    `db:"finished_at" json:"finished_at,omitempty"`
	EstimatedCostMicros    CostMicrosUSD `db:"estimated_cost_micros" json:"estimated_cost_micros"`
	ActualCostMicros       CostMicrosUSD `db:"actual_cost_micros" json:"actual_cost_micros"`
	InputTokens            *int64        `db:"tokens_input" json:"tokens_input,omitempty"`
	OutputTokens           *int64        `db:"tokens_output" json:"tokens_output,omitempty"`
	ErrorCode              *string       `db:"error_code" json:"error_code,omitempty"`
	ErrorMessageSafe       *string       `db:"error_message_safe" json:"error_message,omitempty"`
	CreatedAt              time.Time     `db:"created_at" json:"created_at"`
	UpdatedAt              time.Time     `db:"updated_at" json:"updated_at"`
}

// -----------------------------------------------------------------------------
// Forecast output rows
// -----------------------------------------------------------------------------

// AIForecast is one immutable forecast point for a run and business dimension.
// It intentionally does not contain request lifecycle, provider credentials,
// raw prompts, or mutable cache state; those belong to AIRun/model metadata.
type AIForecast struct {
	ID               uuid.UUID  `db:"id" json:"id"`
	OrganizationID   uuid.UUID  `db:"organization_id" json:"organization_id"`
	RunID            uuid.UUID  `db:"run_id" json:"run_id"`
	BranchID         *uuid.UUID `db:"branch_id" json:"branch_id,omitempty"`
	WarehouseID      *uuid.UUID `db:"warehouse_id" json:"warehouse_id,omitempty"`
	MedicineID       *uuid.UUID `db:"medicine_id" json:"medicine_id,omitempty"`
	ForecastDate     time.Time  `db:"forecast_date" json:"forecast_date"`
	PredictedUnits   Decimal    `db:"predicted_units" json:"predicted_units"`
	LowerBound       *Decimal   `db:"lower_bound" json:"lower_bound,omitempty"`
	UpperBound       *Decimal   `db:"upper_bound" json:"upper_bound,omitempty"`
	ConfidenceLevel  *Decimal   `db:"confidence_level" json:"confidence_level,omitempty"`
	ConfidenceMethod *string    `db:"confidence_method" json:"confidence_method,omitempty"`
	UnitCode         string     `db:"unit_code" json:"unit_code"`
	PredictedRevenue *Decimal   `db:"predicted_revenue" json:"predicted_revenue,omitempty"`
	CurrencyCode     *string    `db:"currency_code" json:"currency_code,omitempty"`
	CreatedAt        time.Time  `db:"created_at" json:"created_at"`
}

// -----------------------------------------------------------------------------
// Human-reviewable recommendations (never executable commands)
// -----------------------------------------------------------------------------

// AIRecommendation is a proposal only. Accepting it records a human decision;
// it does not create/approve a Purchase Order or mutate Inventory/Ledger.
type AIRecommendation struct {
	ID               uuid.UUID            `db:"id" json:"id"`
	OrganizationID   uuid.UUID            `db:"organization_id" json:"organization_id"`
	RunID            uuid.UUID            `db:"run_id" json:"run_id"`
	Kind             RecommendationKind   `db:"kind" json:"kind"`
	BranchID         *uuid.UUID           `db:"branch_id" json:"branch_id,omitempty"`
	WarehouseID      *uuid.UUID           `db:"warehouse_id" json:"warehouse_id,omitempty"`
	MedicineID       *uuid.UUID           `db:"medicine_id" json:"medicine_id,omitempty"`
	ProposedQuantity *Decimal             `db:"proposed_quantity" json:"proposed_quantity,omitempty"`
	UnitCode         *string              `db:"unit_code" json:"unit_code,omitempty"`
	RationaleCode    string               `db:"rationale_code" json:"rationale_code"`
	RationaleText    string               `db:"rationale_text" json:"rationale_text"`
	ConfidenceClass  *string              `db:"confidence_class" json:"confidence_class,omitempty"`
	Evidence         JSONPayload          `db:"evidence" json:"evidence,omitempty"`
	ExpiresAt        *time.Time           `db:"expires_at" json:"expires_at,omitempty"`
	Status           RecommendationStatus `db:"status" json:"status"`
	Version          int64                `db:"version" json:"version"` // optimistic concurrency for review/update
	CreatedAt        time.Time            `db:"created_at" json:"created_at"`
	UpdatedAt        time.Time            `db:"updated_at" json:"updated_at"`
}

// AIReviewDecision is append-only evidence of a human review. A later change
// creates another decision row; it must not erase the earlier decision.
type AIReviewDecision struct {
	ID                    uuid.UUID          `db:"id" json:"id"`
	OrganizationID        uuid.UUID          `db:"organization_id" json:"organization_id"`
	RecommendationID      uuid.UUID          `db:"recommendation_id" json:"recommendation_id"`
	ReviewerID            uuid.UUID          `db:"reviewer_id" json:"reviewer_id"`
	Decision              ReviewDecisionType `db:"decision" json:"decision"`
	Reason                *string            `db:"reason" json:"reason,omitempty"`
	RecommendationVersion int64              `db:"recommendation_version" json:"recommendation_version"`
	CreatedAt             time.Time          `db:"created_at" json:"created_at"`
}

// -----------------------------------------------------------------------------
// Atomic organization budget accounting
// -----------------------------------------------------------------------------

// AIBudgetUsage is one organization/budget-period aggregate. Reservation,
// settlement and release must be performed atomically in PostgreSQL and be
// idempotent by run/operation ID. Redis must never be the accounting authority.
type AIBudgetUsage struct {
	OrganizationID    uuid.UUID     `db:"organization_id" json:"organization_id"`
	BudgetPeriod      time.Time     `db:"budget_period" json:"budget_period"` // normalized UTC period start
	LimitMicrosUSD    CostMicrosUSD `db:"limit_cost_micros" json:"limit_cost_micros"`
	ReservedMicrosUSD CostMicrosUSD `db:"reserved_cost_micros" json:"reserved_cost_micros"`
	SpentMicrosUSD    CostMicrosUSD `db:"spent_cost_micros" json:"spent_cost_micros"`
	Version           int64         `db:"version" json:"version"`
	UpdatedAt         time.Time     `db:"updated_at" json:"updated_at"`
}

// -----------------------------------------------------------------------------
// Provider attempt telemetry (safe metadata only)
// -----------------------------------------------------------------------------

// AIProviderAttempt records one external provider attempt. Raw request/response
// bodies and secrets are intentionally excluded.
type AIProviderAttempt struct {
	ID                  uuid.UUID     `db:"id" json:"id"`
	OrganizationID      uuid.UUID     `db:"organization_id" json:"organization_id"`
	RunID               uuid.UUID     `db:"run_id" json:"run_id"`
	AttemptNumber       int           `db:"attempt_number" json:"attempt_number"`
	ProviderKey         string        `db:"provider_key" json:"provider_key"`
	ModelName           string        `db:"model_name" json:"model_name"`
	RequestHash         string        `db:"request_hash" json:"request_hash"`
	StartedAt           time.Time     `db:"started_at" json:"started_at"`
	FinishedAt          *time.Time    `db:"finished_at" json:"finished_at,omitempty"`
	LatencyMillis       *int64        `db:"latency_ms" json:"latency_ms,omitempty"`
	InputTokens         *int64        `db:"input_tokens" json:"input_tokens,omitempty"`
	OutputTokens        *int64        `db:"output_tokens" json:"output_tokens,omitempty"`
	EstimatedCostMicros CostMicrosUSD `db:"estimated_cost_micros" json:"estimated_cost_micros"`
	ActualCostMicros    CostMicrosUSD `db:"actual_cost_micros" json:"actual_cost_micros"`
	Outcome             string        `db:"outcome" json:"outcome"`
	ProviderErrorClass  *string       `db:"provider_error_class" json:"provider_error_class,omitempty"`
	Retryable           bool          `db:"retryable" json:"retryable"`
	CreatedAt           time.Time     `db:"created_at" json:"created_at"`
}

// -----------------------------------------------------------------------------
// Forecast evaluation / backtesting
// -----------------------------------------------------------------------------

// AIEvaluationRun stores immutable evaluation metadata and aggregate quality
// metrics. Evaluation must use historical cutoffs and must not leak future data.
type AIEvaluationRun struct {
	ID                   uuid.UUID    `db:"id" json:"id"`
	OrganizationID       uuid.UUID    `db:"organization_id" json:"organization_id"`
	Capability           ForecastType `db:"capability" json:"capability"`
	ModelDefinitionID    *uuid.UUID   `db:"model_definition_id" json:"model_definition_id,omitempty"`
	ModelName            string       `db:"model_name" json:"model_name"`
	ModelVersion         string       `db:"model_version" json:"model_version"`
	FeatureSchemaVersion string       `db:"feature_schema_version" json:"feature_schema_version"`
	EvaluationFrom       time.Time    `db:"evaluation_from" json:"evaluation_from"`
	EvaluationTo         time.Time    `db:"evaluation_to" json:"evaluation_to"`
	Metrics              JSONPayload  `db:"metrics" json:"metrics"`
	DatasetChecksum      string       `db:"dataset_checksum" json:"dataset_checksum"`
	CreatedBy            uuid.UUID    `db:"created_by" json:"created_by"`
	CreatedAt            time.Time    `db:"created_at" json:"created_at"`
}
