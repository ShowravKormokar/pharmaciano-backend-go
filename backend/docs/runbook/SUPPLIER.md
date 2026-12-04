# Supplier Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Supplier module (`internal/modules/supplier`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Supplier owns the organization-scoped supplier master data: identity, contact
details, regulatory licenses, and credit terms. It does NOT own payable
balances, purchase history, or inventory records — those belong to Purchase and
Ledger modules.

### 1.2 Ownership

- Supplier owns the `suppliers` table.
- It does NOT own financial balances (OpeningBalance, CurrentBalance are
  absent; Ledger owns payables).
- It does NOT own purchase orders/receipts (Purchase module).
- Supplier identity is referenced by Purchase for goods receipts and invoices.

### 1.3 Module Status

Implemented and mounted. Provides full CRUD (create, list, get, update,
soft-delete/archive). The module targets the schema AFTER a forward migration
adds `organization_id` column (see model.go migration dependency note).

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Supplier CRUD (create, list, get, partial update, soft-delete/archive).
- Organization-scoped supplier codes (unique within org).
- Contact person, phone, email, address, city, country.
- Regulatory fields: drug license number, TIN.
- Credit terms: credit limit, credit period days.
- Soft-delete preserves identity for historical purchase references.

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Payable balances / opening/current balances | Ledger |
| Purchase orders, goods receipts, supplier invoices | Purchase |
| Inventory stock/batches | Inventory |
| User identity | User |
| Organization master data | Organization |

### 2.3 Dependency direction

```
Supplier -> shared platform, common, errors, PostgreSQL repositories
Purchase -> Supplier (supplier reference)
Ledger -> Supplier (party reference for subledger)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/suppliers`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| POST | `/suppliers` | `Create` | `auth_write` | `suppliers:create` |
| GET | `/suppliers` | `List` | `auth_read` | `suppliers:view` |
| GET | `/suppliers/:id` | `Get` | `auth_read` | `suppliers:view` |
| PATCH | `/suppliers/:id` | `Update` | `auth_write` | `suppliers:update` |
| DELETE | `/suppliers/:id` | `Delete` | `auth_write` | `suppliers:delete` |

### 3.2 RBAC permissions

- `suppliers:view`, `suppliers:create`, `suppliers:update`, `suppliers:delete`

### 3.3 Rate policies

- `auth_read` --- read endpoints.
- `auth_write` --- mutation endpoints (with idempotency + audit).

### 3.4 Authorization invariants

- Organization ID comes only from trusted Principal/context, never request body.
- Cross-tenant reads surface as NotFound (never Forbidden) to prevent existence
  probing.
- Code is immutable (cannot be updated after creation).
- Supplier cannot be physically deleted; soft-delete only (preserves identity
  for Purchase/Ledger references).

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Supplier is not behind a feature flag; it is mounted unconditionally. It is a
core platform module.

### 4.2 Migration dependency

The deployed `suppliers` table must have an `organization_id` column added via
forward migration before enabling tenant APIs. Running against the un-migrated
table would fail or silently return cross-tenant rows because every repository
query filters on `organization_id`.

### 4.3 Update semantics

- Partial update (PATCH): nil fields unchanged; non-nil overwritten.
- Code and organization_id are immutable.
- Credit limit and credit period days are updatable.
- Runs under row lock (`SELECT ... FOR UPDATE`) to avoid lost updates.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entity

- `suppliers` --- organization-scoped supplier master. Fields: code (unique
  within org, immutable), name, contact_person, phone, email, address, city,
  country, drug_license_no, tin, credit_limit, credit_period_days, is_active.

### 5.2 Key invariants

- Code unique within organization (non-deleted).
- Organization ID bound from authenticated context, never client input.
- Soft-delete only (`is_active = false`); never physical delete.
- Financial balances (OpeningBalance, CurrentBalance) are NOT stored here;
  Ledger owns payables.
- Supplier identity preserved for historical purchase references.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- Supplier CRUD request rates.
- Duplicate code violations (409).
- Cross-tenant access attempts (NotFound rate).
- Soft-delete frequency.

### 6.3 Migration verification

Before enabling or after deploying:
```sql
-- Verify organization_id column exists and is populated
SELECT count(*) FROM suppliers WHERE organization_id IS NULL;
-- Should be 0
```

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 409 on create | Duplicate supplier code within org | Use unique code |
| 404 on supplier | Cross-tenant or archived | Verify org scope; check is_active |
| 409 on update | Concurrent update conflict | Retry with backoff |
| Financial fields missing | Not in model (by design) | Use Ledger for payable balances |
| Delete not removing | Soft-delete only | Expected; is_active = false |

------------------------------------------------------------------------

## 8. Reconciliation

- Supplier count must reconcile with active records.
- Supplier codes must be unique within organization (non-deleted).
- Purchase/Ledger references must point to valid suppliers (even archived).
- No OpeningBalance/CurrentBalance columns should exist in supplier table
  (migration task after Ledger reconciliation signed off).

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Supplier migrations (including organization_id column if not yet
   applied).
2. Run `go build ./...` and `go test ./internal/modules/supplier/...`.
3. Verify org_id backfill is complete (no NULL organization_id rows).
4. Smoke test CRUD flow.
5. Verify cross-tenant isolation (NotFound on other org's suppliers).

------------------------------------------------------------------------

## 10. Incident Response

- If supplier data is corrupted, restore from backup.
- Do not physically delete suppliers referenced by purchases/ledger; use
  soft-delete (archive).
- Financial discrepancy: check Ledger party balances, not supplier fields.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/adr/SUPPLIER_CONTRACT.md` --- architecture and implementation contract.
- `docs/runbook/PURCHASE.md` --- Purchase operational runbook.
- `docs/runbook/LEDGER.md` --- Ledger operational runbook.
- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
