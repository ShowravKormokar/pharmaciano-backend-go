# Middleware Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Middleware stack (`internal/middleware`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Middleware provides the shared HTTP request processing pipeline for the
Pharmaciano ERP API. It implements authentication, authorization, rate limiting,
idempotency, audit logging, security headers, CORS, CSRF protection, request
correlation, timeout enforcement, body limits, and observability. Every API
request traverses this chain.

### 1.2 Ownership

- Middleware owns the request processing pipeline and cross-cutting concerns.
- It does NOT own business logic, domain models, or database schemas.
- Domain modules (Auth, RBAC, Audit) implement the interfaces defined in
  `deps.go` (`Authenticator`, `Authorizer`, `AuditSink`, `SessionToucher`).

### 1.3 Module Status

Implemented and mounted. The middleware container is constructed in the
composition root (`cmd/api/main.go`) with real implementations injected for
production. Default "deny-all" stubs log warnings if not replaced.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Global chain (always on): RequestID, Recovery, AccessLog, SecurityHeaders,
  CORS, OriginGuard, BodyLimit.
- Protected chain (per-route): Auth, IdleSession, Tenant, RBAC.
- Optional per-route middleware: RateLimit (user/IP/email), Idempotency,
  Audit (mutations), AuditRead (sensitive reads), Timeout.
- Dependency injection container for pluggable Auth/RBAC/Audit implementations.

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Token issuance/validation | Auth |
| Role/permission policy | RBAC |
| Audit record storage | Audit |
| Session management | Auth |
| Business logic | Domain modules |

### 2.3 Dependency direction

```
Middleware -> Auth (Authenticator, SessionToucher)
Middleware -> RBAC (Authorizer)
Middleware -> Audit (AuditSink)
Middleware -> Config, Redis, Metrics, Logger (platform)
Domain modules -> Middleware (Protected() chain)
```

------------------------------------------------------------------------

## 3. Middleware Chain Inventory

### 3.1 Global Chain (`Middleware.Global()`) — outermost → innermost

| Order | Middleware | Purpose |
|---|---|---|
| 1 | `RequestID()` | Correlation ID (adopt client or mint UUIDv7) |
| 2 | `Recovery()` | Panic → 500, log stack, protect from torn responses |
| 3 | `AccessLog()` | Structured access log with identity/latency |
| 4 | `SecurityHeaders()` | CSP, HSTS, X-Frame-Options, etc. |
| 5 | `CORS()` | Origin allowlist, preflight handling |
| 6 | `OriginGuard()` | CSRF origin validation (ADR §12) |
| 6 | `BodyLimit()` | Request body size limit (configurable) |

### 3.2 Protected Chain (`Middleware.Protected(module, action)`)

| Order | Middleware | Purpose |
|---|---|---|
| 1 | `Auth()` | Bearer token validation → Principal on context |
| 2 | `IdleSession()` | Session idle timeout enforcement (configurable) |
| 3 | `Tenant()` | Branch scope resolution (X-Branch-ID / X-Branch-IDs) |
| 4 | `RBAC(module, action)` | Server-side permission check via Authorizer |

### 3.3 Optional Per-Route Middleware

| Middleware | Applied to | Purpose |
|---|---|---|
| `RateLimit(policy)` / `RateLimitByIP(policy)` | Auth/read/write | Token bucket via Redis (fail-open for non-security) |
| `RateLimitByEmail(policy)` | Login/forgot/reset | Account-level rate limiting (HMAC-email, fail-closed) |
| `Idempotency()` | Mutations (POST/PUT/PATCH/DELETE) | Deduplication via Redis (key = user + Idempotency-Key) |
| `Audit()` | Mutations | Immutable audit record with masked request body |
| `AuditRead()` | Sensitive GET (audit-logs) | Read access audit without body capture |
| `Timeout(duration)` | Long-running routes | Context deadline (maps to 504) |

### 3.4 Chain Order (outermost → innermost)

```
request_id → telemetry(span) → recovery → access-log → security-headers →
cors → origin-check → body-limit → [timeout] → [rate-limit] → auth →
tenant → rbac → [idempotency] → handler → [audit]
```

Bracketed stages are applied per route-family by the router.

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Config keys (config.yaml)

| Key | Default | Purpose |
|---|---|---|
| `server.body_limit_mb` | 10 | Request body size limit |
| `rate_limit.enabled` | true | Master enable for rate limiting |
| `rate_limit.policies.*` | per-policy | Limit/window per policy name |
| `idempotency.ttl` | 24h | Redis TTL for idempotency keys |
| `idempotency.key_max_length` | 255 | Max idempotency key length |
| `session.idle_timeout` | 0 (disabled) | Idle session timeout |
| `security.origin_check.enabled` | true | CSRF origin guard |
| `security.hsts.enabled` | false | HSTS header emission |
| `security.hsts.max_age` | 31536000 | HSTS max-age (seconds) |
| `security.hsts.include_subdomains` | true | HSTS includeSubDomains |
| `security.hsts.preload` | false | HSTS preload (prod only) |
| `cors.allow_origins` | [] | Allowed origins (wildcard supported) |
| `cors.allow_credentials` | false | Allow credentials |
| `cors.allow_methods` | standard | Allowed methods |
| `cors.allow_headers` | standard | Allowed headers |
| `cors.expose_headers` | [] | Exposed headers |
| `cors.max_age` | 600s | Preflight cache TTL |
| `jwt.secret` | required | HMAC secret for email rate limiter |

### 4.2 Rate limit policies (default names)

- `auth_read`, `auth_write` — general API
- `login_per_ip`, `login_per_email` — login
- `refresh` — token refresh
- `reset` — password reset
- `audit_read`, `audit_read_ip` — audit log reads
- `search` — search endpoints

Security-critical policies (`login_*`, `refresh`, `reset`, `auth_write`,
`audit_read*`) **fail closed** if Redis is unavailable. Others fail open
with loud logging.

### 4.3 Feature gating

- Middleware is always mounted; no feature flag.
- Individual policies can be disabled via config (limit=0 or missing).
- IdleSession is no-op if `session.idle_timeout <= 0` or `SessionToucher` nil.
- OriginGuard is no-op if `security.origin_check.enabled = false` or CORS
  `allowAll = true`.

------------------------------------------------------------------------

## 5. Key Interfaces (Dependency Injection)

| Interface | Purpose | Implemented by |
|---|---|---|
| `Authenticator` | `Authenticate(ctx, token) → Principal` | Auth module |
| `Authorizer` | `Enforce(ctx, sub, dom, obj, act) → (bool, error)` | RBAC module |
| `AuditSink` | `Record(ctx, AuditEntry)` | Audit module (Asynq producer) |
| `SessionToucher` | `TouchSession(ctx, sessionID, ip, now, idleTimeout) → (active, error)` | Auth module |

Default stubs: `denyAllAuthenticator`, `denyAllAuthorizer`, `nopAuditSink`.
Startup logs warn if stubs are not replaced.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` — general liveness.
- `GET /ready` — readiness (includes Redis connectivity for rate limiting).

### 6.2 Monitoring

| Metric | Source | Alert threshold |
|---|---|---|
| `http_requests_total` | AccessLog | — |
| `http_request_duration_seconds` | AccessLog | p99 > 2s |
| `rate_limit_exceeded_total` | RateLimit | spike > baseline |
| `idempotency_conflicts_total` | Idempotency | any |
| `audit_events_dropped_total` | Audit (sink) | any |
| `security_denials_total` | Tenant/OriginGuard | spike |
| `session_idle_timeouts_total` | IdleSession | — |
| `panic_recovered_total` | Recovery | any |

### 6.3 Redis dependencies

- Rate limiting: Redis required. Security policies fail closed; others fail open.
- Idempotency: Redis required. Fails open with logging if unavailable.
- IdleSession: Requires `SessionToucher` (DB). No-op if nil.

### 6.4 Audit recording

- Mutation audit (`Audit()`) captures: request ID, actor, tenant, branch,
  method, route, module/action, IP, UA, status, error code, latency,
  masked request body (JSON only, 16 KiB cap, sensitive fields redacted).
- Read audit (`AuditRead()`) captures same minus body.
- Sink writes asynchronously via `context.WithoutCancel` to avoid deadline
  coupling.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| All protected routes return 401 | Authenticator not injected | Check composition root wiring |
| All RBAC checks deny | Authorizer not injected | Check composition root wiring |
| Audit events not persisted | AuditSink not injected | Check composition root wiring |
| Rate limit 503 on login | Redis down + security policy | Restore Redis; check `securityCriticalRatePolicy` |
| Rate limit silently passes | Redis down + non-security policy | Expected fail-open; fix Redis |
| Idempotency 409 conflict | Same key, different body | Client bug: regenerate key |
| Idempotency 409 in-flight | Duplicate request concurrent | Client should retry with backoff |
| CORS 403 on preflight | Origin not in allowlist | Add origin to `cors.allow_origins` |
| OriginGuard 403 | Cross-site form POST | Use SameSite cookies; verify Origin header |
| HSTS not emitted | `security.hsts.enabled=false` or non-prod | Enable in prod config |
| Request timeout 504 | Handler ignores context | Make handler context-aware |
| Body limit 413 | Upload > `body_limit_mb` | Increase limit or use chunked upload |

------------------------------------------------------------------------

## 8. Reconciliation

- Rate limit counters (Redis) must reconcile with access log 429 counts.
- Idempotency key TTL (24h default) should exceed maximum expected retry
  window.
- Audit event count must reconcile with mutation endpoint calls (success +
  failure).
- Session idle timeout enforcement must match Auth session TTL.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply any Config schema changes (new rate limit policies, HSTS settings).
2. Run `go build ./...` and `go test ./internal/middleware/...`.
3. Verify composition root injects real Auth/RBAC/Audit implementations.
4. Check startup logs: no "stub wiring" warnings for Authenticator,
   Authorizer, AuditSink.
5. Smoke test:
   - Login → token → protected route.
   - Rate limit: burst requests → 429.
   - Idempotency: POST with key → replay same key → 200 (replayed).
   - CORS: browser preflight → 204 with headers.
   - OriginGuard: cross-site POST → 403.
   - Audit: check audit-logs for mutation record.

------------------------------------------------------------------------

## 10. Incident Response

- **Redis outage**: Security rate limiters fail closed (503). Non-security
  fail open. Prioritize Redis recovery.
- **Auth module down**: All protected routes 401. Check Auth service health.
- **RBAC enforcer cache stale**: Permission changes not reflected. Check
  AuthzBumper integration (epoch bump on role assignment).
- **Audit sink backlog**: Asynq queue growing. Scale workers or increase
  concurrency.
- **Panic storm**: Recovery logs stack traces. Check for nil pointer
  dereferences in new handler code.
- **HSTS preload accidentally enabled in dev**: Browsers will cache for
  months. Remove preload, wait for expiration, or use different domain.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/adr/` — ADR §12 (CSRF), §16 (Rate limiting), §19 (Branch scope).
- `docs/runbook/deployment.md` — deployment procedures.
- `docs/runbook/incident_response.md` — incident response procedures.
- `docs/runbook/RBAC.md` — RBAC operational runbook.
- `docs/runbook/AUDIT.md` — Audit operational runbook.
- `docs/runbook/AUTH.md` — Auth operational runbook (if exists).
