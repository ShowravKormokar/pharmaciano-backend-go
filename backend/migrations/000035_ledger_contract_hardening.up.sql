-- Ledger contract hardening: preserve existing evidence and add missing
-- database invariants required for production posting.

ALTER TABLE ledger_accounts
  ADD COLUMN IF NOT EXISTS is_control_account BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN IF NOT EXISTS control_account_kind VARCHAR(40);

UPDATE ledger_accounts
SET is_control_account = TRUE,
    control_account_kind = CASE code
      WHEN '1100' THEN 'accounts_receivable'
      WHEN '1200' THEN 'inventory'
      WHEN '2000' THEN 'accounts_payable'
      WHEN '2100' THEN 'tax_payable'
      ELSE NULL
    END
WHERE code IN ('1100', '1200', '2000', '2100');

ALTER TABLE ledger_accounts
  ADD CONSTRAINT ck_ledger_accounts_control_kind
    CHECK (
      (is_control_account AND control_account_kind IS NOT NULL)
      OR (NOT is_control_account AND control_account_kind IS NULL)
    ),
  ADD CONSTRAINT ck_ledger_accounts_normal_side
    CHECK (
      (account_type IN ('asset', 'expense') AND normal_side = 'debit')
      OR (account_type IN ('liability', 'equity', 'revenue') AND normal_side = 'credit')
    );

ALTER TABLE ledger_journals
  ADD COLUMN IF NOT EXISTS posting_rule_code VARCHAR(80),
  ADD COLUMN IF NOT EXISTS posting_rule_version BIGINT,
  ADD CONSTRAINT ck_ledger_source_module
    CHECK (source_module IN (
      'manual','sale','purchase','payment','adjustment','inventory',
      'sale_return','purchase_payment','sale_payment',
      'warehouse_transfer','inventory_adjustment','inventory_expiry'
    )),
  ADD CONSTRAINT ck_ledger_journals_posting_rule
    CHECK (
      (posting_rule_code IS NULL AND posting_rule_version IS NULL)
      OR (posting_rule_code IS NOT NULL AND posting_rule_version > 0)
    );

ALTER TABLE ledger_lines
  ADD COLUMN IF NOT EXISTS party_type VARCHAR(20),
  ADD COLUMN IF NOT EXISTS party_id UUID,
  ADD CONSTRAINT ck_ledger_lines_party
    CHECK (
      (party_type IS NULL AND party_id IS NULL)
      OR (party_type IN ('customer','supplier') AND party_id IS NOT NULL)
    );

ALTER TABLE ledger_source_postings
  ADD CONSTRAINT ck_ledger_source_posting_source
    CHECK (source_type IN (
      'manual','sale','purchase','payment','adjustment','inventory',
      'sale_return','purchase_payment','sale_payment',
      'warehouse_transfer','inventory_adjustment','inventory_expiry'
    )),
  ADD CONSTRAINT ck_ledger_source_posting_kind
    CHECK (posting_kind IN (
      'recognition','cogs','payment','settlement','inventory_accrual',
      'payable_recognition','receivable_recognition','write_off',
      'stock_shortage','purchase_return','sale_return','opening_balance','reversal'
    )),
  ADD CONSTRAINT ck_ledger_source_payload_hash
    CHECK (payload_hash ~ '^[0-9a-f]{64}$');

ALTER TABLE ledger_subledger_accounts
  ADD COLUMN IF NOT EXISTS credit_limit_minor BIGINT,
  ADD CONSTRAINT ck_ledger_subledger_credit_limit
    CHECK (credit_limit_minor IS NULL OR credit_limit_minor >= 0);

ALTER TABLE ledger_subledger_balances
  ADD CONSTRAINT ck_ledger_subledger_outstanding
    CHECK (outstanding_minor >= 0);

CREATE OR REPLACE FUNCTION ledger_validate_posted_transition()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE
  org_currency CHAR(3);
  period_status VARCHAR(20);
BEGIN
  IF TG_OP = 'UPDATE' AND OLD.status = 'draft' AND NEW.status = 'posted' THEN
    SELECT o.currency INTO org_currency
    FROM organizations o
    WHERE o.id = NEW.organization_id AND o.deleted_at IS NULL;
    IF NOT FOUND OR org_currency IS DISTINCT FROM NEW.currency_code THEN
      RAISE EXCEPTION 'journal currency does not match organization functional currency'
        USING ERRCODE = '23514';
    END IF;

    SELECT status INTO period_status
    FROM ledger_periods
    WHERE id = NEW.period_id
      AND organization_id = NEW.organization_id
      AND deleted_at IS NULL
    FOR SHARE;
    IF NOT FOUND OR period_status <> 'open'
       OR NEW.journal_date::date NOT BETWEEN
          (SELECT start_date FROM ledger_periods WHERE id = NEW.period_id)
          AND (SELECT end_date FROM ledger_periods WHERE id = NEW.period_id) THEN
      RAISE EXCEPTION 'journal is outside an open fiscal period'
        USING ERRCODE = '23514';
    END IF;

    IF EXISTS (
      SELECT 1
      FROM ledger_lines l
      JOIN ledger_accounts a
        ON a.organization_id = l.organization_id AND a.id = l.account_id
      WHERE l.organization_id = NEW.organization_id
        AND l.journal_id = NEW.id
        AND l.deleted_at IS NULL
        AND (NOT a.is_active OR NOT a.is_postable)
    ) THEN
      RAISE EXCEPTION 'posted journal references inactive or non-postable accounts'
        USING ERRCODE = '23514';
    END IF;

    IF NEW.source_module = 'manual' AND EXISTS (
      SELECT 1
      FROM ledger_lines l
      JOIN ledger_accounts a
        ON a.organization_id = l.organization_id AND a.id = l.account_id
      WHERE l.organization_id = NEW.organization_id
        AND l.journal_id = NEW.id
        AND l.deleted_at IS NULL
        AND a.is_control_account
    ) THEN
      RAISE EXCEPTION 'manual journal cannot post to a control account'
        USING ERRCODE = '23514';
    END IF;
  END IF;
  RETURN NEW;
END;
$$;

CREATE CONSTRAINT TRIGGER tr_ledger_validate_posted_transition
AFTER UPDATE ON ledger_journals
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION ledger_validate_posted_transition();

CREATE OR REPLACE FUNCTION ledger_source_posting_immutable()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'ledger source posting records are immutable'
    USING ERRCODE = '23514';
END;
$$;
CREATE TRIGGER tr_ledger_source_postings_immutable
BEFORE UPDATE OR DELETE ON ledger_source_postings
FOR EACH ROW EXECUTE FUNCTION ledger_source_posting_immutable();

CREATE TABLE ledger_posting_rule_versions (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
  rule_code VARCHAR(80) NOT NULL,
  version BIGINT NOT NULL CHECK (version > 0),
  effective_from DATE NOT NULL,
  effective_to DATE,
  mapping JSONB NOT NULL,
  status VARCHAR(20) NOT NULL DEFAULT 'draft'
    CHECK (status IN ('draft','active','deactivated')),
  approved_by UUID REFERENCES users(id) ON DELETE RESTRICT,
  approved_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ,
  UNIQUE (organization_id, id),
  UNIQUE (organization_id, rule_code, version),
  CHECK (effective_to IS NULL OR effective_from <= effective_to)
);
CREATE INDEX ix_ledger_posting_rules_org_active
  ON ledger_posting_rule_versions(organization_id, rule_code, effective_from)
  WHERE deleted_at IS NULL AND status = 'active';

CREATE TABLE ledger_balance_snapshots (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
  account_id UUID NOT NULL,
  branch_id UUID,
  period_id UUID NOT NULL,
  debit_total_minor BIGINT NOT NULL DEFAULT 0 CHECK (debit_total_minor >= 0),
  credit_total_minor BIGINT NOT NULL DEFAULT 0 CHECK (credit_total_minor >= 0),
  as_of TIMESTAMPTZ NOT NULL,
  generation BIGINT NOT NULL DEFAULT 1 CHECK (generation > 0),
  generated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  FOREIGN KEY (organization_id, account_id)
    REFERENCES ledger_accounts(organization_id, id) ON DELETE RESTRICT,
  FOREIGN KEY (organization_id, period_id)
    REFERENCES ledger_periods(organization_id, id) ON DELETE RESTRICT,
  FOREIGN KEY (organization_id, branch_id)
    REFERENCES branches(organization_id, id) ON DELETE RESTRICT
);
CREATE UNIQUE INDEX ux_ledger_balance_snapshots_org_key
  ON ledger_balance_snapshots(organization_id, account_id, period_id, generation)
  WHERE branch_id IS NULL;
CREATE UNIQUE INDEX ux_ledger_balance_snapshots_org_branch_key
  ON ledger_balance_snapshots(organization_id, account_id, period_id, branch_id, generation)
  WHERE branch_id IS NOT NULL;
CREATE INDEX ix_ledger_balance_snapshots_org_period
  ON ledger_balance_snapshots(organization_id, period_id, account_id);

CREATE TABLE ledger_reconciliation_runs (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
  kind VARCHAR(40) NOT NULL,
  window_start TIMESTAMPTZ NOT NULL,
  window_end TIMESTAMPTZ NOT NULL,
  status VARCHAR(20) NOT NULL
    CHECK (status IN ('running','completed','failed')),
  mismatch_count INTEGER NOT NULL DEFAULT 0 CHECK (mismatch_count >= 0),
  started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  completed_at TIMESTAMPTZ,
  evidence_ref TEXT,
  created_by UUID REFERENCES users(id) ON DELETE RESTRICT,
  UNIQUE (organization_id, id),
  CHECK (window_start <= window_end),
  CHECK ((status = 'running' AND completed_at IS NULL)
      OR (status IN ('completed','failed') AND completed_at IS NOT NULL))
);
CREATE INDEX ix_ledger_reconciliation_runs_org_created
  ON ledger_reconciliation_runs(organization_id, started_at DESC, id DESC);

CREATE TABLE ledger_reconciliation_exceptions (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID NOT NULL,
  run_id UUID NOT NULL,
  exception_code VARCHAR(80) NOT NULL,
  source_ref VARCHAR(500),
  expected_value NUMERIC(30,4),
  actual_value NUMERIC(30,4),
  difference_minor BIGINT,
  status VARCHAR(20) NOT NULL DEFAULT 'open'
    CHECK (status IN ('open','investigating','resolved','dismissed')),
  resolution_reason TEXT,
  resolved_by UUID REFERENCES users(id) ON DELETE RESTRICT,
  resolved_at TIMESTAMPTZ,
  detected_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  FOREIGN KEY (organization_id, run_id)
    REFERENCES ledger_reconciliation_runs(organization_id, id) ON DELETE RESTRICT,
  CHECK (
    (status = 'open' AND resolution_reason IS NULL AND resolved_by IS NULL AND resolved_at IS NULL)
    OR (status <> 'open')
  )
);

CREATE INDEX ix_ledger_reconciliation_exceptions_org_status
  ON ledger_reconciliation_exceptions(organization_id, status, detected_at DESC);
