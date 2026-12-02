# Organization Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Organization module
(`internal/modules/organization`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Organization is the tenant root module. It owns the single row per pharmacy
business; every other tenant-scoped table carries this row's id as
`organization_id`. It reads and updates the caller's own organization and
reports a small usage summary for dashboards. Organizations are provisioned
during onboarding (out of scope here).

### 1.2 Ownership

- Organization owns the `organizations` table.
- It does NOT own branch, user, or warehouse master data (those are separate
  modules).
- Super-admin can read/update any organization; normal callers are limited to
  their own.

### 1.3 Module Status

Implemented and mounted. Provides get-current, get-by-id, summary, and update
endpoints. Cross-tenant access surfaces as NotFound (never Forbidden) to
prevent existence probing.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Organization CRUD (get-current, get-by-id, partial update).
- Organization summary (dashboard counters: branch count, user count).
- Tenant scope enforcement (super-admin vs. self-only).
- Slug uniqueness (immutable, url-safe).

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Organization provisioning/onboarding | Onboarding flow |
| Branch master data | Branch module |
| User management | User module |
| Warehouse master data | Warehouse module |
| Billing/subscription plan changes | Billing/admin flow |

### 2.3 Dependency direction

```
Organization -> shared platform, common, errors, PostgreSQL repositories
Branch/User/Warehouse -> Organization (tenant root reference)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/organizations`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| GET | `/organizations/current` | `GetCurrent` | `auth_read` | `organizations:view` |
| GET | `/organizations/:id` | `Get` | `auth_read` | `organizations:view` |
| GET | `/organizations/:id/summary` | `Summary` | `auth_read` | `organizations:view` |
| PATCH | `/organizations/:id` | `Update` | `auth_write` | `organizations:update` |

### 3.2 RBAC permissions

- `organizations:view` --- read organization data.
- `organizations:update` --- update organization profile.

### 3.3 Rate policies

- `auth_read` --- read endpoints.
- `auth_write` --- mutation endpoints (with idempotency + audit).

### 3.4 Authorization invariants

- Organization ID comes only from trusted Principal/context, never request
  body/query.
- Non-super-admins may only address their own organization; mismatches return
  NotFound (never Forbidden) to prevent cross-tenant probing.
- Super-admin may read/update any organization.
- `/current` resolves the caller's organization from the token tenant scope
  (no URL id).

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Organization is not behind a feature flag; it is mounted unconditionally. It is
a core platform module required by all other modules.

### 4.2 Immutable fields

- `id`, `slug`, `is_active`, `subscription_plan` are NOT updatable via the
  general PATCH endpoint. Plan and activation changes belong to dedicated
  billing/admin flows.

### 4.3 Update semantics

- Partial update: every field is optional. Nil = unchanged; non-nil = written.
- Empty string blanks a free-text field (cannot set SQL NULL via this endpoint).
- Read-modify-write runs inside a transaction with `SELECT ... FOR UPDATE` so
  concurrent PATCHes cannot lose each other's fields.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entity

- `organizations` --- tenant root. Fields: name, slug (unique, immutable),
  trade_license_no, drug_license_no, vat_registration_no, tin,
  subscription_plan (free/pro/enterprise), is_active, contact phone/email,
  website, logo_url, address line1/2, city, state, postal code, country,
  currency (ISO-4217, default BDT), timezone (IANA, e.g. Asia/Dhaka).

### 5.2 Key invariants

- Slug is unique and immutable.
- Currency defaults to BDT.
- One row per pharmacy business.
- Every tenant-scoped table carries `organization_id` referencing this table.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- Organization read/update request rates.
- Cross-tenant access attempts (NotFound rate on `:id` lookups).
- Concurrent update conflicts (SELECT FOR UPDATE wait times).

### 6.3 Slug management

- Slugs are url-safe and immutable; plan changes to slugs require migration
  and data reconciliation.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 404 on `/organizations/:id` | Cross-tenant access or missing org | Verify caller's org scope |
| 404 on `/organizations/current` | No tenant in token context | Check auth/tenant middleware |
| 409 on slug | Duplicate slug | Use unique slug |
| Concurrent update lost updates | Transaction lock conflict | Retry with backoff |

------------------------------------------------------------------------

## 8. Reconciliation

- Organization count must reconcile with active branches/users.
- Currency field must match ISO-4217 codes used elsewhere (e.g. Ledger).
- Timezone must match IANA IDs used for business date resolution.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Organization migrations.
2. Run `go build ./...` and `go test ./internal/modules/organization/...`.
3. Smoke test get-current, get-by-id, summary, and update flow.
4. Verify super-admin cross-org access and normal caller self-only access.

------------------------------------------------------------------------

## 10. Incident Response

- If organization data is corrupted, restore from backup.
- Do not manually edit slugs or currency in production; these affect all
  tenant-scoped references.
- Cross-tenant leakage: verify authorizeScope logic and middleware binding.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
- `docs/adr/` --- architecture decisions.
