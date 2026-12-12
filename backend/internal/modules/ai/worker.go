package ai

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"
)

// RunWorker polls PostgreSQL for durable queued runs and executes them outside
// database transactions. A single worker loop bounds provider concurrency.
func RunWorker(ctx context.Context, service *Service, provider ForecastProvider, pollInterval time.Duration, log *zap.Logger) error {
	if service == nil || service.repo == nil || provider == nil {
		return errors.New("ai: service and provider are required")
	}
	if pollInterval <= 0 {
		return errors.New("ai: worker poll interval must be positive")
	}
	if log == nil {
		log = zap.NewNop()
	}

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := service.RecoverExpiredRuns(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Error("AI expired-run recovery failed", zap.Error(err))
			if !waitForAIWorker(ctx, pollInterval) {
				return ctx.Err()
			}
			continue
		}
		runs, err := service.repo.ListQueuedRunIDs(ctx, 10)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Error("AI queued-run poll failed", zap.Error(err))
			if !waitForAIWorker(ctx, pollInterval) {
				return ctx.Err()
			}
			continue
		}
		if len(runs) == 0 {
			if !waitForAIWorker(ctx, pollInterval) {
				return ctx.Err()
			}
			continue
		}

		for _, run := range runs {
			if err := service.ExecuteRun(ctx, run.OrganizationID, run.RunID, provider); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if errors.Is(err, ErrConflict) {
					continue
				}
				log.Warn("AI forecast run failed",
					zap.String("run_id", run.RunID.String()),
					zap.Error(err),
				)
			}
		}
	}
}

func waitForAIWorker(ctx context.Context, interval time.Duration) bool {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
