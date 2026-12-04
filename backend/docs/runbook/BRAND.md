# Brand Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Brand module (`internal/modules/brand`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Brand owns pharmaceutical brand master data within an organization. Brands
represent the commercial identity under which medicines are marketed and are
referenced by the Medicine module. Each brand is associated with a manufacturer
and belongs to exactly one organization.

### 1.2 Ownership

- Brand owns the `brands` table.
- It does NOT own manufacturers (MasterData module) or medicines (Medicine
  module).
- Manufacturer eligibility is validated against MasterData on create/update.
- Brands are organization-scoped; a brand's organization determines the tenant
  scope for medicines that reference it.

### 1.3 Module Status

Implemented and mounted. Provides full CRUD (create, list, get, update,
soft-delete). Manufacturer change is restricted when medicines reference the
brand.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Brand CRUD (create, list, get, partial update, soft-delete/archive).
- Organization-scoped brand codes (unique within org).
- Manufacturer association (validated against MasterData).
- Country of origin and description fields.
- Soft-delete preserves identity for historical medicine references.
- Manufacturer change guard: cannot change manufacturer if medicines reference
  the brand.

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Manufacturer master data | MasterData |
| Medicine products | Medicine |
| Organization master data | Organization |
| Authentication/RBAC | Auth / RBAC |

### 2.3 Dependency direction

```
Brand -> MasterData (manufacturer validation)
Medicine -> Brand (brand reference; tenant scope via brand.organization_id)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/brands`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| POST | `/brands` | `Create` | `auth_write` | `brands:create` |
| GET | `/brands` | `List` | `auth_read` | `brands:view` |
| GET | `/brands/:id` | `Get` | `auth_read` | `brands:view` |
| PATCH | `/brands/:id` | `Update` | `auth_write` | `brands:update` |
| DELETE | `/brands/:id` | `Delete` | `auth_write` | `brands:delete` |

### 3.2 RBAC permissions

- `brands:view`, `brands:create`, `brands:update`, `brands:delete`

### 3.3 Rate policies

- `auth_read` --- read endpoints.
- `auth_write` --- mutation endpoints (with idempotency + audit).

### 3.4 Authorization invariants

- Organization ID comes only from trusted Principal/context, never request
  body/query.
- Cross-tenant reads surface as NotFound (never Forbidden) to prevent
  existence probing.
- Brand code is immutable (cannot be updated after creation).
- Brand cannot be physically deleted; soft-delete only (preserves identity
  for Medicine references).

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Brand is not behind a feature flag; it is mounted unconditionally. It is a
core platform module.

### 4.2 Update semantics

- Partial update (PATCH): nil fields unchanged; non-nil overwritten.
- Code and organization_id are immutable.
- Manufacturer change requires:
  - No medicines currently referencing the brand.
  - New manufacturer is eligible (active in MasterData).
- Runs under row lock (`SELECT ... FOR UPDATE`) to avoid lost updates.

### 4.3 Manufacturer eligibility

- On create and manufacturer update, the manufacturer must exist in
  MasterData and be active (`IsActive = true`) for the organization.
- Manufacturer validation is done in the same transaction as the brand write.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entity

- `brands` --- organization-scoped brand master. Fields: code (unique within
  org, immutable), name, manufacturer_id (FK to MasterData), country_of_origin,
  description, is_active.

### 5.2 Key invariants

- Code unique within organization (non-deleted).
- Organization ID bound from authenticated context, never client input.
- Soft-delete only (`is_active = false`); never physical delete.
- Manufacturer must be eligible (active in MasterData) on create/update.
- Manufacturer change blocked if medicines reference the brand.
- Brand's organization_id determines tenant scope for referencing medicines.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- Brand CRUD request rates.
- Duplicate code violations (409).
- Manufacturer change conflicts (referenced by medicines).
- Cross-tenant access attempts (NotFound rate).
- Soft-delete frequency.

### 6.3 Manufacturer validation

- Verify MasterData manufacturer table is populated before creating brands.
- Eligibility check runs in transaction; if manufacturer becomes inactive,
  existing brands are not affected but new updates will fail.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 409 on create | Duplicate brand code within org | Use unique code |
| 404 on brand | Cross-tenant or archived | Verify org scope; check is_active |
| 409 manufacturer change | Medicines reference this brand | Deactivate brand instead; create new brand |
| 404 manufacturer | Manufacturer inactive or missing | Check MasterData manufacturer table |
| 409 on update | Concurrent update conflict | Retry with backoff |
| Delete 409 | Brand referenced by medicines | Deactivate (is_active=false) instead |

------------------------------------------------------------------------

## 8. Reconciliation

- Brand count must reconcile with active records.
- Brand codes must be unique within organization (non-deleted).
- Manufacturer_id must reference valid, active MasterData manufacturer.
- Medicines referencing deactivated brands should be handled by Medicine
  module (not visible in active catalog).

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Brand migrations.
2. Run `go build ./...` and `go test ./internal/modules/brand/...`.
3. Verify MasterData manufacturer table is seeded.
4. Smoke test CRUD flow.
5. Verify cross-tenant isolation (NotFound on other org's brands).
6. Verify manufacturer change guard works (try changing manufacturer on
   referenced brand -> 409 Conflict).

------------------------------------------------------------------------

## 10. Incident Response

- If brand data is corrupted, restore from backup.
- Do not physically delete brands referenced by medicines; use soft-delete
  (is_active=false).
- Manufacturer discrepancy: check MasterData manufacturer table first.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/runbook/MASTERDATA.md` --- MasterData operational runbook.
- `docs/runbook/MEDICINE.md` --- Medicine operational runbook.
- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
