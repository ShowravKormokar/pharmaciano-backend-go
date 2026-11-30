# User Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP User module (`internal/modules/user`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

User owns staff account management: create, list, read, update, status lifecycle,
and soft-delete of users, plus identity profile fields. It also surfaces
user-role and user-branch assignment endpoints (delegating to RBAC service).
It shares the `users` table with the auth module, which owns credentials and
authentication state.

### 1.2 Ownership

- User owns user management surface (CRUD, status, soft-delete, profile).
- User does NOT own credentials, password verification, login tracking, MFA
  secrets, lockout (those belong to auth module).
- User never reads/writes auth-owned columns beyond read-only display flags.
- User owns `user_profiles` identity fields only (extended HR/PII handled
  separately).

### 1.3 Module Status

Implemented and mounted. Provides full CRUD, status changes, soft-delete, self
endpoint (`/users/me`), role assignment, and branch assignment.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- User creation with profile and hashed password.
- List/get/update users (tenant-scoped).
- Status lifecycle transitions (with session revocation on deactivation).
- Soft-delete (with session revocation and email/username reuse).
- Self endpoint (authenticated-only, no RBAC gate).
- User-role assignment (delegating to RBAC service).
- User-branch assignment (with authz epoch bump).

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Credentials/password verification | Auth |
| Login tracking/lockout/MFA secrets | Auth |
| Role definitions/permissions | RBAC |
| Branch master data | Foundation |

### 2.3 Dependency direction

```
User -> RBAC service (role assignment)
User -> Auth (session revoker, authz bumper)
User -> shared platform, common, errors, PostgreSQL repositories
Auth -> User (read-only for credential lookup)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/users`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| POST | `/users` | `Create` | `auth_write` | `users:create` |
| GET | `/users` | `List` | `auth_read` | `users:view` |
| GET | `/users/me` | `Me` | `auth_read` | (authenticated only) |
| GET | `/users/:id` | `Get` | `auth_read` | `users:view` |
| PATCH | `/users/:id` | `Update` | `auth_write` | `users:update` |
| PATCH | `/users/:id/status` | `ChangeStatus` | `auth_write` | `users:update` |
| DELETE | `/users/:id` | `Delete` | `auth_write` | `users:delete` |
| GET | `/users/:id/roles` | `ListRoles` | `auth_read` | `users:view` |
| POST | `/users/:id/roles` | `AssignRole` | `auth_write` | `users:assign` |
| DELETE | `/users/:id/roles/:role_id` | `RevokeRole` | `auth_write` | `users:revoke` |
| GET | `/users/:id/branches` | `ListBranches` | `auth_read` | `users:view` |
| POST | `/users/:id/branches` | `AssignBranch` | `auth_write` | `users:assign` |
| DELETE | `/users/:id/branches/:branch_id` | `RevokeBranch` | `auth_write` | `users:revoke` |

### 3.2 RBAC permissions

- `users:view`, `users:create`, `users:update`, `users:delete`
- `users:assign`, `users:revoke`

### 3.3 Rate policies

- `auth_read` --- read endpoints.
- `auth_write` --- mutation endpoints (with idempotency + audit).

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

User is not behind a feature flag; it is mounted unconditionally. It is a core
platform module.

### 4.2 Cross-module ports

- `RoleService` (RBAC) --- backs role assignment endpoints.
- `SessionRevoker` (Auth) --- terminates sessions on status change/delete.
- `AuthzBumper` (Auth) --- advances authz epoch on branch assignment changes.

These ports may be nil before auth is wired; changes proceed but log warnings.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entities

- `users` --- shared with auth module. Managed subset: organization, branch,
  employee code, email, username, phone, status, stage, auth-owned read-only
  flags, joining date, employment type.
- `user_profiles` --- identity subset: first/last/middle name, display name,
  date of birth, gender, avatar URL.

### 5.2 Tenancy

- `organization_id` bound from caller's token, never client input.
- Cross-tenant access surfaces as NotFound (never Forbidden) to prevent
  existence probing.

### 5.3 Password handling

- Passwords are Argon2id-hashed on create.
- `password_hash` is write-only (never selected back, never serialized).

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- User creation/deletion rates.
- Status change frequency.
- Failed authorization attempts.
- Session revocation success on deactivation.

### 6.3 Initial admin provisioning

On first deployment, seed at least one SUPER_ADMIN user with a known password,
then force password change on first login.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 404 on user | Cross-tenant or deleted | Verify org scope; check soft-delete |
| 409 on create | Duplicate email/username/employee code | Use unique values |
| Status change doesn't revoke sessions | SessionRevoker port nil | Wire auth module |
| Branch assignment stale token | AuthzBumper port nil | Wire auth module |
| Password not hashed | Hasher not configured | Check New() wiring |

------------------------------------------------------------------------

## 8. Reconciliation

- User count must reconcile with active assignments.
- Soft-deleted users must have sessions revoked.
- Email/username/employee code uniqueness after soft-delete (reusable).

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all User migrations.
2. Seed initial admin user.
3. Run `go build ./...` and `go test ./internal/modules/user/...`.
4. Verify auth module is wired (revoker + bumper ports).
5. Smoke test create/login/status-change flow.

------------------------------------------------------------------------

## 10. Incident Response

- If a user is compromised, change status to inactive (revokes sessions).
- If auth ports are nil, restart with proper wiring.
- Do not manually edit password_hash; use auth password reset flow.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/runbook/RBAC.md` --- RBAC operational runbook.
- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
- `docs/adr/` --- architecture decisions.
