# Analytics Module Runbook

This runbook describes the operational, monitoring, troubleshooting, reconciliation,
and release procedures for the Pharmaciano ERP Analytics module
(`internal/modules/analytics`).

It must be read together with `docs/runbook/deployment.md` and
`docs/runbook/incident_response.md`.

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Analytics is a read-only consumer of source-domain facts. It owns versioned
sales-first projections, derived additive sales aggregates, contribution
history, checkpoint metadata, projection run/failure records, reconciliation
evidence, and dimension snapshots. It never mutates business facts and never
reads source-domain tables directly for reads; reads come from Analytics-owned
projection tables only.

### 1.2 Ownership

- Analytics owns `analytics_sales_daily`, `analytics_sales_daily_contribution`,
  `analytics_projection_checkpoint`, `analytics_projection_failure`,
  `analytics_projection_run`, `analytics_reconciliation_run`,
  `analytics_dimension_snapshot`.
- Analytics does NOT own Sale, Purchase, Inventory, Ledger, or any source
  business-domain tables.
- Source events (frozen Sale outbox events) are produced by the Sale module and
  consumed by an Analytics transactional consumer (not yet implemented).

### 1.3 Module Status

Partially implemented and gated. Two read-only endpoints are mounted only when
enabled: `GET /analytics/dashboard` and `GET /analytics/sales/overview`. The
module is gated behind `features.analytics_read_api` (default disabled) and
requires `outbox.enabled=true`. It must remain unregistered until:

- Migration `000032_analytics_sales_projection` is installed.
- Frozen Sale `sale.completed`, `sale.returned`, and `sale.voided` outbox
  contracts are produced by the Sale transaction.
- The transactional `analytics_sales_daily` consumer processes events.
- Reconciliation gates (projection vs. source snapshot) pass.
- All other endpoints in the contract (inventory, valuation, profitability,
  customer, exports) stay unexposed until their owner contracts, permissions,
  and gates pass.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Sales-first additive daily sales projection grain:
  `organization_id + branch_id + business_date + currency`.
- Dashboards (today snapshot) and sales overview (grouped additive buckets).
- Projection contribution history (idempotent, deduplicated source effects).
- Checkpoint, failure, run, reconciliation, and dimension snapshot tables.
- Freshness disclosure (missing/stale projection is degraded/unavailable, never
  fabricated as zero current data).
- Money in integer minor units (BDT paisa); no float for money.
- Quantities in canonical base-unit integers (no float).

### 2.2 Out of scope (owned by other modules)

| Concern | Owning module |
|---|---|
| Sale orders, receipts, invoices, payments | Sale |
| Purchase orders, receipts, invoices | Purchase |
| Stock, batches, movements, cost layers | Inventory |
| COA, journals, account balances | Ledger |
| Source event production (outbox) | Sale module |
| Business-domain mutations | Source modules |

### 2.3 Dependency direction

```
Sale (outbox) -> Analytics transactional consumer -> analytics_sales_daily
Analytics -> shared platform, common, errors, PostgreSQL repositories
Other modules -> Analytics (read-only projections, if exposed)
```

Analytics must never call source modules directly. Source modules produce
events; Analytics consumes them.

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/analytics`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| GET | `/analytics/dashboard` | `GetDashboard` | `auth_read` | `analytics:view` |
| GET | `/analytics/sales/overview` | `GetSalesOverview` | `auth_read` | `analytics:view` |

All other contract endpoints (inventory, valuation, profitability, customer,
exports) are intentionally unregistered until gated.

### 3.2 RBAC permissions

- `analytics:view` --- read analytics projections.

### 3.3 Rate policies

- `auth_read` --- read endpoints.

### 3.4 Authorization invariants

- Organization ID comes only from trusted Principal/context.
- Branch scope is enforced separately from organization scope.
- A requested branch outside effective scope is denied (never broadens access).
- Cross-tenant access is impossible by construction.

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Analytics is gated behind `features.analytics_read_api` (default `false`).
Do not enable until all prerequisites in §1.3 are satisfied.

### 4.2 Relevant config keys

| Key | Default | Purpose |
|---|---|---|
| `features.analytics_read_api` | false | Enable analytics read endpoints |
| `pagination.default_limit` | 20 | Default page size |

### 4.3 Currency policy

The initial release is BDT-only. Currency must not be silently converted.
Requests with non-BDT currency are rejected.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entities

- `analytics_sales_daily` --- additive daily sales projection grain
  (`organization_id + branch_id + business_date + currency`).
- `analytics_sales_daily_contribution` --- immutable, deduplicated source
  contributions for idempotent replay/rebuild.
- `analytics_projection_checkpoint` --- consumer progress tracking
  (optimization only; never used to skip unprocessed events).
- `analytics_projection_failure` --- sanitized projection handler failures
  (no raw sensitive payloads).
- `analytics_projection_run` --- rebuild/backfill/switch operation records.
- `analytics_reconciliation_run` --- projection vs. source snapshot comparison.
- `analytics_dimension_snapshot` --- historical tenant-safe dimension labels.

### 5.2 Source status values

`current`, `delayed`, `rebuilding`, `degraded`.

### 5.3 GroupBy values

`day`, `week`, `month` (default `day`).

### 5.4 Key invariants

- Missing projection rows are reported as degraded/unavailable, never as zero
  current data.
- `from` must be earlier than `to`; date range max 366 days for sales overview.
- Currency is BDT-only (initial release).
- Money uses integer minor units (paisa); never `float32`/`float64`.
- Quantities use canonical base-unit integers.
- Week-start policy is unresolved; `date_trunc('week', ...)` is used but not
  finalized policy.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Enabling the analytics read API

1. Install `analytics_*` projections/migrations.
2. Verify frozen Sale outbox event contracts and producers exist.
3. Verify the transactional consumer processes events into projections.
4. Run reconciliation (projection vs. source snapshot) and confirm gates pass.
5. Set `features.analytics_read_api=true`.
6. Restart API process.
7. Verify `GET /analytics/dashboard` returns 200 with auth token.

### 6.2 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.3 Monitoring

- Query rate/latency for `/analytics/dashboard` and `/analytics/sales/overview`.
- Error rate by endpoint (4xx/5xx).
- Freshness lag seconds (time since projection `data_as_of`).
- Source status distribution (`current`/`delayed`/`rebuilding`/`degraded`).
- Projection failure count and retry rates.

### 6.4 Projection rebuild

1. Record a projection run (`analytics_projection_run`).
2. Replay source events into `analytics_sales_daily` via the transactional
   consumer.
3. Record checkpoint metadata.
4. Run reconciliation against source snapshot.
5. Update run status to succeeded/failed.

### 6.5 Reconciliation

1. Capture authoritative source snapshot (Sale module).
2. Compare projection aggregates to source.
3. Record `analytics_reconciliation_run` with mismatch count and severity.
4. Do NOT repair source facts from Analytics; fix the consumer/projection.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 404 on `/analytics` | Feature flag disabled or routes not mounted | Check `features.analytics_read_api` |
| 401/403 | Missing `analytics:view` permission | Verify RBAC assignment |
| Degraded/unavailable freshness | Projection missing or stale | Check consumer health and event lag |
| 422 invalid currency | Non-BDT currency requested | Use BDT only |
| 422 date range too large | Range exceeds 366 days | Reduce date range |
| Projection failure | Consumer error processing event | Check `analytics_projection_failure` |
| Slow queries | Missing indexes on projection tables | Review migration indexes |

------------------------------------------------------------------------

## 8. Reconciliation

- Projection `analytics_sales_daily` must reconcile to source Sale facts
  (completed sales, gross/net sales, units sold).
- Contribution history must be deduplicated by `event_id`; no duplicate
  effects from redelivery.
- Reconciliation runs must pass before enabling the feature flag.
- Missing projections are degraded, never fabricated as zero.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all Analytics migrations.
2. Implement transactional consumer and verify event processing.
3. Run reconciliation against Sale source snapshot.
4. Run `go build ./...` and `go test ./internal/modules/analytics/...`.
5. Enable `features.analytics_read_api` in staging; smoke test both endpoints.
6. Verify freshness metadata is returned correctly.
7. Promote to production with flag enabled.

------------------------------------------------------------------------

## 10. Incident Response

- If projection data is inconsistent, stop new reads (flag already disables
  if off) and investigate consumer lag.
- Do not manually mutate projection tables; fix the consumer and rebuild.
- For degraded source status, check upstream Sale module health and outbox
  delivery.
- Missing projections: report as unavailable, never as zero current data.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/adr/` --- analytics architecture decisions (if present).
- `docs/runbook/SALE.md` --- Sale operational runbook (source of events).
- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
