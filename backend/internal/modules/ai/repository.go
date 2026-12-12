package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"backend/internal/platform/db"
	"backend/internal/platform/outbox"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("ai: not found")

// ErrConflict is returned on concurrent modification or unique violation.
var ErrConflict = errors.New("ai: conflict")

// Repository is the AI data access layer. All methods are tenant-scoped
// (organization_id predicate in SQL) and use the shared db.DB handle.
type Repository struct {
	db *db.DB
}

// NewRepository builds the AI repository.
func NewRepository(database *db.DB) *Repository {
	return &Repository{db: database}
}

// --- AIModelDefinition ---

func (r *Repository) CreateModelDefinition(ctx context.Context, def *AIModelDefinition) error {
	if r == nil || r.db == nil || def == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `INSERT INTO ai_model_definitions
		(id, code, version, capability, provider_key, model_name,
		 input_schema_version, output_schema_version, feature_schema_version,
		 is_enabled, policy_json, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`
	now := time.Now().UTC()
	if def.ID == (uuid.UUID{}) {
		def.ID = uuid.New()
	}
	if def.CreatedAt.IsZero() {
		def.CreatedAt = now
	}
	if def.UpdatedAt.IsZero() {
		def.UpdatedAt = now
	}
	_, err := r.db.FromCtx(ctx).Exec(ctx, q,
		def.ID, def.Code, def.Version, def.Capability, def.ProviderKey, def.ModelName,
		def.InputSchemaVersion, def.OutputSchemaVersion, def.FeatureSchemaVersion,
		def.IsEnabled, def.Policy, def.CreatedAt, def.UpdatedAt)
	if err != nil {
		return fmt.Errorf("ai: create model definition: %w", err)
	}
	return nil
}

func (r *Repository) FindModelDefinition(ctx context.Context, id uuid.UUID) (*AIModelDefinition, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("ai: repository not configured")
	}
	q := `SELECT id, code, version, capability, provider_key, model_name,
		input_schema_version, output_schema_version, feature_schema_version,
		is_enabled, policy_json, created_at, updated_at
		FROM ai_model_definitions WHERE id = $1`
	var d AIModelDefinition
	err := r.db.ReadFromCtx(ctx).QueryRow(ctx, q, id).Scan(
		&d.ID, &d.Code, &d.Version, &d.Capability, &d.ProviderKey, &d.ModelName,
		&d.InputSchemaVersion, &d.OutputSchemaVersion, &d.FeatureSchemaVersion,
		&d.IsEnabled, &d.Policy, &d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("ai: find model definition: %w", err)
	}
	return &d, nil
}

func (r *Repository) ListModelDefinitions(ctx context.Context, orgID uuid.UUID, capability *ForecastType) ([]AIModelDefinition, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("ai: repository not configured")
	}
	args := []any{}
	where := []string{"1=1"}
	if capability != nil {
		args = append(args, string(*capability))
		where = append(where, fmt.Sprintf("capability = $%d", len(args)))
	}
	q := fmt.Sprintf(`SELECT id, code, version, capability, provider_key, model_name,
		input_schema_version, output_schema_version, feature_schema_version,
		is_enabled, policy_json, created_at, updated_at
		FROM ai_model_definitions WHERE %s ORDER BY code, version`, joinWhere(where))
	rows, err := r.db.ReadFromCtx(ctx).Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("ai: list model definitions: %w", err)
	}
	defer rows.Close()
	var out []AIModelDefinition
	for rows.Next() {
		var d AIModelDefinition
		if err := rows.Scan(&d.ID, &d.Code, &d.Version, &d.Capability, &d.ProviderKey, &d.ModelName,
			&d.InputSchemaVersion, &d.OutputSchemaVersion, &d.FeatureSchemaVersion,
			&d.IsEnabled, &d.Policy, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, fmt.Errorf("ai: scan model definition: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// --- AIFeatureSnapshot ---

func (r *Repository) CreateFeatureSnapshot(ctx context.Context, snap *AIFeatureSnapshot) error {
	if r == nil || r.db == nil || snap == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	if err := ValidateSnapshot(*snap); err != nil {
		return fmt.Errorf("ai: invalid feature snapshot: %w", err)
	}
	if !ImmutabilityCheck(*snap) {
		return fmt.Errorf("ai: feature snapshot checksum does not match its payload")
	}
	if len(snap.SourceWatermarks) == 0 {
		snap.SourceWatermarks = JSONPayload("{}")
	}
	if !json.Valid(snap.SourceWatermarks) {
		return fmt.Errorf("ai: source watermarks must be valid JSON")
	}
	q := `INSERT INTO ai_feature_snapshots
		(id, organization_id, scope_type, scope_id, dataset_name, dataset_version,
		 feature_schema_version, data_cutoff_at, period_from, period_to, horizon_days,
		 source_watermarks, feature_payload, artifact_key, artifact_version,
		 input_checksum, row_count, created_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`
	if snap.ID == (uuid.UUID{}) {
		snap.ID = uuid.New()
	}
	if snap.CreatedAt.IsZero() {
		snap.CreatedAt = time.Now().UTC()
	}
	_, err := r.db.FromCtx(ctx).Exec(ctx, q,
		snap.ID, snap.OrganizationID, snap.ScopeType, snap.ScopeID, snap.DatasetName,
		snap.DatasetVersion, snap.FeatureSchemaVersion, snap.DataCutoffAt, snap.PeriodFrom,
		snap.PeriodTo, snap.HorizonDays, snap.SourceWatermarks, snap.FeaturePayload,
		snap.ArtifactKey, snap.ArtifactVersion, snap.InputChecksum, snap.RowCount,
		snap.CreatedAt, snap.ExpiresAt)
	if err != nil {
		return fmt.Errorf("ai: create feature snapshot: %w", err)
	}
	return nil
}

func (r *Repository) FindFeatureSnapshot(ctx context.Context, orgID, id uuid.UUID) (*AIFeatureSnapshot, error) {
	if r == nil || r.db == nil || orgID == uuid.Nil || id == uuid.Nil {
		return nil, fmt.Errorf("ai: repository not configured")
	}
	q := `SELECT id, organization_id, scope_type, scope_id, dataset_name, dataset_version,
		feature_schema_version, data_cutoff_at, period_from, period_to, horizon_days,
		source_watermarks, feature_payload, artifact_key, artifact_version,
		input_checksum, row_count, created_at, expires_at
		FROM ai_feature_snapshots WHERE organization_id = $1 AND id = $2`
	var s AIFeatureSnapshot
	err := r.db.FromCtx(ctx).QueryRow(ctx, q, orgID, id).Scan(
		&s.ID, &s.OrganizationID, &s.ScopeType, &s.ScopeID, &s.DatasetName,
		&s.DatasetVersion, &s.FeatureSchemaVersion, &s.DataCutoffAt, &s.PeriodFrom,
		&s.PeriodTo, &s.HorizonDays, &s.SourceWatermarks, &s.FeaturePayload,
		&s.ArtifactKey, &s.ArtifactVersion, &s.InputChecksum, &s.RowCount,
		&s.CreatedAt, &s.ExpiresAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("ai: find feature snapshot: %w", err)
	}
	return &s, nil
}

// --- AIRun ---

func (r *Repository) CreateRun(ctx context.Context, run *AIRun) error {
	if r == nil || r.db == nil || run == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `INSERT INTO ai_runs
		(id, organization_id, requested_by, requested_scope_type, requested_scope_id,
		 effective_scope_snapshot, forecast_type, period_from, period_to, horizon_days,
		 request_payload, feature_snapshot_id, model_definition_id, model_name,
		 model_version, provider_key, prompt_template_version, status, operation_id,
		 idempotency_key_hash, request_fingerprint, attempt_count, lease_owner,
		 lease_generation, lease_expires_at, queued_at, started_at, finished_at,
		 estimated_cost_micros, actual_cost_micros, tokens_input, tokens_output,
		 error_code, error_message_safe, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,
		 $19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34,$35,$36)`
	if run.ID == (uuid.UUID{}) {
		run.ID = uuid.New()
	}
	now := time.Now().UTC()
	if run.QueuedAt.IsZero() {
		run.QueuedAt = now
	}
	if run.CreatedAt.IsZero() {
		run.CreatedAt = now
	}
	if run.UpdatedAt.IsZero() {
		run.UpdatedAt = now
	}
	_, err := r.db.FromCtx(ctx).Exec(ctx, q,
		run.ID, run.OrganizationID, run.RequestedBy, run.RequestedScopeType, run.RequestedScopeID,
		run.EffectiveScopeSnapshot, run.ForecastType, run.PeriodFrom, run.PeriodTo, run.HorizonDays,
		run.RequestPayload, run.FeatureSnapshotID, run.ModelDefinitionID, run.ModelName,
		run.ModelVersion, run.ProviderKey, run.PromptTemplateVersion, run.Status, run.OperationID,
		run.IdempotencyKeyHash, run.RequestFingerprint, run.AttemptCount, run.LeaseOwner,
		run.LeaseGeneration, run.LeaseExpiresAt, run.QueuedAt, run.StartedAt, run.FinishedAt,
		run.EstimatedCostMicros, run.ActualCostMicros, run.InputTokens, run.OutputTokens,
		run.ErrorCode, run.ErrorMessageSafe, run.CreatedAt, run.UpdatedAt)
	if err != nil {
		return fmt.Errorf("ai: create run: %w", err)
	}
	return nil
}

// BeginRun atomically claims a queued run and advances its fencing generation.
func (r *Repository) BeginRun(ctx context.Context, run *AIRun, owner string, leaseExpiresAt time.Time) error {
	if r == nil || r.db == nil || run == nil || owner == "" {
		return fmt.Errorf("ai: repository, run, and lease owner are required")
	}
	now := time.Now().UTC()
	q := `UPDATE ai_runs
		SET status='running', started_at=$1, updated_at=$1, attempt_count=attempt_count+1,
		    lease_owner=$2, lease_generation=lease_generation+1, lease_expires_at=$3
		WHERE organization_id=$4 AND id=$5 AND status='queued'
		RETURNING attempt_count, lease_generation`
	err := r.db.FromCtx(ctx).QueryRow(ctx, q, now, owner, leaseExpiresAt.UTC(),
		run.OrganizationID, run.ID).Scan(&run.AttemptCount, &run.LeaseGeneration)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConflict
		}
		return fmt.Errorf("ai: claim run: %w", err)
	}
	run.Status = RunStatusRunning
	run.StartedAt = &now
	run.UpdatedAt = now
	run.LeaseOwner = &owner
	expires := leaseExpiresAt.UTC()
	run.LeaseExpiresAt = &expires
	return nil
}

func (r *Repository) FindRun(ctx context.Context, orgID, id uuid.UUID) (*AIRun, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("ai: repository not configured")
	}
	q := `SELECT id, organization_id, requested_by, requested_scope_type, requested_scope_id,
		effective_scope_snapshot, forecast_type, period_from, period_to, horizon_days,
		request_payload, feature_snapshot_id, model_definition_id, model_name,
		model_version, provider_key, prompt_template_version, status, operation_id,
		idempotency_key_hash, request_fingerprint, attempt_count, lease_owner,
		lease_generation, lease_expires_at, queued_at, started_at, finished_at,
		estimated_cost_micros, actual_cost_micros, tokens_input, tokens_output,
		error_code, error_message_safe, created_at, updated_at
		FROM ai_runs WHERE organization_id = $1 AND id = $2`
	var run AIRun
	err := r.db.FromCtx(ctx).QueryRow(ctx, q, orgID, id).Scan(
		&run.ID, &run.OrganizationID, &run.RequestedBy, &run.RequestedScopeType, &run.RequestedScopeID,
		&run.EffectiveScopeSnapshot, &run.ForecastType, &run.PeriodFrom, &run.PeriodTo, &run.HorizonDays,
		&run.RequestPayload, &run.FeatureSnapshotID, &run.ModelDefinitionID, &run.ModelName,
		&run.ModelVersion, &run.ProviderKey, &run.PromptTemplateVersion, &run.Status, &run.OperationID,
		&run.IdempotencyKeyHash, &run.RequestFingerprint, &run.AttemptCount, &run.LeaseOwner,
		&run.LeaseGeneration, &run.LeaseExpiresAt, &run.QueuedAt, &run.StartedAt, &run.FinishedAt,
		&run.EstimatedCostMicros, &run.ActualCostMicros, &run.InputTokens, &run.OutputTokens,
		&run.ErrorCode, &run.ErrorMessageSafe, &run.CreatedAt, &run.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("ai: find run: %w", err)
	}
	return &run, nil
}

type QueuedRun struct {
	OrganizationID uuid.UUID
	RunID          uuid.UUID
}

// ListQueuedRunIDs reads the durable queue from the primary database. Claims
// remain conditional in BeginRun, so multiple workers cannot execute one run.
func (r *Repository) ListQueuedRunIDs(ctx context.Context, limit int) ([]QueuedRun, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("ai: repository not configured")
	}
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("ai: queued run limit must be 1..100")
	}
	rows, err := r.db.FromCtx(ctx).Query(ctx, `
		SELECT organization_id, id
		FROM ai_runs
		WHERE status = 'queued'
		ORDER BY queued_at, id
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("ai: list queued runs: %w", err)
	}
	defer rows.Close()
	var runs []QueuedRun
	for rows.Next() {
		var run QueuedRun
		if err := rows.Scan(&run.OrganizationID, &run.RunID); err != nil {
			return nil, fmt.Errorf("ai: scan queued run: %w", err)
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

// FailExpiredRunLeases fences abandoned provider work and records a safe
// terminal failure. A late worker cannot overwrite the failed run.
func (r *Repository) FailExpiredRunLeases(ctx context.Context, eventStore *outbox.Store) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	type expiredRun struct {
		organizationID uuid.UUID
		runID          uuid.UUID
		requestedBy    uuid.UUID
		forecastType   ForecastType
		generation     int64
		scopeType      ScopeType
		scopeID        *uuid.UUID
	}
	return r.db.WithTx(ctx, func(txCtx context.Context) error {
		rows, err := r.db.FromCtx(txCtx).Query(txCtx, `
			UPDATE ai_runs
			SET status='failed', finished_at=now(), updated_at=now(),
			    error_code='WORKER_LEASE_EXPIRED',
			    error_message_safe='worker lease expired; provider outcome may be unknown',
			    lease_generation=lease_generation+1, lease_owner=NULL, lease_expires_at=NULL
			WHERE status IN ('running', 'preparing_features', 'validating')
			  AND lease_expires_at IS NOT NULL AND lease_expires_at <= now()
			RETURNING organization_id, id, requested_by, forecast_type,
			          lease_generation, requested_scope_type, requested_scope_id`)
		if err != nil {
			return fmt.Errorf("ai: fail expired run leases: %w", err)
		}
		var expired []expiredRun
		for rows.Next() {
			var run expiredRun
			if err := rows.Scan(&run.organizationID, &run.runID, &run.requestedBy,
				&run.forecastType, &run.generation, &run.scopeType, &run.scopeID); err != nil {
				rows.Close()
				return fmt.Errorf("ai: scan expired run lease: %w", err)
			}
			expired = append(expired, run)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("ai: read expired run leases: %w", err)
		}
		rows.Close()
		if eventStore == nil {
			return nil
		}
		for _, run := range expired {
			payload, err := json.Marshal(struct {
				RunID         uuid.UUID    `json:"run_id"`
				RequestedByID uuid.UUID    `json:"requested_by_user_id"`
				ForecastType  ForecastType `json:"forecast_type"`
			}{run.runID, run.requestedBy, run.forecastType})
			if err != nil {
				return fmt.Errorf("ai: encode expired run event: %w", err)
			}
			var branchID *uuid.UUID
			if run.scopeType == ScopeBranch {
				branchID = run.scopeID
			}
			if err := eventStore.Append(txCtx, outbox.Event{
				ID: uuid.New(), OrganizationID: run.organizationID, BranchID: branchID,
				SourceModule: "ai", AggregateType: "ai_run", AggregateID: run.runID,
				AggregateVersion: run.generation, EventType: "ai.forecast.failed",
				SchemaVersion: 1, Payload: payload, OccurredAt: time.Now().UTC(),
			}); err != nil {
				return fmt.Errorf("ai: append expired run event: %w", err)
			}
		}
		return nil
	})
}

func (r *Repository) UpdateRunStatus(ctx context.Context, orgID, id uuid.UUID, status RunStatus, gen int64) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `UPDATE ai_runs SET status = $1, updated_at = $2
		WHERE organization_id = $3 AND id = $4 AND lease_generation = $5`
	now := time.Now().UTC()
	tag, err := r.db.FromCtx(ctx).Exec(ctx, q, status, now, orgID, id, gen)
	if err != nil {
		return fmt.Errorf("ai: update run status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

func (r *Repository) SetRunResult(ctx context.Context, run *AIRun) error {
	if r == nil || r.db == nil || run == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `UPDATE ai_runs SET status=$1, model_name=$2, model_version=$3, provider_key=$4,
		started_at=$5, finished_at=$6, actual_cost_micros=$7, tokens_input=$8,
		tokens_output=$9, error_code=$10, error_message_safe=$11, updated_at=$12,
		lease_owner=NULL, lease_expires_at=NULL
		WHERE organization_id=$13 AND id=$14 AND lease_generation=$15 AND status='running'`
	now := time.Now().UTC()
	tag, err := r.db.FromCtx(ctx).Exec(ctx, q,
		run.Status, run.ModelName, run.ModelVersion, run.ProviderKey,
		run.StartedAt, run.FinishedAt, run.ActualCostMicros, run.InputTokens,
		run.OutputTokens, run.ErrorCode, run.ErrorMessageSafe, now,
		run.OrganizationID, run.ID, run.LeaseGeneration)
	if err != nil {
		return fmt.Errorf("ai: set run result: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

func (r *Repository) SetRunResultWithEvent(ctx context.Context, run *AIRun, eventStore *outbox.Store, event outbox.Event) error {
	if eventStore == nil {
		return fmt.Errorf("ai: outbox store is required")
	}
	return r.PersistRunResult(ctx, run, nil, eventStore, event)
}

// PersistRunResult atomically stores validated forecast points, fences the
// terminal run update, and appends its event when an outbox is configured.
func (r *Repository) PersistRunResult(ctx context.Context, run *AIRun, forecasts []AIForecast, eventStore *outbox.Store, event outbox.Event) error {
	if r == nil || r.db == nil || run == nil {
		return fmt.Errorf("ai: repository and run are required")
	}
	return r.db.WithTx(ctx, func(txCtx context.Context) error {
		for i := range forecasts {
			forecasts[i].OrganizationID = run.OrganizationID
			forecasts[i].RunID = run.ID
			if err := r.CreateForecast(txCtx, &forecasts[i]); err != nil {
				return err
			}
		}
		if err := r.SetRunResult(txCtx, run); err != nil {
			return err
		}
		if eventStore != nil && event.EventType != "" {
			if err := eventStore.Append(txCtx, event); err != nil {
				return fmt.Errorf("ai: append terminal run event: %w", err)
			}
		}
		return nil
	})
}

func (r *Repository) ListRuns(ctx context.Context, orgID uuid.UUID, forecastType *ForecastType, status *RunStatus, limit int) ([]AIRun, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("ai: repository not configured")
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	args := []any{orgID}
	where := []string{"organization_id = $1"}
	if forecastType != nil {
		args = append(args, string(*forecastType))
		where = append(where, fmt.Sprintf("forecast_type = $%d", len(args)))
	}
	if status != nil {
		args = append(args, string(*status))
		where = append(where, fmt.Sprintf("status = $%d", len(args)))
	}
	args = append(args, limit)
	q := fmt.Sprintf(`SELECT id, organization_id, requested_by, requested_scope_type, requested_scope_id,
		effective_scope_snapshot, forecast_type, period_from, period_to, horizon_days,
		request_payload, feature_snapshot_id, model_definition_id, model_name,
		model_version, provider_key, prompt_template_version, status, operation_id,
		idempotency_key_hash, request_fingerprint, attempt_count, lease_owner,
		lease_generation, lease_expires_at, queued_at, started_at, finished_at,
		estimated_cost_micros, actual_cost_micros, tokens_input, tokens_output,
		error_code, error_message_safe, created_at, updated_at
		FROM ai_runs WHERE %s ORDER BY created_at DESC LIMIT $%d`, joinWhere(where), len(args))
	rows, err := r.db.ReadFromCtx(ctx).Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("ai: list runs: %w", err)
	}
	defer rows.Close()
	var out []AIRun
	for rows.Next() {
		var run AIRun
		if err := rows.Scan(&run.ID, &run.OrganizationID, &run.RequestedBy, &run.RequestedScopeType, &run.RequestedScopeID,
			&run.EffectiveScopeSnapshot, &run.ForecastType, &run.PeriodFrom, &run.PeriodTo, &run.HorizonDays,
			&run.RequestPayload, &run.FeatureSnapshotID, &run.ModelDefinitionID, &run.ModelName,
			&run.ModelVersion, &run.ProviderKey, &run.PromptTemplateVersion, &run.Status, &run.OperationID,
			&run.IdempotencyKeyHash, &run.RequestFingerprint, &run.AttemptCount, &run.LeaseOwner,
			&run.LeaseGeneration, &run.LeaseExpiresAt, &run.QueuedAt, &run.StartedAt, &run.FinishedAt,
			&run.EstimatedCostMicros, &run.ActualCostMicros, &run.InputTokens, &run.OutputTokens,
			&run.ErrorCode, &run.ErrorMessageSafe, &run.CreatedAt, &run.UpdatedAt); err != nil {
			return nil, fmt.Errorf("ai: scan run: %w", err)
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

// --- AIForecast ---

func (r *Repository) CreateForecast(ctx context.Context, f *AIForecast) error {
	if r == nil || r.db == nil || f == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `INSERT INTO ai_forecasts
		(id, organization_id, run_id, branch_id, warehouse_id, medicine_id,
		 forecast_date, predicted_units, lower_bound, upper_bound, confidence_level,
		 confidence_method, unit_code, predicted_revenue, currency_code, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`
	if f.ID == (uuid.UUID{}) {
		f.ID = uuid.New()
	}
	if f.CreatedAt.IsZero() {
		f.CreatedAt = time.Now().UTC()
	}
	_, err := r.db.FromCtx(ctx).Exec(ctx, q,
		f.ID, f.OrganizationID, f.RunID, f.BranchID, f.WarehouseID, f.MedicineID,
		f.ForecastDate, f.PredictedUnits, f.LowerBound, f.UpperBound, f.ConfidenceLevel,
		f.ConfidenceMethod, f.UnitCode, f.PredictedRevenue, f.CurrencyCode, f.CreatedAt)
	if err != nil {
		return fmt.Errorf("ai: create forecast: %w", err)
	}
	return nil
}

func (r *Repository) ListForecastsByRun(ctx context.Context, orgID, runID uuid.UUID) ([]AIForecast, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("ai: repository not configured")
	}
	q := `SELECT id, organization_id, run_id, branch_id, warehouse_id, medicine_id,
		forecast_date, predicted_units, lower_bound, upper_bound, confidence_level,
		confidence_method, unit_code, predicted_revenue, currency_code, created_at
		FROM ai_forecasts WHERE organization_id = $1 AND run_id = $2 ORDER BY forecast_date`
	rows, err := r.db.ReadFromCtx(ctx).Query(ctx, q, orgID, runID)
	if err != nil {
		return nil, fmt.Errorf("ai: list forecasts: %w", err)
	}
	defer rows.Close()
	var out []AIForecast
	for rows.Next() {
		var f AIForecast
		if err := rows.Scan(&f.ID, &f.OrganizationID, &f.RunID, &f.BranchID, &f.WarehouseID, &f.MedicineID,
			&f.ForecastDate, &f.PredictedUnits, &f.LowerBound, &f.UpperBound, &f.ConfidenceLevel,
			&f.ConfidenceMethod, &f.UnitCode, &f.PredictedRevenue, &f.CurrencyCode, &f.CreatedAt); err != nil {
			return nil, fmt.Errorf("ai: scan forecast: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// --- AIRecommendation ---

func (r *Repository) CreateRecommendation(ctx context.Context, rec *AIRecommendation) error {
	if r == nil || r.db == nil || rec == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `INSERT INTO ai_recommendations
		(id, organization_id, run_id, kind, branch_id, warehouse_id, medicine_id,
		 proposed_quantity, unit_code, rationale_code, rationale_text, confidence_class,
		 evidence, expires_at, status, version, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`
	if rec.ID == (uuid.UUID{}) {
		rec.ID = uuid.New()
	}
	now := time.Now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = now
	}
	if rec.Version == 0 {
		rec.Version = 1
	}
	_, err := r.db.FromCtx(ctx).Exec(ctx, q,
		rec.ID, rec.OrganizationID, rec.RunID, rec.Kind, rec.BranchID, rec.WarehouseID,
		rec.MedicineID, rec.ProposedQuantity, rec.UnitCode, rec.RationaleCode,
		rec.RationaleText, rec.ConfidenceClass, rec.Evidence, rec.ExpiresAt,
		rec.Status, rec.Version, rec.CreatedAt, rec.UpdatedAt)
	if err != nil {
		return fmt.Errorf("ai: create recommendation: %w", err)
	}
	return nil
}

func (r *Repository) FindRecommendation(ctx context.Context, orgID, id uuid.UUID) (*AIRecommendation, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("ai: repository not configured")
	}
	q := `SELECT id, organization_id, run_id, kind, branch_id, warehouse_id, medicine_id,
		proposed_quantity, unit_code, rationale_code, rationale_text, confidence_class,
		evidence, expires_at, status, version, created_at, updated_at
		FROM ai_recommendations WHERE organization_id = $1 AND id = $2`
	var rec AIRecommendation
	err := r.db.ReadFromCtx(ctx).QueryRow(ctx, q, orgID, id).Scan(
		&rec.ID, &rec.OrganizationID, &rec.RunID, &rec.Kind, &rec.BranchID, &rec.WarehouseID,
		&rec.MedicineID, &rec.ProposedQuantity, &rec.UnitCode, &rec.RationaleCode,
		&rec.RationaleText, &rec.ConfidenceClass, &rec.Evidence, &rec.ExpiresAt,
		&rec.Status, &rec.Version, &rec.CreatedAt, &rec.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("ai: find recommendation: %w", err)
	}
	return &rec, nil
}

func (r *Repository) UpdateRecommendationStatus(ctx context.Context, orgID, id uuid.UUID, status RecommendationStatus, version int64) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `UPDATE ai_recommendations SET status = $1, version = version + 1, updated_at = $2
		WHERE organization_id = $3 AND id = $4 AND version = $5`
	tag, err := r.db.FromCtx(ctx).Exec(ctx, q, status, time.Now().UTC(), orgID, id, version)
	if err != nil {
		return fmt.Errorf("ai: update recommendation status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

func (r *Repository) ReviewRecommendation(ctx context.Context, orgID, id uuid.UUID, status RecommendationStatus, version int64, decision *AIReviewDecision) error {
	if r == nil || r.db == nil || decision == nil {
		return fmt.Errorf("ai: repository and review decision are required")
	}
	return r.db.WithTx(ctx, func(txCtx context.Context) error {
		if err := r.UpdateRecommendationStatus(txCtx, orgID, id, status, version); err != nil {
			return err
		}
		if err := r.CreateReviewDecision(txCtx, decision); err != nil {
			return err
		}
		return nil
	})
}

// --- AIReviewDecision ---

func (r *Repository) CreateReviewDecision(ctx context.Context, d *AIReviewDecision) error {
	if r == nil || r.db == nil || d == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `INSERT INTO ai_review_decisions
		(id, organization_id, recommendation_id, reviewer_id, decision, reason,
		 recommendation_version, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`
	if d.ID == (uuid.UUID{}) {
		d.ID = uuid.New()
	}
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now().UTC()
	}
	_, err := r.db.FromCtx(ctx).Exec(ctx, q,
		d.ID, d.OrganizationID, d.RecommendationID, d.ReviewerID, d.Decision,
		d.Reason, d.RecommendationVersion, d.CreatedAt)
	if err != nil {
		return fmt.Errorf("ai: create review decision: %w", err)
	}
	return nil
}

// --- AIBudgetUsage ---

func (r *Repository) GetBudgetUsage(ctx context.Context, orgID uuid.UUID, period time.Time) (*AIBudgetUsage, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("ai: repository not configured")
	}
	q := `SELECT organization_id, budget_period, limit_cost_micros, reserved_cost_micros,
		spent_cost_micros, version, updated_at
		FROM ai_budget_usage WHERE organization_id = $1 AND budget_period = $2`
	var b AIBudgetUsage
	err := r.db.ReadFromCtx(ctx).QueryRow(ctx, q, orgID, period.UTC()).Scan(
		&b.OrganizationID, &b.BudgetPeriod, &b.LimitMicrosUSD, &b.ReservedMicrosUSD,
		&b.SpentMicrosUSD, &b.Version, &b.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("ai: get budget usage: %w", err)
	}
	return &b, nil
}

func (r *Repository) UpsertBudgetUsage(ctx context.Context, b *AIBudgetUsage) error {
	if r == nil || r.db == nil || b == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `INSERT INTO ai_budget_usage
		(organization_id, budget_period, limit_cost_micros, reserved_cost_micros,
		 spent_cost_micros, version, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (organization_id, budget_period) DO UPDATE SET
			limit_cost_micros = EXCLUDED.limit_cost_micros,
			reserved_cost_micros = EXCLUDED.reserved_cost_micros,
			spent_cost_micros = EXCLUDED.spent_cost_micros,
			version = ai_budget_usage.version + 1,
			updated_at = EXCLUDED.updated_at`
	if b.UpdatedAt.IsZero() {
		b.UpdatedAt = time.Now().UTC()
	}
	if b.Version == 0 {
		b.Version = 1
	}
	_, err := r.db.FromCtx(ctx).Exec(ctx, q,
		b.OrganizationID, b.BudgetPeriod.UTC(), b.LimitMicrosUSD, b.ReservedMicrosUSD,
		b.SpentMicrosUSD, b.Version, b.UpdatedAt)
	if err != nil {
		return fmt.Errorf("ai: upsert budget usage: %w", err)
	}
	return nil
}

func (r *Repository) ReserveBudget(ctx context.Context, orgID uuid.UUID, period time.Time, amount CostMicrosUSD) (bool, error) {
	if r == nil || r.db == nil {
		return false, fmt.Errorf("ai: repository not configured")
	}
	q := `UPDATE ai_budget_usage
		SET reserved_cost_micros = reserved_cost_micros + $1,
		    version = version + 1, updated_at = $2
		WHERE organization_id = $3 AND budget_period = $4
		  AND spent_cost_micros + reserved_cost_micros + $1 <= limit_cost_micros
		RETURNING version`
	tag, err := r.db.FromCtx(ctx).Exec(ctx, q, amount, time.Now().UTC(), orgID, period.UTC())
	if err != nil {
		return false, fmt.Errorf("ai: reserve budget: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *Repository) SettleBudget(ctx context.Context, orgID uuid.UUID, period time.Time, reserved, actual CostMicrosUSD) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `UPDATE ai_budget_usage
		SET reserved_cost_micros = reserved_cost_micros - $1,
		    spent_cost_micros = spent_cost_micros + $2,
		    version = version + 1, updated_at = $3
		WHERE organization_id = $4 AND budget_period = $5`
	_, err := r.db.FromCtx(ctx).Exec(ctx, q, reserved, actual, time.Now().UTC(), orgID, period.UTC())
	if err != nil {
		return fmt.Errorf("ai: settle budget: %w", err)
	}
	return nil
}

func (r *Repository) ReleaseBudget(ctx context.Context, orgID uuid.UUID, period time.Time, amount CostMicrosUSD) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `UPDATE ai_budget_usage
		SET reserved_cost_micros = GREATEST(0, reserved_cost_micros - $1),
		    version = version + 1, updated_at = $2
		WHERE organization_id = $3 AND budget_period = $4`
	_, err := r.db.FromCtx(ctx).Exec(ctx, q, amount, time.Now().UTC(), orgID, period.UTC())
	if err != nil {
		return fmt.Errorf("ai: release budget: %w", err)
	}
	return nil
}

// --- AIProviderAttempt ---

func (r *Repository) CreateProviderAttempt(ctx context.Context, a *AIProviderAttempt) error {
	if r == nil || r.db == nil || a == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `INSERT INTO ai_provider_attempts
		(id, organization_id, run_id, attempt_number, provider_key, model_name,
		 request_hash, started_at, finished_at, latency_ms, input_tokens, output_tokens,
		 estimated_cost_micros, actual_cost_micros, outcome, provider_error_class,
		 retryable, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`
	if a.ID == (uuid.UUID{}) {
		a.ID = uuid.New()
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	_, err := r.db.FromCtx(ctx).Exec(ctx, q,
		a.ID, a.OrganizationID, a.RunID, a.AttemptNumber, a.ProviderKey, a.ModelName,
		a.RequestHash, a.StartedAt, a.FinishedAt, a.LatencyMillis, a.InputTokens,
		a.OutputTokens, a.EstimatedCostMicros, a.ActualCostMicros, a.Outcome,
		a.ProviderErrorClass, a.Retryable, a.CreatedAt)
	if err != nil {
		return fmt.Errorf("ai: create provider attempt: %w", err)
	}
	return nil
}

// --- AIEvaluationRun ---

func (r *Repository) CreateEvaluationRun(ctx context.Context, e *AIEvaluationRun) error {
	if r == nil || r.db == nil || e == nil {
		return fmt.Errorf("ai: repository not configured")
	}
	q := `INSERT INTO ai_evaluation_runs
		(id, organization_id, capability, model_definition_id, model_name,
		 model_version, feature_schema_version, evaluation_from, evaluation_to,
		 metrics, dataset_checksum, created_by, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`
	if e.ID == (uuid.UUID{}) {
		e.ID = uuid.New()
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	_, err := r.db.FromCtx(ctx).Exec(ctx, q,
		e.ID, e.OrganizationID, e.Capability, e.ModelDefinitionID, e.ModelName,
		e.ModelVersion, e.FeatureSchemaVersion, e.EvaluationFrom, e.EvaluationTo,
		e.Metrics, e.DatasetChecksum, e.CreatedBy, e.CreatedAt)
	if err != nil {
		return fmt.Errorf("ai: create evaluation run: %w", err)
	}
	return nil
}

// --- helpers ---

func joinWhere(parts []string) string {
	if len(parts) == 0 {
		return "1=1"
	}
	result := parts[0]
	for i := 1; i < len(parts); i++ {
		result += " AND " + parts[i]
	}
	return result
}
