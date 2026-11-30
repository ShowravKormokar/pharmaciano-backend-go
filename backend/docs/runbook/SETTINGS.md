# Settings Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Settings module (`internal/modules/settings`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Settings owns application configuration values at system and organization scope.
It provides a definition registry (authoritative, application-controlled) and
scoped value overrides with revision history. It supports bulk updates and
per-key get/update operations.

### 1.2 Ownership

- Settings owns `setting_definitions`, `system_setting_values`,
  `organization_setting_values`, and `setting_revisions`.
- Definitions are provisioned through reviewed code/seed changes, not arbitrary
  public API.
- Settings does NOT own business configuration semantics; it stores validated
  values.

### 1.3 Module Status

Implemented and mounted. Provides list, get, update, and bulk-update endpoints.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Setting definitions (type, schema version, allowed scopes, default value,
  sensitivity flags, validator key).
- System-scoped values (platform-wide overrides).
- Organization-scoped values (tenant overrides).
- Append-only revision history.
- Bulk update operations.
- Value validation against definitions.

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Business policy resolution | Each module consuming settings |
| Secret/credential storage | Secret management (not this module) |
| Authentication/RBAC | Auth / RBAC |

### 2.3 Dependency direction

```
Settings -> shared platform, common, errors, PostgreSQL repositories
Other modules -> Settings (read resolved values)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/settings`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| GET | `/settings` | `List` | `auth_read` | `settings:view` |
| GET | `/settings/:key` | `Get` | `auth_read` | `settings:view` |
| PUT | `/settings/:key` | `Update` | `auth_write` | `settings:update` |
| POST | `/settings/bulk` | `BulkUpdate` | `auth_write` | `settings:update` |

### 3.2 RBAC permissions

- `settings:view` --- read settings.
- `settings:update` --- create/update settings.

### 3.3 Rate policies

- `auth_read` --- read endpoints.
- `auth_write` --- mutation endpoints (with idempotency + audit).

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Settings is not behind a feature flag; it is mounted unconditionally. It is a
core platform module.

### 4.2 Sensitive settings

- `IsSensitive` flag on definitions controls disclosure.
- `SecretReferenceOnly` means the value may contain an approved secret reference,
  never actual credential material.
- Sensitive values must be redacted in revision history.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entities

- `setting_definitions` --- authoritative registry of permitted settings with
  type, schema version, allowed scopes, default value, sensitivity flags.
- `system_setting_values` --- platform-wide value overrides.
- `organization_setting_values` --- tenant-specific value overrides.
- `setting_revisions` --- append-only configuration history.

### 5.2 Value types

`string`, `integer`, `boolean`, `float`, `json`.

### 5.3 Scopes

`system` (platform-wide) and `organization` (tenant-specific). Scope
authorization and inheritance enforced by service layer.

### 5.4 Resolution order

Organization override > System override > Definition default.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- Settings read/update request rates.
- Validation failure rates.
- Revision history growth.

### 6.3 Seed data

Setting definitions are provisioned via reviewed code/seed changes. Verify
definitions are seeded on deployment.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 404 on key | Definition not registered or inactive | Check setting_definitions table |
| 422 validation error | Value type mismatch or invalid against validator | Check definition value_type and validator_key |
| Bulk update partial failure | One or more keys invalid | Review error response for per-key details |
| Sensitive value exposed | IsSensitive not set on definition | Update definition; redact revision history |

------------------------------------------------------------------------

## 8. Reconciliation

- Resolved values must reconcile with definition defaults and scope overrides.
- Revision history must be append-only (no updates/deletes).
- Sensitive values must be redacted in previous_value/new_value fields.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Settings migrations.
2. Seed setting definitions.
3. Run `go build ./...` and `go test ./internal/modules/settings/...`.
4. Smoke test get/update/bulk-update flow.

------------------------------------------------------------------------

## 10. Incident Response

- If settings are corrupted, restore from revision history.
- Do not manually edit setting values in production; use API or seed.
- Sensitive setting exposure: rotate affected secrets and redact revisions.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
- `docs/adr/` --- architecture decisions.
