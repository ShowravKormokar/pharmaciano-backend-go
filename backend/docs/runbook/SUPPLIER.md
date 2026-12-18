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

Implemented and mounted through `cmd/api/main.go`. It provides organization-
scoped create, list, get, partial update, and soft-delete/archive. Migration
`000036_supplier_tenant_ownership` is required before tenant APIs can run safely.
The migration intentionally refuses to guess ownership for existing rows.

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

The `/suppliers/{id}/purchases` and `/suppliers/{id}/ledger` routes described in
`SUPPLIER_CONTRACT.md` are not enabled yet. Supplier must not expose a direct
balance or purchase-history substitute until delegated Purchase/Ledger contracts
are implemented.

### 3.4 Authorization invariants

- Organization ID comes only from trusted Principal/context, never request body.
- Cross-tenant reads surface as NotFound to prevent existence probing.
- Code and organization ownership are immutable after creation.
- PATCH omission is distinct from explicit null; omitted nullable fields remain
  unchanged and explicit null clears the stored nullable column.
- Supplier cannot be physically deleted; archive sets both `deleted_at` and
  `is_active = false`, preserving Purchase/Inventory/Ledger references.
- Ordinary detail/list responses mask TIN. Full TIN is not a list field.

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Supplier is not behind a feature flag; it is mounted unconditionally. It is a
core platform module.

### 4.2 Migration dependency

Deploy migration `000036_supplier_tenant_ownership.up.sql` before enabling or
calling Supplier tenant APIs. It:

- refuses to run while existing supplier rows have unmapped tenant ownership;
- adds `organization_id` only after the data-ownership guard passes;
- changes code uniqueness to `(organization_id, code)`;
- adds tenant-scoped indexes and composite supplier foreign keys for purchases
  and inventory batches;
- adds credit-limit and credit-period non-negative constraints.

Do not bypass the migration guard by assigning a default organization. Existing
suppliers require an approved, auditable organization mapping reconciliation.

### 4.3 Update semantics

- Partial update (PATCH): omitted fields remain unchanged.
- Explicit JSON null clears supported nullable string fields.
- Code and organization ownership are immutable.
- Credit limit and credit-period values must be finite/non-negative and fit
  `NUMERIC(15,4)` / the integer constraint.
- Updates run under `SELECT ... FOR UPDATE` inside a transaction.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entity

- `suppliers` --- organization-scoped supplier master. Fields: code (unique
  within org, immutable), name, contact_person, phone, email, address, city,
  country, drug_license_no, tin, credit_limit, credit_period_days, is_active.

### 5.2 Key invariants

- Code unique within organization among non-deleted suppliers.
- Organization ID bound from authenticated context, never client input.
- Archive sets `deleted_at` and `is_active = false`; physical delete is forbidden
  for normal operations.
- Opening/current balances remain absent from Supplier API and model ownership.
  Any legacy supplier balance columns require signed Ledger reconciliation before
  any retirement migration.
- TIN is masked in ordinary API responses.
- Supplier identity is preserved for historical purchase and inventory references.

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
SELECT count(*) AS unmapped_suppliers
FROM suppliers
WHERE organization_id IS NULL;
-- Must return 0.

SELECT count(*) AS cross_tenant_purchases
FROM purchases p
JOIN suppliers s ON s.id = p.supplier_id
WHERE p.organization_id <> s.organization_id;
-- Must return 0 after migration.

SELECT count(*) AS cross_tenant_batches
FROM inventory_batches b
JOIN suppliers s ON s.id = b.supplier_id
WHERE b.organization_id <> s.organization_id;
-- Must return 0 after migration.
```

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 409 on create | Duplicate supplier code within org | Use an organization-unique code |
| 404 on supplier | Cross-tenant or archived | Verify org scope; confirm archive state |
| 400 numeric/nullable error | Invalid credit term or nullable string value | Correct type, bounds, or length |
| 409 migration guard | Existing suppliers have no proven organization ownership | Stop; perform approved ownership reconciliation |
| Financial fields missing | Not in model (by design) | Use Ledger for payable balances |
| Delete not removing | Archive sets deleted_at and is_active=false | Expected; do not use for new purchases |

------------------------------------------------------------------------

## 8. Reconciliation

- Supplier count must reconcile with active/archive records.
- Supplier codes must be unique within organization among non-deleted rows.
- Purchase and inventory composite references must match the supplier organization.
- No Supplier API response or service write may act as a payable balance source.
- Legacy `opening_balance` / `current_balance` values remain a separate migration
  and reconciliation concern; never silently drop or overwrite them.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply migration `000036_supplier_tenant_ownership` after confirming the migration
   guard passes and ownership is reconciled.
2. Run `gofmt -w .`, `go test ./...`, `go vet ./...`, and the OpenAPI `oapi-all`
   gate.
3. Verify no supplier or cross-module tenant mismatch remains.
4. Smoke test create/list/get/update/archive using a real principal and organization.
5. Verify cross-tenant get/list/update/delete return NotFound and that TIN is masked.
6. Verify inactive suppliers are rejected by Purchase approval/commit flows when
   those eligibility gates are released.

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
