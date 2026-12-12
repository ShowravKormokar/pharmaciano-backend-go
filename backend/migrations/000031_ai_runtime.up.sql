-- Migration 000013 created a request/result hybrid table. Preserve its data
-- under a legacy name while giving the current AI repository its output schema.
ALTER TABLE ai_forecasts RENAME TO ai_forecasts_legacy_013;

CREATE TABLE ai_model_definitions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code TEXT NOT NULL,
    version TEXT NOT NULL,
    capability TEXT NOT NULL CHECK (capability IN ('demand', 'restock', 'business_summary', 'product_mix', 'expiry_risk')),
    provider_key TEXT NOT NULL,
    model_name TEXT NOT NULL,
    input_schema_version TEXT NOT NULL,
    output_schema_version TEXT NOT NULL,
    feature_schema_version TEXT NOT NULL,
    is_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    policy_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT uq_ai_model_definition_code_version UNIQUE (code, version)
);

CREATE TABLE ai_feature_snapshots (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    scope_type TEXT NOT NULL CHECK (scope_type IN ('org', 'branch', 'warehouse', 'medicine')),
    scope_id UUID,
    dataset_name TEXT NOT NULL,
    dataset_version TEXT NOT NULL,
    feature_schema_version TEXT NOT NULL,
    data_cutoff_at TIMESTAMPTZ NOT NULL,
    period_from TIMESTAMPTZ NOT NULL,
    period_to TIMESTAMPTZ NOT NULL,
    horizon_days INTEGER NOT NULL CHECK (horizon_days > 0),
    source_watermarks JSONB NOT NULL DEFAULT '{}'::jsonb,
    feature_payload JSONB NOT NULL,
    artifact_key TEXT,
    artifact_version TEXT,
    input_checksum CHAR(64) NOT NULL,
    row_count BIGINT NOT NULL CHECK (row_count >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ,
    CONSTRAINT ck_ai_snapshot_period CHECK (period_from < period_to),
    CONSTRAINT uq_ai_feature_snapshot_org_id UNIQUE (organization_id, id)
);
CREATE INDEX ix_ai_feature_snapshots_org_cutoff
    ON ai_feature_snapshots (organization_id, data_cutoff_at DESC);

CREATE TABLE ai_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    requested_by UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    requested_scope_type TEXT NOT NULL CHECK (requested_scope_type IN ('org', 'branch', 'warehouse', 'medicine')),
    requested_scope_id UUID,
    effective_scope_snapshot JSONB NOT NULL DEFAULT '{}'::jsonb,
    forecast_type TEXT NOT NULL CHECK (forecast_type IN ('demand', 'restock', 'business_summary', 'product_mix', 'expiry_risk')),
    period_from TIMESTAMPTZ NOT NULL,
    period_to TIMESTAMPTZ NOT NULL,
    horizon_days INTEGER NOT NULL CHECK (horizon_days > 0),
    request_payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    feature_snapshot_id UUID,
    model_definition_id UUID REFERENCES ai_model_definitions(id) ON DELETE RESTRICT,
    model_name TEXT NOT NULL,
    model_version TEXT NOT NULL DEFAULT '',
    provider_key TEXT NOT NULL,
    prompt_template_version TEXT,
    status TEXT NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'preparing_features', 'running', 'validating', 'succeeded',
                          'succeeded_with_fallback', 'failed', 'cancel_requested', 'cancelled', 'expired')),
    operation_id UUID NOT NULL DEFAULT gen_random_uuid(),
    idempotency_key_hash TEXT,
    request_fingerprint CHAR(64) NOT NULL,
    attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    lease_owner TEXT,
    lease_generation BIGINT NOT NULL DEFAULT 0 CHECK (lease_generation >= 0),
    lease_expires_at TIMESTAMPTZ,
    queued_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    estimated_cost_micros BIGINT NOT NULL DEFAULT 0 CHECK (estimated_cost_micros >= 0),
    actual_cost_micros BIGINT NOT NULL DEFAULT 0 CHECK (actual_cost_micros >= 0),
    tokens_input BIGINT CHECK (tokens_input >= 0),
    tokens_output BIGINT CHECK (tokens_output >= 0),
    error_code TEXT,
    error_message_safe TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT ck_ai_run_period CHECK (period_from < period_to),
    CONSTRAINT uq_ai_run_org_id UNIQUE (organization_id, id),
    CONSTRAINT uq_ai_run_operation UNIQUE (organization_id, operation_id),
    CONSTRAINT fk_ai_run_snapshot FOREIGN KEY (organization_id, feature_snapshot_id)
        REFERENCES ai_feature_snapshots (organization_id, id) ON DELETE RESTRICT
);
CREATE UNIQUE INDEX uq_ai_run_idempotency
    ON ai_runs (organization_id, idempotency_key_hash)
    WHERE idempotency_key_hash IS NOT NULL;
CREATE INDEX ix_ai_runs_org_created
    ON ai_runs (organization_id, created_at DESC, id DESC);
CREATE INDEX ix_ai_runs_org_status_queued
    ON ai_runs (organization_id, status, queued_at);
CREATE INDEX ix_ai_runs_expired_lease
    ON ai_runs (lease_expires_at)
    WHERE status IN ('running', 'preparing_features', 'validating');
CREATE INDEX ix_ai_runs_org_scope_type
    ON ai_runs (organization_id, requested_scope_type, requested_scope_id, forecast_type);

CREATE TABLE ai_forecasts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    run_id UUID NOT NULL,
    branch_id UUID REFERENCES branches(id) ON DELETE SET NULL,
    warehouse_id UUID REFERENCES warehouses(id) ON DELETE SET NULL,
    medicine_id UUID REFERENCES medicines(id) ON DELETE SET NULL,
    forecast_date DATE NOT NULL,
    predicted_units NUMERIC(20, 6) NOT NULL CHECK (predicted_units >= 0),
    lower_bound NUMERIC(20, 6) CHECK (lower_bound >= 0),
    upper_bound NUMERIC(20, 6) CHECK (upper_bound >= 0),
    confidence_level NUMERIC(5, 4) CHECK (confidence_level BETWEEN 0 AND 1),
    confidence_method TEXT,
    unit_code TEXT NOT NULL,
    predicted_revenue NUMERIC(20, 6) CHECK (predicted_revenue >= 0),
    currency_code CHAR(3),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT fk_ai_forecast_run FOREIGN KEY (organization_id, run_id)
        REFERENCES ai_runs (organization_id, id) ON DELETE CASCADE,
    CONSTRAINT ck_ai_forecast_bounds CHECK (
        (lower_bound IS NULL OR lower_bound <= predicted_units)
        AND (upper_bound IS NULL OR upper_bound >= predicted_units)
        AND (lower_bound IS NULL OR upper_bound IS NULL OR lower_bound <= upper_bound)
    )
);
CREATE UNIQUE INDEX uq_ai_forecast_dimension_date ON ai_forecasts (
    run_id,
    COALESCE(branch_id, '00000000-0000-0000-0000-000000000000'::uuid),
    COALESCE(warehouse_id, '00000000-0000-0000-0000-000000000000'::uuid),
    COALESCE(medicine_id, '00000000-0000-0000-0000-000000000000'::uuid),
    forecast_date
);
CREATE INDEX ix_ai_forecasts_org_run_date ON ai_forecasts (organization_id, run_id, forecast_date);

CREATE TABLE ai_recommendations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    run_id UUID NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('reorder', 'expiry_risk', 'product_mix', 'anomaly_review')),
    branch_id UUID REFERENCES branches(id) ON DELETE SET NULL,
    warehouse_id UUID REFERENCES warehouses(id) ON DELETE SET NULL,
    medicine_id UUID REFERENCES medicines(id) ON DELETE SET NULL,
    proposed_quantity NUMERIC(20, 6) CHECK (proposed_quantity >= 0),
    unit_code TEXT,
    rationale_code TEXT NOT NULL,
    rationale_text TEXT NOT NULL,
    confidence_class TEXT,
    evidence JSONB NOT NULL DEFAULT '{}'::jsonb,
    expires_at TIMESTAMPTZ,
    status TEXT NOT NULL DEFAULT 'pending_review'
        CHECK (status IN ('pending_review', 'accepted', 'rejected', 'deferred', 'expired', 'superseded')),
    version BIGINT NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT fk_ai_recommendation_run FOREIGN KEY (organization_id, run_id)
        REFERENCES ai_runs (organization_id, id) ON DELETE CASCADE,
    CONSTRAINT uq_ai_recommendation_org_id UNIQUE (organization_id, id)
);
CREATE INDEX ix_ai_recommendations_org_status ON ai_recommendations (organization_id, status, created_at DESC);

CREATE TABLE ai_review_decisions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    recommendation_id UUID NOT NULL,
    reviewer_id UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    decision TEXT NOT NULL CHECK (decision IN ('accepted', 'rejected', 'deferred')),
    reason TEXT,
    recommendation_version BIGINT NOT NULL CHECK (recommendation_version > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT fk_ai_review_recommendation FOREIGN KEY (organization_id, recommendation_id)
        REFERENCES ai_recommendations (organization_id, id) ON DELETE CASCADE
);
CREATE INDEX ix_ai_review_decisions_recommendation
    ON ai_review_decisions (organization_id, recommendation_id, created_at);

CREATE TABLE ai_budget_usage (
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    budget_period TIMESTAMPTZ NOT NULL,
    limit_cost_micros BIGINT NOT NULL CHECK (limit_cost_micros >= 0),
    reserved_cost_micros BIGINT NOT NULL DEFAULT 0 CHECK (reserved_cost_micros >= 0),
    spent_cost_micros BIGINT NOT NULL DEFAULT 0 CHECK (spent_cost_micros >= 0),
    version BIGINT NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, budget_period)
);

CREATE TABLE ai_provider_attempts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    run_id UUID NOT NULL,
    attempt_number INTEGER NOT NULL CHECK (attempt_number > 0),
    provider_key TEXT NOT NULL,
    model_name TEXT NOT NULL,
    request_hash CHAR(64) NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ,
    latency_ms BIGINT CHECK (latency_ms >= 0),
    input_tokens BIGINT CHECK (input_tokens >= 0),
    output_tokens BIGINT CHECK (output_tokens >= 0),
    estimated_cost_micros BIGINT NOT NULL DEFAULT 0 CHECK (estimated_cost_micros >= 0),
    actual_cost_micros BIGINT NOT NULL DEFAULT 0 CHECK (actual_cost_micros >= 0),
    outcome TEXT NOT NULL,
    provider_error_class TEXT,
    retryable BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT fk_ai_attempt_run FOREIGN KEY (organization_id, run_id)
        REFERENCES ai_runs (organization_id, id) ON DELETE CASCADE,
    CONSTRAINT uq_ai_provider_attempt_number UNIQUE (organization_id, run_id, attempt_number)
);
CREATE INDEX ix_ai_provider_attempts_created ON ai_provider_attempts (organization_id, created_at DESC);

CREATE TABLE ai_evaluation_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    capability TEXT NOT NULL CHECK (capability IN ('demand', 'restock', 'business_summary', 'product_mix', 'expiry_risk')),
    model_definition_id UUID REFERENCES ai_model_definitions(id) ON DELETE RESTRICT,
    model_name TEXT NOT NULL,
    model_version TEXT NOT NULL,
    feature_schema_version TEXT NOT NULL,
    evaluation_from TIMESTAMPTZ NOT NULL,
    evaluation_to TIMESTAMPTZ NOT NULL,
    metrics JSONB NOT NULL,
    dataset_checksum CHAR(64) NOT NULL,
    created_by UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT ck_ai_evaluation_period CHECK (evaluation_from < evaluation_to)
);
