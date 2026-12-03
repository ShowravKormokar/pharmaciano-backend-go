# Audit Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Audit module (`internal/modules/audit`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Audit owns the read-only query surface over the immutable, time-partitioned
`audit_logs` table. It provides cursor-paginated listing, detail retrieval,
module/action enumeration, and platform-level event access (SUPER_ADMIN only).
Audit is both a CRUD read module and the evidence layer that every mutation
endpoint writes to via the `Audit()` middleware.

### 1.2 Ownership

- Audit owns the `audit_logs` and `audit_log_archive` tables.
- Audit does NOT own the middleware that writes audit records; that is shared
  platform infrastructure.
- Audit is read-only: it never creates, updates, or deletes audit records
  through its HTTP API.

### 1.3 Module Status

Implemented and mounted. Provides list, get, list-modules, list-actions, and
platform event endpoints. Uses cursor-based pagination with signed cursors.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Read-only queries over `audit_logs` (tenant-scoped + platform-scoped).
- Cursor-based pagination (signed cursors).
- Filtering by module, action, entity type/id, user, IP, outcome, date range,
  and free-text query.
- Module and action enumeration (for filter UIs).
- Platform-level events (SUPER_ADMIN only, outside tenant ownership).

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Audit record creation | Shared `Audit()` middleware |
| Audit archival | Infrastructure / jobs |
| Authentication/RBAC | Auth / RBAC |
| Business-domain mutations | Source modules |

### 2.3 Dependency direction

```
Audit -> shared platform, common, errors, PostgreSQL repositories
All modules -> Audit (via middleware.Audit() on mutations)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/audit-logs`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| GET | `/audit-logs` | `List` | `audit_read_ip` + `audit_read` | `audit:view` |
| GET | `/audit-logs/:id` | `Get` | `audit_read_ip` + `audit_read` | `audit:view` |
| GET | `/audit-logs/modules` | `ListModules` | `audit_read_ip` + `audit_read` | `audit:view` |
| GET | `/audit-logs/actions` | `ListActions` | `audit_read_ip` + `audit_read` | `audit:view` |
| GET | `/audit-logs/platform` | `ListPlatformEvents` | `audit_read_ip` + `audit_read` | `audit:view` (SUPER_ADMIN only) |
| GET | `/audit-logs/platform/:id` | `GetPlatformEvent` | `audit_read_ip` + `audit_read` | `audit:view` (SUPER_ADMIN only) |

### 3.2 RBAC permissions

- `audit:view` --- read audit logs.

### 3.3 Rate policies

- `audit_read_ip` --- IP-based rate limit (outermost).
- `audit_read` --- user-based rate limit.

### 3.4 Authorization invariants

- Tenant-scoped: audit records are filtered by organization ID from token.
- Platform events are additionally restricted to SUPER_ADMIN by the service.
- All responses include `Cache-Control: no-store, private` and
  `X-Content-Type-Options: nosniff`.

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Audit is not behind a feature flag; it is mounted unconditionally. It is a
core platform module.

### 4.2 Cursor pagination

Audit uses signed cursor pagination (cursor signing key required). Cursors are
partition-key-aware (occurred_at is the partition key).

### 4.3 Query limits

- Max query string length: 4096 bytes.
- Unknown/repeated query parameters are rejected.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entity

- `audit_logs` --- time-partitioned, immutable evidence table.
  Fields: id, created_at (partition key), organization_id, branch_id, user_id,
  role_name, session_id, request_id, module, action, entity_type, entity_id,
  ip, browser, os, device, location, user_agent, details (JSON), before_data
  (JSON), after_data (JSON), outcome (success/failure), error_code,
  duration_ms.

### 5.2 Archive entity

- `audit_log_archive` --- archival copy with same columns but separate primary
  key on id. Archival does not change the event payload.

### 5.3 Key invariants

- Audit records are immutable (no updates/deletes via API).
- Primary key is composite `(id, created_at)` due to time partitioning.
- `id` alone is not globally constrained (partition-key-aware).
- Platform events exist outside tenant ownership.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- Audit query rate/latency.
- Cursor decode errors.
- Platform event access attempts (SUPER_ADMIN only).
- Audit read middleware overhead.
- Table partition size growth.

### 6.3 Partition management

- `audit_logs` is time-partitioned. Ensure partitions are created in advance
  for upcoming months.
- Archival moves old partitions to `audit_log_archive`.
- Monitor partition count and size.

### 6.4 Audit middleware

- Every mutation endpoint calls `mw.Audit()` which writes an audit record in
  the same transaction as the business mutation.
- If audit write fails, the business mutation is rolled back.
- Audit reads themselves are audited via `mw.AuditRead()`.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| Cursor decode errors | Invalid/tampered cursor or signing key changed | Re-issue query without cursor |
| 403 on platform events | Not SUPER_ADMIN | Verify user role |
| Empty list | No audit records in scope/date range | Check filters and date range |
| Slow queries | Missing partition pruning or indexes | Verify partition strategy |
| Audit write failures | DB constraint or transaction rollback | Check audit_logs schema and middleware |

------------------------------------------------------------------------

## 8. Reconciliation

- Audit record count must reconcile with mutation endpoint calls.
- Platform events must be accessible only to SUPER_ADMIN.
- Archived records must match original payload (no mutation during archival).

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Audit migrations (including partition setup).
2. Run `go build ./...` and `go test ./internal/modules/audit/...`.
3. Verify cursor signing key is configured.
4. Smoke test list, get, modules, actions endpoints.
5. Verify platform event access for SUPER_ADMIN.

------------------------------------------------------------------------

## 10. Incident Response

- If audit data is corrupted, restore from `audit_log_archive` or backup.
- Do not manually edit audit records; they are immutable evidence.
- If audit middleware is failing, mutations will fail (fail-closed). Fix DB
  connectivity first.
- Partition management: ensure future partitions exist before they are needed.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
- `docs/adr/` --- architecture decisions.
