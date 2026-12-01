# Backup Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Backup module (`internal/modules/backup`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Backup owns metadata for system-wide database recovery artifacts (PostgreSQL
custom-format logical dumps). It tracks backup runs, verification evidence, and
artifact retention. It never owns the business data contained in an artifact.

### 1.2 Ownership

- Backup owns `backup_runs` and `backup_verifications` metadata tables.
- It does NOT own the actual backup artifacts (stored in external storage).
- It does NOT own business data or database engine internals.

### 1.3 Module Status

Partially implemented. List, get, and create (queued) endpoints are registered.
Verification, download, and deletion endpoints exist in handler code but are
intentionally NOT registered (prerequisites for step-up, isolated verification,
authenticated streaming, and safe retention/deletion do not exist yet). The
service is disabled by default (`BackupServiceConfig{Enabled: false}`).

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Backup run metadata (type, status, trigger, timestamps, size, checksum).
- Backup verification evidence (integrity checks, restore drills).
- Artifact retention and legal hold tracking.
- Cursor-based pagination for run listing.

### 2.2 Out of scope (not yet implemented)

| Concern | Status |
|---|---|
| Verification endpoints | Unregistered (prerequisites missing) |
| Download endpoints | Unregistered (authenticated streaming missing) |
| Deletion endpoints | Unregistered (safe retention/deletion missing) |
| Backup worker execution | Not composed |
| Encryption pipeline | Not composed |
| Step-up provider | Not composed |

### 2.3 Dependency direction

```
Backup -> shared platform, common, errors, PostgreSQL repositories
Backup -> platform storage (planned), outbox (planned)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/backups`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| GET | `/backups` | `ListBackupRuns` | `auth_read` | `backup:view` |
| GET | `/backups/:id` | `GetBackupRun` | `auth_read` | `backup:view` |
| POST | `/backups` | `CreateBackupRun` | `backup` | `backup:run` |

Verification, download, and deletion endpoints are implemented in handler code
but not registered.

### 3.2 RBAC permissions

- `backup:view` --- read backup run metadata.
- `backup:run` --- create backup runs.

### 3.3 Rate policies

- `auth_read` --- read endpoints.
- `backup` --- backup creation (dedicated policy).

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Backup is disabled by default (`Enabled: false`). Enable only after composing
the backup worker, encryption pipeline, and storage provider. The
`routesAvailable()` check prevents route registration when the service is
disabled.

### 4.2 Relevant config keys

| Key | Default | Purpose |
|---|---|---|
| `backup.enabled` | false | Enable backup module |
| cursor signing key | required | Cursor pagination signing |

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entities

- `backup_runs` --- authoritative system-scoped record of one backup attempt.
  Fields: type (full only), status, trigger, timestamps, size, SHA256, storage
  refs (hidden), encryption metadata, version info, verification status,
  expiry, legal hold, error info, lease fields.
- `backup_verifications` --- historical evidence for integrity validation or
  restore drills. Fields: type, status, checksum/decrypt/restore results,
  schema version comparison, timing, worker version.

### 5.2 Backup types

Only `full` (PostgreSQL custom-format logical dump) is supported. Incremental,
WAL, and PITR are outside initial scope.

### 5.3 Statuses

Backup: `queued`, `in_progress`, `succeeded`, `failed`, `cancelled`, `expired`.
Verification: `queued`, `in_progress`, `succeeded`, `failed`, `unavailable`.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Enabling backup module

1. Compose backup worker, encryption pipeline, and storage provider.
2. Set `backup.enabled=true` in config.
3. Restart API process.
4. Verify `POST /api/v1/backups` returns 202.

### 6.2 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.3 Monitoring

- Backup run status distribution.
- Backup duration and size trends.
- Verification success/failure rates.
- Lease expiry (stuck runs).

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| Routes not registered | Service disabled (`Enabled: false`) | Enable backup and compose dependencies |
| Create returns 503 | Service not available | Check `routesAvailable()` and config |
| Stuck in queued | No worker processing | Check worker process and lease |
| Verification unavailable | Verification pipeline not composed | Expected until prerequisites are met |

------------------------------------------------------------------------

## 8. Reconciliation

- Backup run count must reconcile with storage artifacts.
- Verification evidence must reference existing backup runs.
- Expired artifacts should be cleaned up per retention policy (legal hold
  protects from deletion).

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Backup migrations.
2. Compose backup worker, encryption, and storage.
3. Set `backup.enabled=true`.
4. Run `go build ./...` and `go test ./internal/modules/backup/...`.
5. Smoke test create + list + get flow.

------------------------------------------------------------------------

## 10. Incident Response

- If backup runs are stuck, check worker health and DB connectivity.
- Do not manually delete backup metadata; use the (future) delete endpoint.
- Legal hold prevents artifact deletion; respect compliance requirements.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
- `docs/adr/` --- architecture decisions.
