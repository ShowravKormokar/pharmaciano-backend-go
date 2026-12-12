package ai

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	errs "backend/internal/errors"
	"backend/internal/platform/outbox"
	"backend/internal/platform/telemetry"
)

// Service wires the AI repository into the forecast/recommendation workflow.
type Service struct {
	repo    *Repository
	outbox  *outbox.Store
	log     *zap.Logger
	now     func() time.Time
	metrics *telemetry.Metrics
}

// NewService assembles the AI service.
func NewService(repo *Repository, log *zap.Logger) *Service {
	return &Service{repo: repo, log: log, now: time.Now}
}

// NewServiceWithOutbox assembles the AI service with durable downstream event
// publication. The provider call remains outside the transaction; only the
// terminal run update and its event are committed together.
func NewServiceWithOutbox(repo *Repository, eventStore *outbox.Store, log *zap.Logger) *Service {
	s := NewService(repo, log)
	s.outbox = eventStore
	return s
}

// NewServiceWithOutboxAndMetrics assembles the durable AI worker service with
// provider-call telemetry.
func NewServiceWithOutboxAndMetrics(repo *Repository, eventStore *outbox.Store, log *zap.Logger, metrics *telemetry.Metrics) *Service {
	s := NewServiceWithOutbox(repo, eventStore, log)
	s.metrics = metrics
	return s
}

// CreateRun creates a durable AI run in queued state.
func (s *Service) CreateRun(ctx context.Context, run *AIRun) error {
	if run == nil {
		return fmt.Errorf("ai: nil run")
	}
	if run.OrganizationID == uuid.Nil || run.RequestedBy == uuid.Nil {
		return fmt.Errorf("ai: organization and requesting user are required")
	}
	if !run.RequestedScopeType.Valid() || !run.ForecastType.Valid() {
		return fmt.Errorf("ai: valid scope and forecast type are required")
	}
	if run.RequestedScopeType == ScopeOrganization {
		if run.RequestedScopeID != nil {
			return fmt.Errorf("ai: organization scope must not include a scope ID")
		}
	} else if run.RequestedScopeID == nil || *run.RequestedScopeID == uuid.Nil {
		return fmt.Errorf("ai: scope ID is required for a scoped run")
	}
	if run.PeriodFrom.IsZero() || run.PeriodTo.IsZero() ||
		!run.PeriodFrom.Before(run.PeriodTo) || run.HorizonDays <= 0 ||
		run.HorizonDays > MaxHorizonDays {
		return fmt.Errorf("ai: valid forecast period and horizon are required")
	}
	if strings.TrimSpace(run.ModelName) == "" || strings.TrimSpace(run.ProviderKey) == "" {
		return fmt.Errorf("ai: approved model and provider are required")
	}
	now := s.now().UTC()
	if run.ID == (uuid.UUID{}) {
		run.ID = uuid.New()
	}
	if run.Status == "" {
		run.Status = RunStatusQueued
	}
	if run.Status != RunStatusQueued {
		return fmt.Errorf("ai: new runs must start queued")
	}
	if run.OperationID == uuid.Nil {
		run.OperationID = uuid.New()
	}
	if len(run.RequestPayload) == 0 {
		run.RequestPayload = json.RawMessage("{}")
	}
	if !json.Valid(run.RequestPayload) {
		return fmt.Errorf("ai: request payload must be valid JSON")
	}
	if run.EffectiveScopeSnapshot == nil {
		run.EffectiveScopeSnapshot = json.RawMessage("{}")
	}
	if !json.Valid(run.EffectiveScopeSnapshot) {
		return fmt.Errorf("ai: effective scope snapshot must be valid JSON")
	}
	fingerprintData, err := json.Marshal(struct {
		OrgID       uuid.UUID       `json:"organization_id"`
		ScopeType   ScopeType       `json:"scope_type"`
		ScopeID     *uuid.UUID      `json:"scope_id,omitempty"`
		Type        ForecastType    `json:"forecast_type"`
		PeriodFrom  time.Time       `json:"period_from"`
		PeriodTo    time.Time       `json:"period_to"`
		HorizonDays int             `json:"horizon_days"`
		ModelName   string          `json:"model_name"`
		ModelVer    string          `json:"model_version"`
		ProviderKey string          `json:"provider_key"`
		SnapshotID  *uuid.UUID      `json:"feature_snapshot_id,omitempty"`
		Payload     json.RawMessage `json:"request_payload"`
	}{
		run.OrganizationID, run.RequestedScopeType, run.RequestedScopeID, run.ForecastType,
		run.PeriodFrom.UTC(), run.PeriodTo.UTC(), run.HorizonDays, run.ModelName,
		run.ModelVersion, run.ProviderKey, run.FeatureSnapshotID, run.RequestPayload,
	})
	if err != nil {
		return fmt.Errorf("ai: fingerprint request: %w", err)
	}
	fingerprint := sha256.Sum256(fingerprintData)
	run.RequestFingerprint = fmt.Sprintf("%x", fingerprint)
	if run.QueuedAt.IsZero() {
		run.QueuedAt = now
	}
	if run.CreatedAt.IsZero() {
		run.CreatedAt = now
	}
	if run.UpdatedAt.IsZero() {
		run.UpdatedAt = now
	}
	return s.repo.CreateRun(ctx, run)
}

// GetRun returns a single run scoped to the organization.
func (s *Service) GetRun(ctx context.Context, orgID, id uuid.UUID) (*AIRun, error) {
	return s.repo.FindRun(ctx, orgID, id)
}

// ListRuns returns runs for an organization with optional filters.
func (s *Service) ListRuns(ctx context.Context, orgID uuid.UUID, ft *ForecastType, st *RunStatus, limit int) ([]AIRun, error) {
	return s.repo.ListRuns(ctx, orgID, ft, st, limit)
}

// RecoverExpiredRuns terminally fails abandoned leases and emits safe failure
// events. Runs are not automatically resubmitted because a provider may have
// processed a request before the worker disappeared.
func (s *Service) RecoverExpiredRuns(ctx context.Context) error {
	return s.repo.FailExpiredRunLeases(ctx, s.outbox)
}

// ExecuteRun performs the provider call for a queued run.
func (s *Service) ExecuteRun(ctx context.Context, orgID, runID uuid.UUID, provider ForecastProvider) error {
	if provider == nil {
		return fmt.Errorf("ai: forecast provider is required")
	}
	run, err := s.repo.FindRun(ctx, orgID, runID)
	if err != nil {
		return err
	}
	if run.Status != RunStatusQueued {
		return fmt.Errorf("ai: run %s is not queued (status=%s)", runID, run.Status)
	}

	if err := s.repo.BeginRun(ctx, run, uuid.NewString(), s.now().UTC().Add(20*time.Minute)); err != nil {
		return fmt.Errorf("ai: claim run: %w", err)
	}

	if run.FeatureSnapshotID == nil {
		return s.failRun(ctx, run, "FEATURE_SNAPSHOT_REQUIRED",
			"forecast cannot run without an immutable feature snapshot")
	}
	snapshot, err := s.repo.FindFeatureSnapshot(ctx, run.OrganizationID, *run.FeatureSnapshotID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return s.failRun(ctx, run, "FEATURE_SNAPSHOT_UNAVAILABLE",
				"forecast feature snapshot is unavailable")
		}
		return fmt.Errorf("ai: load feature snapshot: %w", err)
	}
	if snapshot.OrganizationID != run.OrganizationID ||
		snapshot.ScopeType != run.RequestedScopeType ||
		!sameUUID(snapshot.ScopeID, run.RequestedScopeID) ||
		!snapshot.PeriodFrom.Equal(run.PeriodFrom) ||
		!snapshot.PeriodTo.Equal(run.PeriodTo) ||
		snapshot.HorizonDays != run.HorizonDays ||
		ValidateSnapshot(*snapshot) != nil ||
		!ImmutabilityCheck(*snapshot) {
		return s.failRun(ctx, run, "FEATURE_SNAPSHOT_INVALID",
			"forecast feature snapshot failed provenance validation")
	}
	if snapshot.RowCount == 0 {
		return s.failRun(ctx, run, "INSUFFICIENT_DATA",
			"forecast feature snapshot contains no historical observations")
	}
	templateVersion, ok := promptTemplateFor(run.ForecastType)
	if !ok {
		return s.failRun(ctx, run, "CAPABILITY_UNSUPPORTED",
			"the requested forecast capability is not enabled")
	}
	prompts := NewPromptRegistry()
	template, ok := prompts.Get(templateVersion)
	if !ok {
		return s.failRun(ctx, run, "PROMPT_UNAVAILABLE",
			"the configured forecast prompt is unavailable")
	}
	var scopeID *string
	if run.RequestedScopeID != nil {
		value := run.RequestedScopeID.String()
		scopeID = &value
	}
	prompt, err := RenderPrompt(prompts, PromptInput{
		TemplateVersion: templateVersion,
		PeriodFrom:      snapshot.PeriodFrom,
		PeriodTo:        snapshot.PeriodTo,
		HorizonDays:     snapshot.HorizonDays,
		ScopeType:       snapshot.ScopeType,
		ScopeID:         scopeID,
		DataCutoff:      snapshot.DataCutoffAt,
		FeaturePayload:  string(snapshot.FeaturePayload),
	})
	if err != nil {
		return s.failRun(ctx, run, "PROMPT_INVALID",
			"forecast inputs could not be prepared safely")
	}

	input := ForecastInput{
		ModelName:       run.ModelName,
		ModelVersion:    run.ModelVersion,
		ProviderKey:     run.ProviderKey,
		SystemPrompt:    prompt.SystemPrompt,
		UserPrompt:      prompt.UserPrompt,
		MaxOutputTokens: template.MaxOutputTokens,
		Temperature:     0.2,
	}
	var resp ForecastOutput
	var usage ProviderUsage
	call := func(callCtx context.Context) error {
		var callErr error
		resp, usage, callErr = provider.Forecast(callCtx, input)
		return callErr
	}
	if s.metrics != nil {
		err = s.metrics.TraceAICall(ctx, provider.ProviderKey(), "forecast", call)
	} else {
		err = call(ctx)
	}
	if err != nil {
		if ctx.Err() != nil {
			persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return s.failRun(persistCtx, run, "PROVIDER_OUTCOME_UNKNOWN",
				"forecast provider outcome is unknown after cancellation")
		}
		return s.failRun(ctx, run, "PROVIDER_ERROR", "forecast provider request failed")
	}
	if usage.InputTokens < 0 || usage.OutputTokens < 0 || usage.CostMicros < 0 {
		return s.failRun(ctx, run, "PROVIDER_USAGE_INVALID",
			"forecast provider returned invalid usage metadata")
	}
	if s.metrics != nil {
		s.metrics.RecordAITokens(provider.ProviderKey(), "forecast", "in", usage.InputTokens)
		s.metrics.RecordAITokens(provider.ProviderKey(), "forecast", "out", usage.OutputTokens)
		s.metrics.RecordAICost(provider.ProviderKey(), "forecast", float64(usage.CostMicros)/1_000_000)
	}
	forecasts, err := validateDemandForecast([]byte(resp.Content), run)
	if err != nil {
		return s.failRun(ctx, run, "OUTPUT_INVALID",
			"forecast provider returned output that failed validation")
	}

	fin := s.now().UTC()
	run.Status = RunStatusSucceeded
	run.FinishedAt = &fin
	run.UpdatedAt = fin
	it := int64(usage.InputTokens)
	run.InputTokens = &it
	ot := int64(usage.OutputTokens)
	run.OutputTokens = &ot
	run.ActualCostMicros = usage.CostMicros
	return s.persistTerminalRun(ctx, run, forecasts)
}

func (s *Service) failRun(ctx context.Context, run *AIRun, code, message string) error {
	run.Status = RunStatusFailed
	run.ErrorCode = &code
	run.ErrorMessageSafe = &message
	finished := s.now().UTC()
	run.FinishedAt = &finished
	run.UpdatedAt = finished
	if err := s.persistTerminalRun(ctx, run, nil); err != nil {
		return fmt.Errorf("ai: persist failed run: %w", err)
	}
	return fmt.Errorf("ai: %s", message)
}

func (s *Service) persistTerminalRun(ctx context.Context, run *AIRun, forecasts []AIForecast) error {
	if !run.Status.Terminal() {
		return fmt.Errorf("ai: cannot persist non-terminal run status %q", run.Status)
	}
	if s.outbox == nil {
		return s.repo.PersistRunResult(ctx, run, forecasts, nil, outbox.Event{})
	}

	eventType := "ai.forecast.completed"
	if run.Status == RunStatusFailed {
		eventType = "ai.forecast.failed"
	}
	payload, err := json.Marshal(struct {
		RunID         uuid.UUID    `json:"run_id"`
		RequestedByID uuid.UUID    `json:"requested_by_user_id"`
		ForecastType  ForecastType `json:"forecast_type"`
	}{run.ID, run.RequestedBy, run.ForecastType})
	if err != nil {
		return fmt.Errorf("ai: encode terminal event: %w", err)
	}
	occurredAt := s.now().UTC()
	var branchID *uuid.UUID
	if run.RequestedScopeType == ScopeBranch && run.RequestedScopeID != nil {
		branchID = run.RequestedScopeID
	}
	return s.repo.PersistRunResult(ctx, run, forecasts, s.outbox, outbox.Event{
		ID:               uuid.New(),
		OrganizationID:   run.OrganizationID,
		BranchID:         branchID,
		SourceModule:     "ai",
		AggregateType:    "ai_run",
		AggregateID:      run.ID,
		AggregateVersion: maxInt64(run.LeaseGeneration, 1),
		EventType:        eventType,
		SchemaVersion:    1,
		Payload:          payload,
		OccurredAt:       occurredAt,
	})
}

func promptTemplateFor(forecastType ForecastType) (PromptTemplateVersion, bool) {
	switch forecastType {
	case ForecastTypeDemand:
		return PromptTemplateDemandV1, true
	default:
		return "", false
	}
}

func sameUUID(left, right *uuid.UUID) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func maxInt64(value, minimum int64) int64 {
	if value < minimum {
		return minimum
	}
	return value
}

// ReviewRecommendation records a human review decision.
func (s *Service) ReviewRecommendation(ctx context.Context, orgID, recID uuid.UUID, reviewerID uuid.UUID, decision ReviewDecisionType, reason string, version int64) error {
	if orgID == uuid.Nil || recID == uuid.Nil || reviewerID == uuid.Nil {
		return errs.Validation("organization, recommendation, and reviewer are required")
	}
	if !decision.Valid() || version <= 0 {
		return errs.Validation("a valid decision and positive recommendation version are required")
	}
	reason = strings.TrimSpace(reason)
	if len(reason) > 2000 {
		return errs.Validation("review reason must be at most 2000 characters")
	}
	if decision == ReviewDecisionReject && reason == "" {
		return errs.Validation("a reason is required when rejecting a recommendation")
	}
	rec, err := s.repo.FindRecommendation(ctx, orgID, recID)
	if err != nil {
		return err
	}
	if rec.Version != version {
		return errs.Conflict("recommendation version mismatch")
	}
	status := RecommendationPendingReview
	if decision == ReviewDecisionAccept {
		status = RecommendationAccepted
	} else if decision == ReviewDecisionReject {
		status = RecommendationRejected
	} else if decision == ReviewDecisionDefer {
		status = RecommendationDeferred
	}
	var reasonPtr *string
	if reason != "" {
		reasonPtr = &reason
	}
	dec := &AIReviewDecision{
		OrganizationID:        orgID,
		RecommendationID:      recID,
		ReviewerID:            reviewerID,
		Decision:              decision,
		Reason:                reasonPtr,
		RecommendationVersion: version,
	}
	return s.repo.ReviewRecommendation(ctx, orgID, recID, status, version, dec)
}

// GetRecommendation returns a single recommendation.
func (s *Service) GetRecommendation(ctx context.Context, orgID, id uuid.UUID) (*AIRecommendation, error) {
	return s.repo.FindRecommendation(ctx, orgID, id)
}

// ListForecastsByRun returns forecasts for a run.
func (s *Service) ListForecastsByRun(ctx context.Context, orgID, runID uuid.UUID) ([]AIForecast, error) {
	return s.repo.ListForecastsByRun(ctx, orgID, runID)
}

// Model definitions
func (s *Service) CreateModelDefinition(ctx context.Context, def *AIModelDefinition) error {
	return s.repo.CreateModelDefinition(ctx, def)
}

func (s *Service) FindModelDefinition(ctx context.Context, id uuid.UUID) (*AIModelDefinition, error) {
	return s.repo.FindModelDefinition(ctx, id)
}

func (s *Service) ListModelDefinitions(ctx context.Context, capability *ForecastType) ([]AIModelDefinition, error) {
	return s.repo.ListModelDefinitions(ctx, uuid.Nil, capability)
}

// Budget
func (s *Service) GetBudgetUsage(ctx context.Context, orgID uuid.UUID, period time.Time) (*AIBudgetUsage, error) {
	return s.repo.GetBudgetUsage(ctx, orgID, period)
}

func (s *Service) ReserveBudget(ctx context.Context, orgID uuid.UUID, period time.Time, amount CostMicrosUSD) (bool, error) {
	return s.repo.ReserveBudget(ctx, orgID, period, amount)
}

func (s *Service) SettleBudget(ctx context.Context, orgID uuid.UUID, period time.Time, reserved, actual CostMicrosUSD) error {
	return s.repo.SettleBudget(ctx, orgID, period, reserved, actual)
}

func (s *Service) ReleaseBudget(ctx context.Context, orgID uuid.UUID, period time.Time, amount CostMicrosUSD) error {
	return s.repo.ReleaseBudget(ctx, orgID, period, amount)
}

// Feature snapshots
func (s *Service) CreateFeatureSnapshot(ctx context.Context, snap *AIFeatureSnapshot) error {
	return s.repo.CreateFeatureSnapshot(ctx, snap)
}

func (s *Service) GetFeatureSnapshot(ctx context.Context, orgID, id uuid.UUID) (*AIFeatureSnapshot, error) {
	return s.repo.FindFeatureSnapshot(ctx, orgID, id)
}

// Evaluation runs
func (s *Service) CreateEvaluationRun(ctx context.Context, e *AIEvaluationRun) error {
	return s.repo.CreateEvaluationRun(ctx, e)
}
