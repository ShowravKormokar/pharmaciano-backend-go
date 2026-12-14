-- Repair Report lifecycle constraints introduced with 000029.
ALTER TABLE report_jobs DROP CONSTRAINT IF EXISTS report_jobs_status_check;
ALTER TABLE report_jobs ADD CONSTRAINT report_jobs_status_check
  CHECK (status IN ('queued','running','retry_wait','cancel_requested','succeeded','failed','cancelled'));

ALTER TABLE report_jobs DROP CONSTRAINT IF EXISTS ck_report_jobs_lease_state;
ALTER TABLE report_jobs ADD CONSTRAINT ck_report_jobs_lease_state CHECK (
  (status IN ('running','cancel_requested') AND lease_owner IS NOT NULL AND lease_until IS NOT NULL)
  OR
  (status NOT IN ('running','cancel_requested') AND lease_owner IS NULL AND lease_until IS NULL)
);

ALTER TABLE report_jobs DROP CONSTRAINT IF EXISTS ck_report_jobs_terminal;
ALTER TABLE report_jobs ADD CONSTRAINT ck_report_jobs_terminal CHECK (
  (status = 'succeeded' AND completed_at IS NOT NULL)
  OR (status IN ('failed','cancelled') AND completed_at IS NOT NULL)
  OR (status IN ('queued','running','retry_wait','cancel_requested') AND completed_at IS NULL)
);

CREATE INDEX IF NOT EXISTS ix_report_jobs_cancel_recovery
  ON report_jobs (lease_until)
  WHERE status = 'cancel_requested';
