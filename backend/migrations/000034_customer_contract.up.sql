-- Customer contract hardening. This migration is additive: it does not rewrite
-- or anonymize existing customer identities.

ALTER TABLE customers
  ADD COLUMN IF NOT EXISTS version BIGINT NOT NULL DEFAULT 1 CHECK (version > 0),
  ADD COLUMN IF NOT EXISTS created_by UUID REFERENCES users(id) ON DELETE SET NULL,
  ADD COLUMN IF NOT EXISTS updated_by UUID REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE customers DROP CONSTRAINT IF EXISTS customers_gender_check;
ALTER TABLE customers ADD CONSTRAINT customers_gender_check
  CHECK (gender IS NULL OR gender IN ('male','female','other','unknown'));

ALTER TABLE branches
  ADD CONSTRAINT uq_branches_org_id UNIQUE (organization_id, id);

ALTER TABLE customers
  ADD CONSTRAINT uq_customers_org_id UNIQUE (organization_id, id);

CREATE TABLE customer_branch_visibility (
  organization_id UUID NOT NULL,
  customer_id     UUID NOT NULL,
  branch_id       UUID NOT NULL,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_by      UUID REFERENCES users(id) ON DELETE SET NULL,
  PRIMARY KEY (customer_id, branch_id),
  CONSTRAINT fk_customer_visibility_org_customer
    FOREIGN KEY (organization_id, customer_id)
    REFERENCES customers (organization_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_customer_visibility_org_branch
    FOREIGN KEY (organization_id, branch_id)
    REFERENCES branches (organization_id, id) ON DELETE CASCADE
);

CREATE INDEX ix_customer_visibility_org_branch_customer
  ON customer_branch_visibility (organization_id, branch_id, customer_id);

CREATE TABLE customer_consents (
  id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id UUID NOT NULL,
  customer_id     UUID NOT NULL,
  purpose         VARCHAR(50) NOT NULL,
  channel         VARCHAR(50) NOT NULL,
  decision        VARCHAR(20) NOT NULL CHECK (decision IN ('granted','withdrawn')),
  evidence        VARCHAR(255),
  expires_at      TIMESTAMPTZ,
  actor_id        UUID REFERENCES users(id) ON DELETE SET NULL,
  recorded_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT fk_customer_consent_org_customer
    FOREIGN KEY (organization_id, customer_id)
    REFERENCES customers (organization_id, id) ON DELETE CASCADE
);

CREATE INDEX ix_customer_consents_latest
  ON customer_consents (organization_id, customer_id, purpose, channel, recorded_at DESC);

CREATE TABLE customer_code_counters (
  organization_id UUID PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
  last_value      BIGINT NOT NULL DEFAULT 0 CHECK (last_value >= 0),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

UPDATE customers SET is_active = false WHERE deleted_at IS NOT NULL AND is_active;

INSERT INTO customer_code_counters (organization_id, last_value)
SELECT organization_id,
       COALESCE(MAX(NULLIF(regexp_replace(code, '[^0-9]', '', 'g'), '')::bigint), 0)
FROM customers
WHERE code IS NOT NULL
GROUP BY organization_id
ON CONFLICT (organization_id) DO UPDATE
SET last_value = GREATEST(customer_code_counters.last_value, EXCLUDED.last_value),
    updated_at = now();

ALTER TABLE customers
  ADD CONSTRAINT ck_customers_legacy_pii_lifecycle
  CHECK (deleted_at IS NULL OR is_active = false);

CREATE INDEX ix_customers_org_active_created
  ON customers (organization_id, is_active, created_at DESC, id DESC)
  WHERE deleted_at IS NULL;

CREATE INDEX ix_customers_org_phone
  ON customers (organization_id, phone)
  WHERE deleted_at IS NULL AND phone IS NOT NULL;

CREATE INDEX ix_customers_org_email
  ON customers (organization_id, email)
  WHERE deleted_at IS NULL AND email IS NOT NULL;
