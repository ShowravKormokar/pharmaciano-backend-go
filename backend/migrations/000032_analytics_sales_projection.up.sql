-- Analytics sales-first projection tables.
-- Additive only: source facts and the shared outbox remain in their owners.

CREATE UNIQUE INDEX IF NOT EXISTS ux_branches_org_id
  ON branches (organization_id, id);

CREATE TABLE analytics_sales_daily (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
  branch_id UUID NOT NULL,
  business_date DATE NOT NULL,
  currency CHAR(3) NOT NULL DEFAULT 'BDT',
  completed_sale_count BIGINT NOT NULL DEFAULT 0 CHECK (completed_sale_count >= 0),
  gross_sales BIGINT NOT NULL DEFAULT 0 CHECK (gross_sales >= 0),
  discount_total BIGINT NOT NULL DEFAULT 0 CHECK (discount_total >= 0),
  tax_total BIGINT NOT NULL DEFAULT 0 CHECK (tax_total >= 0),
  net_sales BIGINT NOT NULL DEFAULT 0 CHECK (net_sales >= 0),
  return_total BIGINT NOT NULL DEFAULT 0 CHECK (return_total >= 0),
  units_sold BIGINT NOT NULL DEFAULT 0 CHECK (units_sold >= 0),
  projection_version INTEGER NOT NULL DEFAULT 1 CHECK (projection_version > 0),
  source_status VARCHAR(16) NOT NULL DEFAULT 'current'
    CHECK (source_status IN ('current','delayed','rebuilding','degraded')),
  data_as_of TIMESTAMPTZ,
  source_watermark TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT ck_analytics_sales_daily_bdt CHECK (currency = 'BDT'),
  CONSTRAINT ux_analytics_sales_daily_grain
    UNIQUE (organization_id, branch_id, business_date, currency),
  CONSTRAINT fk_analytics_sales_daily_org_branch
    FOREIGN KEY (organization_id, branch_id)
    REFERENCES branches (organization_id, id) ON DELETE CASCADE
);
CREATE INDEX ix_analytics_sales_daily_org_date
  ON analytics_sales_daily (organization_id, business_date DESC, branch_id);
CREATE TRIGGER tr_analytics_sales_daily_upd BEFORE UPDATE ON analytics_sales_daily
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE analytics_sales_daily_contribution (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
  branch_id UUID NOT NULL,
  business_date DATE NOT NULL,
  currency CHAR(3) NOT NULL,
  event_id UUID NOT NULL,
  source_module VARCHAR(64) NOT NULL,
  aggregate_type VARCHAR(64) NOT NULL,
  aggregate_id UUID NOT NULL,
  aggregate_version BIGINT NOT NULL CHECK (aggregate_version > 0),
  source_operation_id UUID,
  occurred_at TIMESTAMPTZ NOT NULL,
  completed_sale_count_delta BIGINT NOT NULL DEFAULT 0,
  gross_sales_delta BIGINT NOT NULL DEFAULT 0,
  discount_total_delta BIGINT NOT NULL DEFAULT 0,
  tax_total_delta BIGINT NOT NULL DEFAULT 0,
  net_sales_delta BIGINT NOT NULL DEFAULT 0,
  return_total_delta BIGINT NOT NULL DEFAULT 0,
  units_sold_delta BIGINT NOT NULL DEFAULT 0,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT uq_analytics_sales_contribution_event UNIQUE (event_id),
  CONSTRAINT ck_analytics_sales_contribution_bdt CHECK (currency = 'BDT'),
  CONSTRAINT fk_analytics_sales_contribution_org_branch
    FOREIGN KEY (organization_id, branch_id)
    REFERENCES branches (organization_id, id) ON DELETE CASCADE
);
CREATE INDEX ix_analytics_sales_contribution_org_date
  ON analytics_sales_daily_contribution (organization_id, business_date, branch_id);

CREATE TABLE analytics_projection_checkpoints (
  consumer_name VARCHAR(128) NOT NULL,
  organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
  projection_name VARCHAR(128) NOT NULL,
  schema_version INTEGER NOT NULL CHECK (schema_version > 0),
  source_cursor TEXT,
  source_sequence BIGINT,
  watermark TIMESTAMPTZ,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (organization_id, consumer_name, projection_name)
);

CREATE TABLE analytics_projection_failures (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID REFERENCES organizations(id) ON DELETE CASCADE,
  event_id UUID NOT NULL,
  consumer_name VARCHAR(128) NOT NULL,
  projection_name VARCHAR(128),
  error_class VARCHAR(48) NOT NULL,
  attempt_count INTEGER NOT NULL DEFAULT 1 CHECK (attempt_count > 0),
  first_failed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_failed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  next_retry_at TIMESTAMPTZ,
  diagnostic TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_analytics_projection_failure_event_consumer
  ON analytics_projection_failures (event_id, consumer_name);
CREATE TRIGGER tr_analytics_projection_failures_upd BEFORE UPDATE ON analytics_projection_failures
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE analytics_projection_runs (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID REFERENCES organizations(id) ON DELETE CASCADE,
  projection_name VARCHAR(128) NOT NULL,
  projection_version INTEGER NOT NULL CHECK (projection_version > 0),
  status VARCHAR(32) NOT NULL,
  source_watermark TEXT,
  started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  completed_at TIMESTAMPTZ,
  reason TEXT,
  details JSONB NOT NULL DEFAULT '{}'::jsonb,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE analytics_reconciliation_runs (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID REFERENCES organizations(id) ON DELETE CASCADE,
  projection_name VARCHAR(128) NOT NULL,
  source_name VARCHAR(128) NOT NULL,
  projection_version INTEGER NOT NULL CHECK (projection_version > 0),
  status VARCHAR(32) NOT NULL,
  source_as_of TIMESTAMPTZ,
  source_watermark TEXT,
  started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  completed_at TIMESTAMPTZ,
  mismatch_count BIGINT NOT NULL DEFAULT 0 CHECK (mismatch_count >= 0),
  severity VARCHAR(16),
  details JSONB NOT NULL DEFAULT '{}'::jsonb,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE analytics_dimension_snapshots (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
  branch_id UUID,
  dimension_type VARCHAR(64) NOT NULL,
  dimension_id UUID NOT NULL,
  effective_from TIMESTAMPTZ NOT NULL,
  effective_to TIMESTAMPTZ,
  label TEXT NOT NULL,
  attributes JSONB NOT NULL DEFAULT '{}'::jsonb,
  source_version TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ,
  CONSTRAINT ck_analytics_dimension_period
    CHECK (effective_to IS NULL OR effective_to > effective_from)
);
CREATE UNIQUE INDEX uq_analytics_dimension_snapshot
  ON analytics_dimension_snapshots (
    organization_id, dimension_type, dimension_id, effective_from
  );
