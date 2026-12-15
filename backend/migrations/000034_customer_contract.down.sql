DROP TABLE IF EXISTS customer_code_counters;
DROP TABLE IF EXISTS customer_consents;
DROP TABLE IF EXISTS customer_branch_visibility;

DROP INDEX IF EXISTS ix_customers_org_phone;
DROP INDEX IF EXISTS ix_customers_org_email;
DROP INDEX IF EXISTS ix_customers_org_active_created;

ALTER TABLE customers DROP CONSTRAINT IF EXISTS ck_customers_legacy_pii_lifecycle;
ALTER TABLE customers DROP CONSTRAINT IF EXISTS uq_customers_org_id;
ALTER TABLE branches DROP CONSTRAINT IF EXISTS uq_branches_org_id;

ALTER TABLE customers
  DROP COLUMN IF EXISTS updated_by,
  DROP COLUMN IF EXISTS created_by,
  DROP COLUMN IF EXISTS version;
