# Warehouse Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Warehouse module (`internal/modules/warehouse`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Warehouse owns storage locations that belong to a branch (which in turn belongs to
an organization). Stock is held against a warehouse, and exactly one warehouse
per branch may be the "main" one, used as the default stock location for that
branch.

### 1.2 Ownership

- Warehouse owns the `warehouses` table.
- It does NOT own branch/organization master data (those are foundation modules).
- Inventory depends on warehouses for stock location.

### 1.3 Module Status

Implemented and mounted. Provides full CRUD plus nested branch-scoped listing.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Warehouse CRUD (create, list, get, update, soft-delete).
- Branch-scoped listing (`GET /branches/:id/warehouses`).
- Main warehouse designation (one per branch).
- Capacity tracking (optional).

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Branch/organization master data | Foundation |
| Stock balances/movements | Inventory |
| Authentication/RBAC | Auth / RBAC |

### 2.3 Dependency direction

```
Warehouse -> shared platform, common, errors, PostgreSQL repositories
Inventory -> Warehouse (stock location)
Purchase -> Warehouse (receipt destination)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| POST | `/warehouses` | `Create` | `auth_write` | `warehouses:create` |
| GET | `/warehouses` | `List` | `auth_read` | `warehouses:view` |
| GET | `/warehouses/:id` | `Get` | `auth_read` | `warehouses:view` |
| PATCH | `/warehouses/:id` | `Update` | `auth_write` | `warehouses:update` |
| DELETE | `/warehouses/:id` | `Delete` | `auth_write` | `warehouses:delete` |
| GET | `/branches/:id/warehouses` | `ListByBranch` | `auth_read` | `warehouses:view` |

### 3.2 RBAC permissions

- `warehouses:view`, `warehouses:create`, `warehouses:update`, `warehouses:delete`

### 3.3 Rate policies

- `auth_read` --- read endpoints.
- `auth_write` --- mutation endpoints (with idempotency + audit).

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Warehouse is not behind a feature flag; it is mounted unconditionally. It is a
core platform module.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entity

- `warehouses` --- storage location under a branch. Fields: organization_id,
  branch_id, code (unique within branch), name, location, capacity, is_active,
  is_main.

### 5.2 Key invariants

- Code unique within branch (non-deleted).
- Exactly one main warehouse per branch (is_main).
- Organization and branch IDs are never taken from client input.
- Branch must belong to the caller's organization.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- Warehouse CRUD request rates.
- Main warehouse designation conflicts.
- Capacity utilization (if tracked).

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 409 on create | Duplicate code within branch | Use unique code per branch |
| Main warehouse conflict | Two warehouses marked is_main | Update one to is_main=false |
| Empty list by branch | No warehouses for that branch | Check branch scope and data |
| Cross-tenant access | Branch outside caller's org | Verify org/branch scope |

------------------------------------------------------------------------

## 8. Reconciliation

- Main warehouse count must be exactly 1 per active branch.
- Warehouse code uniqueness must hold within branch (non-deleted).
- Inventory balances must reference valid warehouses.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Warehouse migrations.
2. Run `go build ./...` and `go test ./internal/modules/warehouse/...`.
3. Smoke test CRUD and nested branch listing.

------------------------------------------------------------------------

## 10. Incident Response

- If warehouse data is corrupted, restore from backup.
- Do not hard-delete warehouses referenced by inventory; use soft-delete
  (is_active=false).
- Main warehouse conflicts: resolve by updating is_main flag.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
- `docs/adr/` --- architecture decisions.
