package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	errs "backend/internal/errors"
)

// Service wires the AI repository into the forecast/recommendation workflow.
type Service struct {
	repo    *Repository
	log     *zap.Logger
	now     func() time.Time
}

// NewService assembles the AI service.
func NewService(repo *Repository, log *zap.Logger) *Service {
	return &Service{repo: repo, log: log, now: time.Now}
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
		_ = s.repo.SetRunResult(ctx, run)
		return fmt.Errorf("ai: provider call: %w", err)
	}

	_ = json.RawMessage(resp.Content)
	_ = usage

	fin := s.now().UTC()
	run.Status = RunStatusSucceeded
	run.FinishedAt = &fin
	run.UpdatedAt = fin
	it := int64(usage.InputTokens); run.InputTokens = &it
	ot := int64(usage.OutputTokens); run.OutputTokens = &ot
	run.ActualCostMicros = usage.CostMicros
	return s.repo.SetRunResult(ctx, run)
}

// ReviewRecommendation records a human review decision.
func (s *Service) ReviewRecommendation(ctx context.Context, orgID, recID uuid.UUID, reviewerID uuid.UUID, decision ReviewDecisionType, reason string, version int64) error {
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
	if err := s.repo.UpdateRecommendationStatus(ctx, orgID, recID, status, version); err != nil {
		return err
	}
	dec := AIReviewDecision{
		OrganizationID:       orgID,
		RecommendationID:     recID,
		ReviewerID:           reviewerID,
		Decision:            decision,
		Reason:              &reason,
		RecommendationVersion: version,
	}
	return s.repo.CreateReviewDecision(ctx, &dec)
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

var _ = errors.New
