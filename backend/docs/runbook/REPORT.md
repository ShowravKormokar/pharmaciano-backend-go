# Report Module Runbook

This runbook covers operation and release of the gated Report module
(`internal/modules/report`). Read it with
`docs/runbook/deployment.md`, `docs/runbook/SALE.md`, and
`docs/runbook/incident_response.md`.

## 1. Module Status

The Report module implements a sales-register CSV job pipeline. It is disabled
by default and stays unmounted until `report.enabled=true`.

Implemented:

- Durable report jobs, idempotency, artifact metadata, provenance, and attempt
  history.
- A versioned `sales` report definition for finalized Sale lines.
- API routes under `/api/v1/reports`.
- Worker handling for the `report.requested` outbox event.
- Tenant and branch authorization enforcement.
- Private artifact storage and checksum verification.
- Cooperative cancellation and lease-fenced worker execution.

Not implemented or not yet released:

- Scheduled reports.
- Formats other than CSV in the registered MVP definition.
- A separate owner-approved Sale read port; the current sales adapter reads the
  verified Sales schema directly as a placeholder.
- Automated artifact lifecycle cleanup. `expires_at` and artifact status are
  persisted, but no complete retention-job implementation is documented here.
- Complete Prometheus report metrics.

Do not enable the module merely to expose the HTTP routes. Confirm storage,
outbox, HMAC, source permissions, and the Sales release gate first.

## 2. Ownership and Boundaries

Report owns:

| Table | Purpose |
|---|---|
| `report_jobs` | Durable job state, lease, attempt, failure, and cancellation fields |
| `report_idempotency` | Durable request identity and replay/conflict evidence |
| `report_artifacts` | Private artifact metadata, checksum, size, status, and expiry |
| `report_run_provenance` | Immutable execution evidence for a completed job |
| `report_job_attempts` | Append-only per-attempt outcome history |

Report does not own Sale, Purchase, Inventory, Ledger, or user/source facts.
The MVP sales adapter reads finalized rows from the `sales` and `sale_items`
tables through the platform database. It must be replaced by an owner-approved
Sale read port before this becomes a source-contract release.

Dependencies:

```text
API/worker -> Report service
Report -> report repositories and artifacts
Report -> narrow SalesReader source port
Report -> platform storage
Report -> shared outbox
Report -> PostgreSQL
```

Report must not mutate source-domain facts.

## 3. Endpoint Inventory

Routes are mounted under `/api/v1` only when `report.enabled=true`.

| Method | Full path | Permission | Rate policy |
|---|---|---|---|
| GET | `/api/v1/reports/catalog` | `reports:view` | `auth_read` |
| POST | `/api/v1/reports/generate` | `reports:export` and `sales:view` | `export` |
| GET | `/api/v1/reports/jobs` | `reports:view` | `auth_read` |
| GET | `/api/v1/reports/jobs/:id` | `reports:view` and `sales:view` | `auth_read` |
| POST | `/api/v1/reports/jobs/:id/cancel` | `reports:export` | `auth_write` |
| GET | `/api/v1/reports/jobs/:id/download` | `reports:view` and `sales:view` | `auth_read` |

List, status, catalog, cancellation, and download responses set
`Cache-Control: private, no-store`. Generated JSON is private and must not be
cached.

### 3.1 Catalog

`GET /api/v1/reports/catalog`

Returns registered definitions. The MVP catalog contains:

- Code: `sales`
- Version: `1`
- Format: `csv`
- Maximum rows: `100000`
- Maximum runtime: `300` seconds
- Required report permission: `reports:export`
- Required source permission: `sales:view`
- Retention: `report.default_retention_days`

The catalog does not expose scheduled report capabilities.

### 3.2 Generate

`POST /api/v1/reports/generate`

Example request:

```json
{
  "type": "sales",
  "format": "csv",
  "filters": {
    "from": "2026-12-01",
    "to": "2026-12-16",
    "branch_ids": [],
    "warehouse_ids": []
  }
}
```

Required header:

```text
Idempotency-Key: 16-to-128-character-unique-request-key
```

The handler rejects unknown JSON fields and multiple JSON values. It requires:

- `type`
- `format`
- `filters.from`
- `filters.to`
- `reports:export`
- `sales:view`

Validation includes:

- A required, 16-128 character idempotency key.
- An allowed report type and CSV format.
- No warehouse selectors for the MVP sales report.
- At most 100 requested branch IDs.
- An inclusive-start/exclusive-end date range bounded by
  `report.max_date_range_days`.
- A branch/tenant scope that the current principal is allowed to use.

Success returns `202 Accepted` and a status URL.

### 3.3 Job status

`GET /api/v1/reports/jobs/:id`

Job statuses:

- `queued`
- `running`
- `retry_wait`
- `cancel_requested`
- `succeeded`
- `failed`
- `cancelled`

The status response can include:

- coarse progress
- row count
- artifact size
- expiry
- data-as-of
- sanitized failure code/message
- download availability

### 3.4 Cancel

`POST /api/v1/reports/jobs/:id/cancel`

Cancellation is cooperative:

- A queued or retry-wait job moves to `cancelled`.
- A running job moves to `cancel_requested`; the worker checks the cancellation
  state at checkpoints.
- Terminal jobs return a business conflict.
- Cancellation can lose a race to a worker; the API returns `409` if the
  repository cannot confirm the cancellation transition.

Do not mark source or report jobs cancelled by direct SQL updates.

### 3.5 Download

`GET /api/v1/reports/jobs/:id/download`

Download is allowed only when:

- the job is `succeeded`
- the artifact status is `available`
- the artifact has not expired
- the artifact passes checksum and size verification
- the object exists in private storage

Success streams the CSV with private cache, attachment filename, content length,
and `X-Content-Type-Options: nosniff` headers.

## 4. Authorization and Scope

Report permissions:

- `reports:view`: catalog and job/status visibility.
- `reports:export`: generate and cancel.
- `sales:view`: source data permission required by the sales report.

Generate and status/download additionally enforce the Sales source permission.
This is independent from Report permissions and must not be inferred from role
names.

Scope resolution:

- Organization comes from the trusted principal context.
- An organization-wide principal may select branches or all branches.
- A branch-scoped principal may only request intersections with assigned
  branches.
- Warehouse selectors are unsupported in the registered MVP report.
- A stored scope snapshot is provenance, not a permanent authorization grant.
- Every worker execution reauthorizes the requester against current
  organization, Sales, Report, and branch state.

The worker must not bypass scope checks, even if a report job was successfully
created earlier.

## 5. Configuration

Base defaults are in `config/config.yaml`.

| Key | Default | Required behavior |
|---|---:|---|
| `report.enabled` / `REPORT_ENABLED` | false | Mount routes and register worker handler |
| `report.storage_namespace` / `REPORT_STORAGE_NAMESPACE` | `reports` | Private storage namespace |
| `report.hmac_secret` / `REPORT_HMAC_SECRET` | empty | Required at least 32 bytes when enabled |
| `report.hmac_key_version` / `REPORT_HMAC_KEY_VERSION` | 1 | Idempotency HMAC version |
| `report.default_page_size` / `REPORT_DEFAULT_PAGE_SIZE` | 20 | Default job-list page size |
| `report.max_page_size` / `REPORT_MAX_PAGE_SIZE` | 100 | Maximum job-list page size |
| `report.max_export_rows` / `REPORT_MAX_EXPORT_ROWS` | 100000 | Maximum source/export rows |
| `report.max_execution_seconds` / `REPORT_MAX_EXECUTION_SECONDS` | 300 | Report definition timeout value |
| `report.max_file_size_mb` / `REPORT_MAX_FILE_SIZE_MB` | 25 | Upload and in-memory size ceiling |
| `report.max_date_range_days` / `REPORT_MAX_DATE_RANGE_DAYS` | 90 | Maximum date filter range |
| `report.max_concurrency_per_org` / `REPORT_MAX_CONCURRENT_PER_ORG` | 5 | Intended concurrency limit |
| `report.default_retention_days` / `REPORT_DEFAULT_RETENTION_DAYS` | 7 | Artifact expiry window |

Configuration validation requires:

- `outbox.enabled=true` when Report is enabled.
- A non-empty Report HMAC secret of at least 32 bytes.
- A non-local/private storage provider in production.
- A valid storage namespace.

The maximum-concurrency setting is a configuration field but is not a complete
worker concurrency reservation mechanism. Capacity must also be controlled by
worker and database capacity.

Generate a HMAC secret with an approved secret manager, never a source-controlled
default. The secret protects idempotency-key HMACs and must be rotated by a
controlled key-version procedure.

## 6. Data and Job Lifecycle

### 6.1 Job lifecycle

```text
queued -> running -> succeeded
               -> retry_wait -> running -> succeeded/failed
queued/retry_wait/running -> cancel_requested -> cancelled
queued/retry_wait -> cancelled
running -> failed
```

PostgreSQL is authoritative. The outbox is used to durably enqueue
`report.requested`; the worker's report service owns job execution and state.

### 6.2 Idempotency

The API computes an HMAC from the caller key, configured secret, and HMAC key
version. The request hash includes normalized report filters and scope.

Behavior:

- Same key and same normalized request: replay the original job.
- Same key and different request: conflict.
- HMAC-key-only storage prevents raw client keys from being stored.
- Idempotency rows expire after 24 hours in the generate transaction.

An idempotency replay that has no linked job is a conflict.

### 6.3 Worker execution

The worker:

1. Parses and validates organization/job IDs.
2. Claims the job atomically with a lease and generation.
3. Rechecks `cancel_requested`.
4. Reauthorizes current requester and scope.
5. Validates report definition, format, and date filters.
6. Reads finalized Sale lines through the SalesReader.
7. Checks truncation using `max_export_rows + 1`.
8. Renders a formula-neutralized CSV.
9. Enforces the configured file-size limit.
10. Computes SHA-256, uploads to private storage, and records staging metadata.
11. Atomically records artifact, provenance, and succeeded status.

The registered CSV columns are:

```text
sale_id, invoice_no, sold_at, branch_id, cashier_id, customer_id,
status, medicine_id, variant_id, batch_id, batch_no, quantity,
unit_price_minor, cost_price_minor, line_total_min
```

### 6.4 Source semantics

The MVP SalesReader selects Sale items where:

- the Sale is in the requested organization,
- the Sale is not deleted,
- the Sale status is `completed`,
- `sold_at` is in `[from, to)`,
- the Sale branch is in the resolved branch scope.

It joins active Sale items and returns at most `max_export_rows + 1` rows for
truncation detection.

Provenance records data-as-of and completeness. If truncation or a source/data
warning is present, preserve the warning and do not present the artifact as
unbounded source truth.

## 7. Storage

Artifact storage is private. Artifact rows contain an opaque object key, storage
provider namespace, MIME type, safe filename, size, checksum, status, and expiry.
Public URLs must not be constructed from object keys.

When downloading:

1. Verify the job and artifact are tenant-owned.
2. Verify status and expiry.
3. Verify stored checksum and size against storage.
4. Re-check checksum on retrieval.
5. Stream only after integrity checks pass.

Local storage is prohibited for enabled Reports in production. Use a private,
backed-up storage provider approved for the environment.

## 8. Health and Monitoring

Operational probes:

```powershell
(Invoke-WebRequest -UseBasicParsing http://localhost:8080/livez).StatusCode
(Invoke-WebRequest -UseBasicParsing http://localhost:8080/readyz).StatusCode
(Invoke-WebRequest -UseBasicParsing http://localhost:8080/healthz).StatusCode
```

Monitor:

- report job counts by status and age
- queued/retry-wait backlog
- running jobs with expired leases
- failed and cancelled job counts
- attempt failures and safe error codes
- outbox backlog for `report.requested`
- worker process and lease heartbeat health
- artifact upload/download failures
- artifact expiry and storage capacity
- API 400/401/403/409/429/500/503 rates

No Report-specific Prometheus metrics are currently registered. Use database
queries, outbox/worker logs, storage logs, and existing application telemetry
until dedicated metrics are implemented.

## 9. Release Checklist

Complete in staging, then production:

1. Apply migrations `000029_report_module` and `000033_report_module_fixes`.
2. Take a PostgreSQL backup and record application/migration versions.
3. Configure private storage and verify credentials in staging.
4. Configure a secret-manager-backed `REPORT_HMAC_SECRET` of at least 32 bytes.
5. Configure `OUTBOX_ENABLED=true`.
6. Confirm RBAC grants `reports:view`, `reports:export`, and `sales:view`.
7. Confirm the current principal and test branch scope.
8. Verify all `report_*` tables and constraints exist.
9. Register or verify the `sales` report definition v1 in API and worker.
10. Start API and worker with `REPORT_ENABLED=true`.
11. Verify `/livez`, `/readyz`, `/healthz`, and `/metrics`.
12. Call the catalog and confirm only approved report definitions appear.
13. Generate a bounded CSV with a valid idempotency key.
14. Repeat generation with the same key and identical request; verify one job.
15. Try the same key with a changed request; verify `409`.
16. Poll until `succeeded`, then download and verify SHA-256/size.
17. Test cancel for queued, running, and terminal jobs.
18. Revoke requester permission and verify the worker reauthorization fails.
19. Run focused build/tests.
20. Promote storage, worker, and API configuration together.

Minimum Go validation:

```powershell
go build ./...
go test ./internal/modules/report/... ./internal/platform/config/... ./internal/platform/telemetry/...
```

## 10. Diagnostic Queries

Use an approved PostgreSQL shell and redact tenant/job IDs before sharing.

Job status summary:

```sql
SELECT status, count(*) AS jobs,
       min(created_at) AS oldest,
       max(created_at) AS newest
FROM report_jobs
GROUP BY status
ORDER BY status;
```

Old or stuck running jobs:

```sql
SELECT id, organization_id, requested_by, report_code, status,
       attempt_count, lease_owner, lease_until, heartbeat_at,
       cancel_requested_at, created_at, updated_at
FROM report_jobs
WHERE status IN ('queued', 'running', 'retry_wait', 'cancel_requested')
ORDER BY created_at;
```

Latest attempt failures:

```sql
SELECT organization_id, job_id, attempt_number, outcome_class,
       safe_error_code, safe_error_message, retry_delay_ms,
       worker_identity, started_at, ended_at
FROM report_job_attempts
ORDER BY started_at DESC
LIMIT 100;
```

Artifact integrity and expiry:

```sql
SELECT organization_id, job_id, format, status,
       size_bytes, checksum_sha256, storage_provider,
       storage_object_key, expires_at, deleted_at
FROM report_artifacts
ORDER BY created_at DESC
LIMIT 100;
```

Reconcile:

```sql
SELECT j.id AS job_id, j.status,
       a.status AS artifact_status,
       p.id IS NOT NULL AS has_provenance,
       p.row_count,
       p.checksum_sha256,
       p.generated_at
FROM report_jobs j
LEFT JOIN report_artifacts a
  ON a.organization_id = j.organization_id AND a.job_id = j.id
LEFT JOIN report_run_provenance p
  ON p.organization_id = j.organization_id AND p.job_id = j.id
WHERE j.status = 'succeeded'
ORDER BY j.completed_at DESC
LIMIT 100;
```

## 11. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 404 or no `/api/v1/reports/*` route | Feature disabled or API not restarted | Check `REPORT_ENABLED`; restart API and worker |
| Generate validation 400 | Missing/invalid fields or JSON shape | Check required fields, date range, format, and JSON |
| Generate 403 | Missing report or Sales permission | Verify `reports:export` and `sales:view` |
| Generate 409 | Idempotency key reused with another request | Use a new key or replay the identical request |
| Generate key rejected | Key is outside 16-128 characters | Use an approved unique key length |
| Job stuck queued | Worker disabled, outbox disabled, or backlog | Check worker, outbox, and `report.requested` events |
| Job stuck running | Lease expired or worker heartbeat stopped | Check worker process, heartbeat, and lease generation |
| Job stuck cancel_requested | Worker did not reach cancellation checkpoint | Stop worker defect, review lease/attempt, then restart |
| Job failed `REPORT_SOURCE_UNAVAILABLE` | Sale source query or database failure | Check PostgreSQL and source sales read |
| Job failed `REPORT_RANGE_EXCEEDED` | Date or artifact limit exceeded | Reduce range/row count or correct configuration |
| Job failed `REPORT_SCOPE_FORBIDDEN` | Scope or permission changed | Verify current RBAC/branch assignments |
| Download 410-style business error | Artifact expired, deleted, or unavailable | Re-generate a report; do not expose old object keys |
| Artifact integrity failure | Storage object changed or metadata mismatch | Mark/review artifact and inspect storage event logs |
| Slow/large export | Range at row or file limits | Reduce range; verify indexes and worker capacity |

## 12. Incident Response

Containment:

1. Disable `REPORT_ENABLED=false` and restart API/worker processes if Reports are
   incorrect or exposing wrong data.
2. Stop or isolate the worker if it is generating or uploading incorrect artifacts.
3. Preserve API, worker, outbox, PostgreSQL, and storage evidence.
4. Do not delete report jobs or source rows.
5. Do not delete artifacts unless data retention/security policy requires it.

Recovery:

- Correct the report definition, scope, source query, or worker defect.
- Requeue or replay only an approved job; verify idempotency and scope.
- Run reconciliation between succeeded jobs, artifacts, provenance, and source
  Sales facts.
- Test checksum, download, and permission boundaries.
- Re-enable API and worker together.

For suspected storage exposure or credential compromise:

- revoke or rotate the storage credential,
- preserve object metadata and access logs,
- revoke affected artifacts,
- determine whether private object keys or downloaded files leaked,
- follow the incident response and data-breach procedures before re-enabling.

## 13. Reconciliation

A succeeded job should reconcile to:

- one available or terminal artifact record,
- one immutable provenance row,
- at least one attempt record,
- source Sales lines within the normalized date/branch scope,
- checksum and size matching stored and storage metadata.

Investigate:

- succeeded jobs with missing artifact/provenance,
- provenance with no available artifact,
- artifact checksum mismatch,
- row-count mismatch with export data,
- expired artifacts still marked `available`,
- running or retry-wait jobs with stale lease state,
- canceled jobs with uploaded artifacts.

No current automated reconciliation process or Report cleanup worker is
registered. Operators must retain evidence and run the SQL/status procedure
until dedicated automation is released.

## 14. Related Documents

- [REPORT_CONTRACT.md](../adr/REPORT_CONTRACT.md)
- [SALE.md](SALE.md)
- [deployment.md](deployment.md)
- [incident_response.md](incident_response.md)
- [ANALYTICS.md](ANALYTICS.md)
