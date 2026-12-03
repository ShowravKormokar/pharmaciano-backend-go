# Customer Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Customer module (`internal/modules/customer`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Customer owns minimal customer identity records at the organization level, with
branch-level visibility controls. It manages customer CRUD (create, list, get,
update, archive), consent records, and branch visibility grants. Financial
fields (credit limit, current due) are stored but are NOT authoritative —
ownership lies with the Ledger module.

### 1.2 Ownership

- Customer owns the `customers`, `customer_consents`, and
  `customer_branch_visibility` tables.
- It does NOT own customer financial balances (Ledger owns those).
- It does NOT own user identity (User module).
- Loyalty points are exposed as-is but financial authority is Ledger.

### 1.3 Module Status

Implemented and mounted. Provides full CRUD, consent management, and branch
visibility controls.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Customer CRUD (create, list, get, update, soft-archive).
- Branch visibility (grant/revoke/list).
- Consent records (add/list).
- Auto-generated customer codes.
- Tenant-scoped, branch-filtered reads.

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Customer financial balances/credit | Ledger |
| User identity/authentication | User / Auth |
| Sale/checkout | Sale |
| Loyalty program logic | Sale / Analytics |

### 2.3 Dependency direction

```
Customer -> shared platform, common, errors, PostgreSQL repositories
Sale -> Customer (customer reference on sale documents)
Ledger -> Customer (party reference for subledger)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/customers`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| POST | `/customers` | `Create` | `auth_write` | `customers:create` |
| GET | `/customers` | `List` | `auth_read` | `customers:view` |
| GET | `/customers/:id` | `Get` | `auth_read` | `customers:view` |
| PATCH | `/customers/:id` | `Update` | `auth_write` | `customers:update` |
| DELETE | `/customers/:id` | `Archive` | `auth_write` | `customers:delete` |
| GET | `/customers/:id/consents` | `ListConsents` | `auth_read` | `customers:view` |
| POST | `/customers/:id/consents` | `AddConsent` | `auth_write` | `customers:update` |
| GET | `/customers/:id/branches` | `GetBranchVisibility` | `auth_read` | `customers:view` |
| POST | `/customers/:id/branches` | `GrantBranchVisibility` | `auth_write` | `customers:update` |
| DELETE | `/customers/:id/branches` | `RevokeBranchVisibility` | `auth_write` | `customers:delete` |

### 3.2 RBAC permissions

- `customers:view`, `customers:create`, `customers:update`, `customers:delete`

### 3.3 Rate policies

- `auth_read` --- read endpoints.
- `auth_write` --- mutation endpoints (with idempotency + audit).

### 3.4 Authorization invariants

- Organization ID bound from caller's token, never client input.
- Branch visibility enforced: a customer is only visible to branches that have
  been granted access.
- Cross-tenant access surfaces as NotFound (never Forbidden) to prevent
  existence probing.

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Customer is not behind a feature flag; it is mounted unconditionally. It is a
core platform module.

### 4.2 Customer code generation

- Auto-generated codes use `CUST-XXXXXX` format (8 hex chars).
- For production, should use a DB sequence/table-based generator (noted as
  tech debt in service code).

### 4.3 Financial fields

- `CreditLimit` and `CurrentDue` are stored but NOT authoritative.
- Ledger owns customer financial balances.
- Do not use these fields for accounting decisions.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entities

- `customers` --- organization-scoped customer identity. Fields: code (auto),
  name, phone, email, address, city, date of birth, gender, blood group,
  loyalty points, credit limit, current due, notes, is_active.
- `customer_consents` --- consent records per customer.
- `customer_branch_visibility` --- branch-level access grants per customer.

### 5.2 Key invariants

- Customer code unique within organization (non-deleted).
- Branch visibility must exist for a customer to be visible to a caller.
- Financial fields are denormalized copies; Ledger is authoritative.
- Soft-delete (archive) preserves historical references.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- Customer CRUD request rates.
- Branch visibility grant/revoke frequency.
- Consent recording rates.
- Cross-tenant access attempts (NotFound on `:id`).

### 6.3 Customer code uniqueness

- Monitor for duplicate code generation (unlikely with UUID-based, but
  possible under high concurrency).
- Consider migrating to DB sequence for production scale.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 404 on customer | Not visible to caller's branches or archived | Check branch visibility grants |
| 409 duplicate code | Code collision (rare) | Retry create; investigate generator |
| Customer not visible after create | Branch visibility not granted | Verify `AddBranchVisibility` in create flow |
| Financial data stale | CreditLimit/CurrentDue not synced | Check Ledger integration; these are non-authoritative |
| Consent list empty | No consents recorded | Expected for new customers |

------------------------------------------------------------------------

## 8. Reconciliation

- Customer count must reconcile with active records.
- Branch visibility grants must be consistent with customer list results.
- Financial fields (credit limit, current due) must not be used for
  accounting; reconcile against Ledger party balances.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Customer migrations.
2. Run `go build ./...` and `go test ./internal/modules/customer/...`.
3. Smoke test CRUD, consent, and branch visibility flows.
4. Verify cross-tenant isolation (NotFound on other org's customers).

------------------------------------------------------------------------

## 10. Incident Response

- If customer data is corrupted, restore from backup.
- Do not hard-delete customers referenced by sales/ledger; use archive.
- Financial discrepancy: check Ledger party balances, not customer fields.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/runbook/LEDGER.md` --- Ledger operational runbook.
- `docs/runbook/SALE.md` --- Sale operational runbook.
- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
