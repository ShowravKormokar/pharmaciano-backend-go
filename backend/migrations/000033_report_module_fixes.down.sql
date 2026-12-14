DROP INDEX IF EXISTS ix_report_jobs_cancel_recovery;
ALTER TABLE report_jobs DROP CONSTRAINT IF EXISTS ck_report_jobs_terminal;
ALTER TABLE report_jobs DROP CONSTRAINT IF EXISTS ck_report_jobs_lease_state;
ALTER TABLE report_jobs DROP CONSTRAINT IF EXISTS report_jobs_status_check;

ALTER TABLE report_jobs ADD CONSTRAINT report_jobs_status_check
  CHECK (status IN ('queued','running','retry_wait','succeeded','failed','cancelled'));
ALTER TABLE report_jobs ADD CONSTRAINT ck_report_jobs_lease_state CHECK (
  (status IN ('running') AND lease_owner IS NOT NULL AND lease_until IS NOT NULL)
  OR
  (status NOT IN ('running') AND lease_owner IS NULL AND lease_until IS NULL)
);
