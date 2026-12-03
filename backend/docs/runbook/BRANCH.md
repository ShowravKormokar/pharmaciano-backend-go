# Branch Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Branch module (`internal/modules/branch`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Branch owns physical pharmacy outlets (stores) that belong to an organization.
A branch is the primary branch-scoping unit: users, stock, sales, and purchases
are all attributed to one. Exactly one branch per organization is the "default"
(`is_default`), used when a request does not name a branch explicitly.

### 1.2 Ownership

- Branch owns the `branches` table.
- It does NOT own organization master data (Organization module).
- It does NOT own warehouses, users, stock, or sales (those are separate
  modules that reference branches).

### 1.3 Module Status

Implemented and mounted. Provides full CRUD (create, list, get, partial update,
full replace, soft-delete). The default-branch invariant is enforced
transactionally.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Branch CRUD (create, list, get, PATCH, PUT, soft-delete).
- Single-default invariant (one default branch per org).
- Code uniqueness within organization (non-deleted).
- Last-branch guard (org must always have at least one branch).
- Branch-scoped warehouse listing (via warehouse module at
  `/branches/:id/warehouses`).

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Organization master data | Organization |
| Warehouses | Warehouse |
| Users/roles | User / RBAC |
| Stock/sales/purchases | Inventory / Sale / Purchase |
| Analytics/summary | Analytics / Report |

### 2.3 Dependency direction

```
Branch -> shared platform, common, errors, PostgreSQL repositories
Organization -> Branch (tenant root)
Warehouse -> Branch (storage location)
User -> Branch (branch assignment)
Inventory/Sale/Purchase -> Branch (branch scope)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/branches`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| POST | `/branches` | `Create` | `auth_write` | `branches:create` |
| GET | `/branches` | `List` | `auth_read` | `branches:view` |
| GET | `/branches/:id` | `Get` | `auth_read` | `branches:view` |
| PATCH | `/branches/:id` | `Update` | `auth_write` | `branches:update` |
| PUT | `/branches/:id` | `Replace` | `auth_write` | `branches:update` |
| DELETE | `/branches/:id` | `Delete` | `auth_write` | `branches:delete` |

Nested routes (owned by other modules):

| Method | Path | Owner | Permission |
|---|---|---|---|
| GET | `/branches/:id/warehouses` | Warehouse | `warehouses:view` |
| GET | `/branches/:id/users` | User | `users:view` |
| GET | `/branches/:id/summary` | Analytics | `analytics:view` |

### 3.2 RBAC permissions

- `branches:view`, `branches:create`, `branches:update`, `branches:delete`

### 3.3 Rate policies

- `auth_read` --- read endpoints.
- `auth_write` --- mutation endpoints (with idempotency + audit).

### 3.4 Authorization invariants

- Organization ID comes only from trusted Principal/context, never client
  input.
- All repository methods are tenant-scoped (`organization_id` predicate).
- Branch ID from URL is validated to belong to the caller's organization.

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Branch is not behind a feature flag; it is mounted unconditionally. It is a
core platform module.

### 4.2 Update semantics

- `PATCH` (partial): nil fields unchanged; non-nil overwritten. Promoting to
  default demotes the previous default in the same transaction.
- `PUT` (full replace): resulting row is exactly the request (code and
  organization_id excepted, which stay fixed). Optional fields absent from
  the request become NULL.
- Both run under row lock (`SELECT ... FOR UPDATE`) to avoid lost updates.

### 4.3 Default-branch invariant

- Exactly one branch per organization has `is_default = true`.
- Creating a default branch clears the default flag on all other branches
  in the same transaction.
- Promoting an existing branch to default does the same.

### 4.4 Last-branch guard

- An organization must always have at least one branch.
- Deleting the last remaining branch returns `409 Conflict`.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entity

- `branches` --- physical outlet of an organization. Fields: organization_id,
  code (unique within org, non-deleted), name, is_active, is_default, address,
  city, state, postal_code, country, email, phone, latitude, longitude,
  open_time, close_time (HH:MM 24h).

### 5.2 Key invariants

- Code unique within organization (non-deleted).
- Exactly one default branch per organization.
- At least one branch per organization (last-branch guard).
- Organization ID never taken from client input.
- Time fields use HH:MM 24-hour format.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- Branch CRUD request rates.
- Default-branch conflicts (should be zero if invariant holds).
- Last-branch guard trigger (delete refusals).
- Concurrent update wait times (SELECT FOR UPDATE).

### 6.3 Nested route coordination

- Warehouse, User, and Analytics modules mount nested routes under
  `/branches/:id/...`. All must reuse the `:id` wildcard (Gin radix router
  constraint).
- Warehouse's `ListByBranch` ignores any `branch_id` query param; the path
  wins.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 409 on create | Duplicate code within org | Use unique code per org |
| 409 on delete | Last remaining branch | Create another branch first |
| Two defaults | Race condition or bug | Check transactional default clearing |
| 404 on branch | Cross-tenant or deleted | Verify org scope; check soft-delete |
| Nested route panic | Wildcard name mismatch | Ensure `:id` is used consistently |
| PUT blanks fields | Absent optional fields become NULL | Use PATCH for partial updates |

------------------------------------------------------------------------

## 8. Reconciliation

- Default branch count must be exactly 1 per organization.
- Branch count must be >= 1 per organization.
- Code uniqueness must hold within org (non-deleted).
- All branch references (users, warehouses, inventory, sales, purchases) must
  point to valid, non-deleted branches.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Branch migrations.
2. Run `go build ./...` and `go test ./internal/modules/branch/...`.
3. Verify nested route wiring (warehouse module).
4. Smoke test CRUD, default promotion, and delete guard.

------------------------------------------------------------------------

## 10. Incident Response

- If default-branch invariant is violated, manually clear duplicates:
  keep one `is_default=true`, set rest to false.
- If an org has zero branches (should not happen), insert a default branch
  manually.
- Do not hard-delete branches referenced by users/stock/sales; use soft-delete.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/runbook/ORGANIZATION.md` --- Organization operational runbook.
- `docs/runbook/WAREHOUSE.md` --- Warehouse operational runbook.
- `docs/runbook/USER.md` --- User operational runbook.
- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
