# RBAC Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP RBAC module (`internal/modules/rbac`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

RBAC owns roles, permissions, role-permission grants, and user-role assignments.
It also owns the authorization decision: an in-process Casbin enforcer that
implements the RBAC model and is consulted by the `Protected` middleware on every
request hot path. It is both a CRUD module (roles/permissions endpoints) and the
authorization engine for the entire platform.

### 1.2 Ownership

- RBAC owns `roles`, `permissions`, `role_permissions`, `user_roles` tables.
- It never writes the `users` table (owned by user module); it joins read-only.
- RBAC is the single source of truth for authorization decisions.

### 1.3 Module Status

Implemented and mounted. Provides role/permission CRUD, role-permission grant
management, and the in-process enforcer used by all `Protected` routes.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Role CRUD (tenant-owned + shared system roles).
- Permission catalogue (seeded from constants matrix).
- Role-permission grants (replace entire set).
- User-role assignments (via user module endpoints, calling RBAC service).
- In-process Casbin enforcer with policy/grouping snapshot.
- Permission key format: `module:action`.

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| User identity/credentials | User / Auth |
| Authentication/sessions | Auth |
| Tenant/branch resolution | Auth / middleware |
| Business module permissions catalogue | Each module's constants |

### 2.3 Dependency direction

```
RBAC -> shared platform, common, errors, PostgreSQL repositories
All modules -> RBAC enforcer (via middleware.Protected)
User module -> RBAC service (for role assignment)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1`)

**Roles** (`/roles`):

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| POST | `/roles` | `CreateRole` | `auth_write` | `roles:create` |
| GET | `/roles` | `ListRoles` | `auth_read` | `roles:view` |
| GET | `/roles/:id` | `GetRole` | `auth_read` | `roles:view` |
| PATCH | `/roles/:id` | `UpdateRole` | `auth_write` | `roles:update` |
| DELETE | `/roles/:id` | `DeleteRole` | `auth_write` | `roles:delete` |
| GET | `/roles/:id/permissions` | `ListRolePermissions` | `auth_read` | `roles:view` |
| PUT | `/roles/:id/permissions` | `SetRolePermissions` | `auth_write` | `roles:update` |

**Permissions** (`/permissions`):

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| POST | `/permissions` | `CreatePermission` | `auth_write` | `permissions:create` |
| GET | `/permissions` | `ListPermissions` | `auth_read` | `permissions:view` |
| GET | `/permissions/:id` | `GetPermission` | `auth_read` | `permissions:view` |

User-role assignment endpoints are mounted under `/users/:id/roles` by the user
module but call the RBAC service.

### 3.2 RBAC permissions

- `roles:view`, `roles:create`, `roles:update`, `roles:delete`
- `permissions:view`, `permissions:create`

### 3.3 Rate policies

- `auth_read` --- read endpoints.
- `auth_write` --- mutation endpoints (with idempotency + audit).

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

RBAC is not behind a feature flag; it is mounted unconditionally. It is a core
platform module required by all other modules.

### 4.2 Seed data

`seed.go` seeds system roles (SUPER_ADMIN, ADMIN, etc.) and the permission
catalogue from the `constants.AllModules × AllActions` matrix.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entities

- `roles` --- tenant-owned or system-defined (OrganizationID nil = system).
  Fields: name, description, is_active, is_system, priority.
- `permissions` --- atomic capabilities named by (module, action). Seeded,
  effectively closed catalogue.
- `role_permissions` --- join table (role_id, permission_id), hard-delete on
  revoke.
- `user_roles` --- join table (user_id, role_id) with optional branch scope
  and expiry.

### 5.2 System roles

System roles (OrganizationID=nil) are shared across all tenants and read-only
via API. Their permissions apply in every domain (enforcer maps nil org to
wildcard domain "*").

### 5.3 Enforcer

- In-process Casbin enforcer implementing `config/casbin_model.conf`.
- Policy snapshot: roles, permissions, grants, user-role assignments.
- Inactive roles are excluded from snapshot.
- Expired user-role assignments are dropped without deletion.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity + enforcer loaded).

### 6.2 Monitoring

- Enforcer snapshot rebuild frequency and duration.
- Authorization decision latency (hot path).
- Failed authorization attempts (403 rate).
- Role/permission mutation audit trail.

### 6.3 Seed data verification

On deployment, verify system roles and permission catalogue are seeded:
```sql
SELECT count(*) FROM roles WHERE is_system = true;
SELECT count(*) FROM permissions;
```

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 403 on all endpoints | Enforcer not loaded or stale snapshot | Restart service; check seed data |
| Role not visible | Inactive or wrong tenant scope | Check is_active and organization_id |
| Permission missing | Not seeded or not granted to role | Run seed; check role_permissions |
| User has no permissions | No user_roles assignment or expired | Check user_roles table and expiry |
| Duplicate role name | Unique constraint violation | Use different name or update existing |

------------------------------------------------------------------------

## 8. Reconciliation

- Enforcer snapshot must reconcile with DB state (roles, grants, assignments).
- Permission catalogue must match `constants.AllModules × AllActions`.
- System role permissions must be complete for each seeded role.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all RBAC migrations.
2. Run seed data (system roles + permission catalogue).
3. Run `go build ./...` and `go test ./internal/modules/rbac/...`.
4. Verify enforcer loads and authorization works in staging.
5. Smoke test role CRUD and permission grant flow.

------------------------------------------------------------------------

## 10. Incident Response

- If authorization is broken, check enforcer snapshot and DB connectivity.
- Do not manually edit role/permission tables in production; use API.
- If a user is locked out, assign a role via direct DB insert as last resort,
  then restart to rebuild enforcer.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
- `docs/adr/` --- architecture decisions.
