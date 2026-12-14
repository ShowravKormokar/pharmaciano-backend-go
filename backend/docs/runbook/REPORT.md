# Report Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Report module (`internal/modules/report`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Report is a read-only consumer of source-domain facts. It owns versioned report
definitions, asynchronous generation jobs, private artifact metadata, execution
provenance, and attempt history. It never mutates Sale, Purchase, Inventory, or
Ledger records.

### 1.2 Ownership

- Report owns report definitions (code-owned, immutable contracts), job state,
  artifacts, provenance, and attempt history.
- Report does NOT own business-domain tables or source facts.
- Report reads from source domains via narrow read ports (e.g. `ports.SalesReader`).

### 1.3 Module Status

Implemented and mounted (gated). Provides catalog, generate, job list/status,
cancel, and download endpoints. Jobs are processed asynchronously via outbox/worker.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Versioned report definitions (registry).
- Async report generation jobs with durable idempotency.
- Private artifact storage (opaque object keys, no public URLs).
- Execution provenance and attempt history.
- Job cancellation and artifact download.

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Source business facts | Sale / Purchase / Inventory / Ledger |
| Storage infrastructure | Platform storage |
| Queue/worker framework | Platform outbox/worker |
| Authentication/RBAC | Auth / RBAC |

### 2.3 Dependency direction

```
Report -> ports.SalesReader (and other source read ports)
Report -> platform storage, outbox, config, telemetry
Source modules -> Report (none; Report is a consumer only)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/reports`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| GET | `/reports/catalog` | `GetCatalog` | `auth_read` | `reports:view` |
| POST | `/reports/generate` | `Generate` | `export` | `reports:export` + `sales:view` |
| GET | `/reports/jobs` | `ListJobs` | `auth_read` | `reports:view` |
| GET | `/reports/jobs/:id` | `GetJobStatus` | `auth_read` | `reports:view` + `sales:view` |
| POST | `/reports/jobs/:id/cancel` | `CancelJob` | `auth_write` | `reports:export` |
| GET | `/reports/jobs/:id/download` | `Download` | `auth_read` | `reports:view` + `sales:view` |

### 3.2 RBAC permissions

- `reports:view` --- view catalog and job status.
- `reports:export` --- generate reports, cancel jobs, download artifacts.

### 3.3 Rate policies

- `auth_read`, `auth_write`, `export` --- shared native rate policies.

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Report config keys (config.ReportConfig)

| Key | Default | Purpose |
|---|---|---|
| `default_page_size` | 20 | Default page size |
| `max_page_size` | 100 | Maximum page size |
| `max_export_rows` | 100000 | Maximum rows per export |
| `max_execution_seconds` | 300 | Job timeout |
| `max_file_size_mb` | 25 | Max artifact size |
| `max_date_range_days` | 90 | Max date range for filters |
| `max_concurrency_per_org` | 5 | Concurrent jobs per org |
| `default_retention_days` | 7 | Artifact retention |
| `storage_namespace` | "reports" | Storage prefix |
| `hmac_key_version` | 1 | Idempotency HMAC key version |

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entities

- `report_jobs` --- durable job records with status, attempt count, lease,
  failure info.
- `report_idempotency` --- durable request identity for generate.
- `report_artifacts` --- private artifact metadata (opaque object keys).
- `report_run_provenance` --- immutable execution evidence.
- `report_job_attempts` --- append-only per-attempt history.

### 5.2 Job lifecycle

`queued -> running -> succeeded/failed/retry_wait`. Supports cancellation.

### 5.3 Idempotency

`POST /reports/generate` requires `Idempotency-Key` header. Durable idempotency
prevents duplicate job creation.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- Job queue depth and processing latency.
- Job success/failure rates.
- Artifact storage usage.
- Worker heartbeat/lease expiry.

### 6.3 Worker management

- Jobs are processed by background workers consuming outbox/queue.
- Lease-based concurrency prevents duplicate processing.
- Cancel requests set `cancel_requested_at`; workers check before proceeding.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| Job stuck in queued | Worker not running or lease expired | Check worker process and lease settings |
| Download 410 Gone | Artifact expired/deleted | Re-generate report |
| 409 on generate | Duplicate idempotency key with different request | Use new idempotency key |
| Job failed | Source query error or timeout | Check provenance failure_code |

------------------------------------------------------------------------

## 8. Reconciliation

- Job status must reconcile with artifact existence.
- Provenance row count must match artifact row count.
- Expired artifacts should be cleaned up per retention policy.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Report migrations.
2. Register report definitions in registry.
3. Run `go build ./...` and `go test ./internal/modules/report/...`.
4. Verify worker process is running.
5. Smoke test generate + download flow.

------------------------------------------------------------------------

## 10. Incident Response

- If jobs are stuck, check worker health and DB connectivity.
- Do not manually delete job records; use cancel endpoint.
- Artifact storage issues: verify storage provider credentials and bucket.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/adr/REPORT_CONTRACT.md` --- architecture and implementation contract.
- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
