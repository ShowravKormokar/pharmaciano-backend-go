package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	errs "backend/internal/errors"
	"backend/internal/platform/outbox"
)

// Service wires the AI repository into the forecast/recommendation workflow.
type Service struct {
	repo   *Repository
	outbox *outbox.Store
	log    *zap.Logger
	now    func() time.Time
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

// CreateRun creates a durable AI run in queued state.
func (s *Service) CreateRun(ctx context.Context, run *AIRun) error {
	if run == nil {
		return fmt.Errorf("ai: nil run")
	}
	now := s.now().UTC()
	if run.ID == (uuid.UUID{}) {
		run.ID = uuid.New()
	}
	if run.Status == "" {
		run.Status = RunStatusQueued
	}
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

// ExecuteRun performs the provider call for a queued run.
func (s *Service) ExecuteRun(ctx context.Context, orgID, runID uuid.UUID, provider ForecastProvider) error {
	run, err := s.repo.FindRun(ctx, orgID, runID)
	if err != nil {
		return err
	}
	if run.Status != RunStatusQueued {
		return fmt.Errorf("ai: run %s is not queued (status=%s)", runID, run.Status)
	}

	now := s.now().UTC()
	run.Status = RunStatusRunning
	run.StartedAt = &now
	run.UpdatedAt = now
	if err := s.repo.SetRunResult(ctx, run); err != nil {
		return fmt.Errorf("ai: transition to running: %w", err)
	}

	resp, usage, err := provider.Forecast(ctx, ForecastInput{
		ModelName:       run.ModelName,
		ModelVersion:    run.ModelVersion,
		ProviderKey:     run.ProviderKey,
		SystemPrompt:    "You are a pharmacy demand forecasting assistant. Output valid JSON only.",
		UserPrompt:      "Generate a pharmacy demand forecast based on available feature data.",
		MaxOutputTokens: 4096,
	})
	if err != nil {
		run.Status = RunStatusFailed
		ec := "PROVIDER_ERROR"
		run.ErrorCode = &ec
		msg := "provider call failed"
		run.ErrorMessageSafe = &msg
		fin := s.now().UTC()
		run.FinishedAt = &fin
		run.UpdatedAt = fin
		if persistErr := s.persistTerminalRun(ctx, run); persistErr != nil {
			return fmt.Errorf("ai: persist provider failure: %w", persistErr)
		}
		return fmt.Errorf("ai: provider call: %w", err)
	}

	_ = json.RawMessage(resp.Content)
	_ = usage

	fin := s.now().UTC()
	run.Status = RunStatusSucceeded
	run.FinishedAt = &fin
	run.UpdatedAt = fin
	it := int64(usage.InputTokens)
	run.InputTokens = &it
	ot := int64(usage.OutputTokens)
	run.OutputTokens = &ot
	run.ActualCostMicros = usage.CostMicros
	return s.persistTerminalRun(ctx, run)
}

func (s *Service) persistTerminalRun(ctx context.Context, run *AIRun) error {
	if s.outbox == nil || (run.Status != RunStatusSucceeded &&
		run.Status != RunStatusSucceededFallback && run.Status != RunStatusFailed) {
		return s.repo.SetRunResult(ctx, run)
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
	return s.repo.SetRunResultWithEvent(ctx, run, s.outbox, outbox.Event{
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

func (s *Service) GetFeatureSnapshot(ctx context.Context, id uuid.UUID) (*AIFeatureSnapshot, error) {
	return s.repo.FindFeatureSnapshot(ctx, id)
}

// Evaluation runs
func (s *Service) CreateEvaluationRun(ctx context.Context, e *AIEvaluationRun) error {
	return s.repo.CreateEvaluationRun(ctx, e)
}
