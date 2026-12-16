# Analytics Module Runbook

This runbook covers operation and release of the sales-first Analytics module
(`internal/modules/analytics`). Read it with
`docs/runbook/deployment.md`, `docs/runbook/SALE.md`, and
`docs/runbook/incident_response.md`.

## 1. Module Status

Analytics is implemented for the sales-first read surface, but remains gated.
The default configuration disables the API and the outbox is also disabled by
default.

Implemented:

- Migration `000032_analytics_sales_projection.up.sql` creates the projection
  tables and indexes.
- Sale transactions append `sale.completed`, `sale.returned`, and
  `sale.voided` outbox events.
- The worker registers the three event handlers when the Analytics feature is
  enabled.
- The API mounts two read-only sales endpoints.
- RBAC requires `analytics:view`.
- Reads use only Analytics-owned projection tables and enforce tenant scope.

Release is not complete until migration, outbox, source event coverage, worker
processing, and reconciliation verification are confirmed. Other Analytics
contracts remain unimplemented and must not be exposed.

## 2. Ownership and Boundaries

Analytics owns derived, tenant-scoped projection state:

| Table | Purpose |
|---|---|
| `analytics_sales_daily` | Additive daily grain: organization, branch, date, and BDT |
| `analytics_sales_daily_contribution` | Idempotency ledger keyed by event ID |
| `analytics_projection_checkpoints` | Consumer checkpoint metadata; not an event-skipping authority |
| `analytics_projection_failures` | Sanitized projection failures |
| `analytics_projection_runs` | Manual/operational projection run records |
| `analytics_reconciliation_runs` | Projection/source reconciliation records |
| `analytics_dimension_snapshots` | Reserved historical dimension labels |

Analytics must not read or mutate source Sale, Purchase, Inventory, Ledger,
customer, or product facts directly. Sale remains the source owner and publishes
outbox events. Analytics only applies those events and reads the resulting
projection.

## 3. Endpoint Inventory

Both routes are mounted under `/api/v1` only when
`features.analytics_read_api=true`.

| Method | Full path | Permission | Rate policy |
|---|---|---|---|
| GET | `/api/v1/analytics/dashboard` | `analytics:view` | `auth_read` |
| GET | `/api/v1/analytics/sales/overview` | `analytics:view` | `auth_read` |

Both responses set `Cache-Control: private, no-store`.

### 3.1 Dashboard query

`GET /api/v1/analytics/dashboard`

Optional query parameter:

- `branch_id`: UUID intersected with the caller's effective branch scope.

The dashboard resolves "today" in `app.timezone` and falls back to
`Asia/Dhaka` when the service default is used. The current implementation does
not accept a date override through the HTTP API.

### 3.2 Sales overview query

`GET /api/v1/analytics/sales/overview`

Required parameters:

- `from`: inclusive RFC3339 timestamp or `YYYY-MM-DD`
- `to`: exclusive RFC3339 timestamp or `YYYY-MM-DD`

Optional parameters:

- `branch_id`: UUID intersected with effective branch scope
- `group_by`: `day` (default), `week`, or `month`
- `currency`: `BDT` (default and only accepted value)

Rules:

- `from` must be earlier than `to`.
- The range may not exceed 366 days.
- Unknown, repeated, empty, malformed, and oversized query parameters are rejected.
- The query string is limited to 2048 bytes.
- Week buckets use PostgreSQL `date_trunc('week', ...)`; the organization-level
  week-start policy is not yet finalized.

## 4. Authorization

The service derives organization and branch scope from the authenticated
principal. The client can narrow scope with `branch_id`, but cannot broaden it.
An organization-wide principal may select a branch or all authorized branches.
A branch-scoped principal may only select an assigned branch.

Organization and branch are also enforced in SQL as defense in depth.

`analytics:view` is the required permission. It is seeded for the expected
analytics-capable roles; verify assignments through RBAC rather than granting
the permission ad hoc.

## 5. Configuration

| Key or variable | Default | Purpose |
|---|---:|---|
| `features.analytics_read_api` / `FEATURES_ANALYTICS_READ_API` | false | Mount the API and register worker consumers |
| `outbox.enabled` / `OUTBOX_ENABLED` | false | Run the outbox dispatcher and handlers |
| `app.timezone` / `APP_TIMEZONE` | repository default | Business-date timezone for dashboard and projection |

Both feature and outbox settings must be enabled together. Configuration
validation rejects:

```text
features.analytics_read_api requires outbox.enabled=true for the projection consumer
```

Defaults are disabled in `config/config.yaml`, `config/config.dev.yaml`, and
`config/config.docker.yaml`. Do not enable only the API process: enable the
outbox and worker processing in the same intended release.

## 6. Projection Semantics

The grain is:

```text
organization_id + branch_id + business_date + currency
```

All money is BDT in integer minor units (paisa). Quantities use canonical
base-unit integers. The projections use:

- completed sale count
- gross sales
- discount total
- tax total
- net sales
- return total
- units sold

For idempotency, each outbox event has a stable event ID. The consumer inserts
an `analytics_sales_daily_contribution` row and silently ignores a redelivery
whose event ID already exists.

Event handling:

| Event | Projection effect |
|---|---|
| `sale.completed` | Add sale count and sale totals |
| `sale.returned` | Remove net sales and units; add return total |
| `sale.voided` | Negate the completed-sale contribution |

A projection checkpoint is optimization metadata. It must never be used to
decide that an event was processed.

## 7. Freshness and Missing Data

Freshness metadata includes:

- `generated_at`
- `data_as_of`
- `freshness_lag_seconds`
- `projection_version`
- `source_status`
- `timezone`
- `currency`

Missing projection rows are returned as:

- `source_status: "degraded"`
- `data_as_of: null`
- zero dashboard totals
- no buckets for an overview with no projection rows

Zero values for missing data are not authoritative current totals. Consumers
must inspect `source_status` and `data_as_of`, not only the numeric totals.

The repository resolves status from stored projection rows. It does not implement
a configurable stale-age threshold or automatically change a row to `delayed`
after a period. A stale-data policy must therefore be added and verified before
treating elapsed `freshness_lag_seconds` as an operational outage.

## 8. Release Checklist

Complete this checklist in staging, then production:

1. Back up PostgreSQL and record the migration and application versions.
2. Apply migration `000032_analytics_sales_projection`.
3. Verify the migration created all `analytics_*` tables and indexes.
4. Verify Sale events are produced transactionally for completed, returned,
   and voided operations.
5. Start the worker with `outbox.enabled=true`.
6. Verify the worker registers all three Analytics handlers.
7. Process or replay a known Sale fixture through the outbox.
8. Verify exactly one contribution exists per event ID and projection totals
   match the source fixture.
9. Redeliver the fixture event and verify projection totals do not change.
10. Produce a return and void fixture and verify the additive deltas.
11. Review `analytics_projection_failures`, outbox failure state, and worker logs.
12. Record and approve the source/projection reconciliation evidence.
13. Enable `FEATURES_ANALYTICS_READ_API=true` for API and worker processes.
14. Restart API and worker.
15. Verify `/livez`, `/readyz`, and `/healthz` and the Prometheus `/metrics`
    endpoint.
16. Smoke test both routes with a valid `analytics:view` token and branch scope.
17. Confirm missing data is disclosed as degraded/unavailable.
18. Run `go build ./...` and focused Analytics tests.

Do not enable the feature as a migration-only change. The API and worker must
agree on the feature and outbox configuration.

## 9. Pre-Production Reconciliation

No reconciliation automation or CLI is currently implemented. The
`analytics_reconciliation_runs` table is an operational record, not a running
gate.

Perform reconciliation manually before enabling reads:

1. Select a tenant, branch, date range, and BDT currency.
2. Obtain authoritative completed/return/void totals from Sale source facts.
3. Sum `analytics_sales_daily` for the same grain.
4. Compare completed count, gross, discount, tax, net, return, and units.
5. Confirm contribution rows cover each source event exactly once.
6. Re-deliver one event and confirm no projection delta is duplicated.
7. Insert or otherwise retain reconciliation evidence in
   `analytics_reconciliation_runs`, including source/projection time and
   mismatch count.
8. Only enable reads when mismatch count is zero and the evidence is current.

Do not repair source facts from Analytics. Correct the Sale event, producer,
consumer, or projection and rebuild or replay through controlled procedures.

## 10. Monitoring

Operational probes:

```powershell
(Invoke-WebRequest -UseBasicParsing http://localhost:8080/livez).StatusCode
(Invoke-WebRequest -UseBasicParsing http://localhost:8080/readyz).StatusCode
(Invoke-WebRequest -UseBasicParsing http://localhost:8080/healthz).StatusCode
```

Metrics currently emitted for Analytics:

| Metric | Labels | Use |
|---|---|---|
| `analytics_projection_events_total` | `consumer,result` | Consumer event outcomes |
| `analytics_query_duration_seconds` | `endpoint,result` | Dashboard and overview latency |

Additional Analytics metric vectors are registered but require future
instrumentation: projection lag, projection failures, cache, exports,
reconciliation mismatches, and worker queue depth. Do not build alerts solely
on those vectors until they are populated.

Watch the following through database state and logs:

- outbox event backlog and failed/expired events
- `analytics_projection_failures`
- contribution and projection row counts
- latest `analytics_sales_daily.data_as_of`
- checkpoint lag
- HTTP 401, 403, 422, 429, 500, and 503 rates

No stale threshold is configured in code. An alert on
`freshness_lag_seconds` must define and test an organization-approved threshold.

## 11. Diagnostic Queries

Run inside an approved PostgreSQL shell. Redact tenant IDs and customer evidence
before sharing output.

Projection status:

```sql
SELECT organization_id, branch_id, business_date, currency,
       completed_sale_count, net_sales, units_sold,
       projection_version, source_status, data_as_of, source_watermark
FROM analytics_sales_daily
WHERE organization_id = '<organization-uuid>'
ORDER BY business_date DESC, branch_id;
```

Contribution idempotency:

```sql
SELECT event_id, source_operation_id, source_module, aggregate_type,
       aggregate_version, completed_sale_count_delta, net_sales_delta,
       units_sold_delta, occurred_at
FROM analytics_sales_daily_contribution
WHERE organization_id = '<organization-uuid>'
  AND occurred_at >= now() - interval '24 hours'
ORDER BY occurred_at DESC;
```

Projection failures:

```sql
SELECT event_id, consumer_name, projection_name, error_class,
       attempt_count, first_failed_at, last_failed_at, next_retry_at, diagnostic
FROM analytics_projection_failures
WHERE organization_id = '<organization-uuid>'
   OR organization_id IS NULL
ORDER BY last_failed_at DESC
LIMIT 100;
```

Checkpoints:

```sql
SELECT consumer_name, organization_id, projection_name, schema_version,
       source_cursor, source_sequence, watermark, updated_at
FROM analytics_projection_checkpoints
WHERE organization_id = '<organization-uuid>';
```

## 12. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 404 or no `/api/v1/analytics/*` route | Feature disabled or API process not restarted | Check `FEATURES_ANALYTICS_READ_API`; confirm the API process config |
| 401 | Missing or expired authentication | Refresh or validate bearer token and session |
| 403 | Missing permission or branch/tenant scope | Verify `analytics:view` and effective branch assignments |
| 422 invalid currency | Currency is not BDT | Use `currency=BDT` or omit the parameter |
| 400 invalid dates | Date parse or range validation failed | Use RFC3339 or `YYYY-MM-DD`; ensure `from < to` |
| 422 range too large | Range exceeds 366 days | Shorten the requested range |
| 429 | `auth_read` or other middleware limit reached | Inspect rate-limit headers and Redis |
| 500 | Projection query or database failure | Correlate request ID with API and PostgreSQL logs |
| Dashboard totals zero and status degraded | No projection row for scope/date | Check worker/outbox, event production, and migration |
| Overview empty but status degraded | No matching projection rows | Verify date range, branch, currency, and event delivery |
| Projection count is duplicated | Replay bypassed event idempotency or event IDs changed | Inspect contribution event IDs and correct producer/consumer |
| Projection count is stale | Outbox backlog or worker outage | Check worker health, outbox backlog, and PostgreSQL |
| Consumer permanent failure | Invalid payload or unsupported event/schema | Inspect sanitized failure record and payload invariants |
| Slow overview | Large range or missing projection indexes | Validate migration 000032 and requested range |

## 13. Projection Rebuild and Recovery

No rebuild API or CLI is implemented. Do not manually update
`analytics_sales_daily` as a routine repair; edits bypass the contribution
idempotency ledger.

For a controlled rebuild:

1. Stop or contain Analytics reads with the feature flag.
2. Preserve source, outbox, projection, and worker evidence.
3. Define the organization and date range to rebuild.
4. Correct the producer or consumer defect.
5. Recreate projections only through a reviewed replay/rebuild process that
   deterministically re-applies stable event IDs.
6. Because contribution insertions are event-ID unique, replay is intended to
   be idempotent only for the existing event stream.
7. Run reconciliation against the Sale source.
8. Record a projection/reconciliation run and mismatch count.
9. Re-enable reads only after mismatch count is zero.

If a rebuild requires deleting projection rows or contribution history, take a
forensic backup and obtain operator approval first. Never delete source facts.

## 14. Incident Response

- Disable `FEATURES_ANALYTICS_READ_API=false` and restart API processes as the
  fastest containment if Analytics data is incorrect.
- Stop adding manual writes to projection tables.
- Preserve API, worker, outbox, Sale, and PostgreSQL evidence.
- Check outbox backlog, worker health, dead letters, and
  `analytics_projection_failures`.
- For degraded freshness, check Sale event production and outbox delivery.
- For wrong totals, compare source fixtures and outbox events before rebuilding.
- After repair, run reconciliation and focused Analytics tests before re-enable.

Do not publish missing projections as a real-time Sale report. Missing data must
remain explicitly degraded/unavailable.

## 15. Validation Commands

From `backend/`:

```powershell
go build ./...
go test ./internal/modules/analytics/...
go test ./internal/platform/config/...
go test ./internal/platform/telemetry/...
```

The minimum release validation is:

```powershell
go test ./internal/modules/analytics/... ./internal/platform/config/... ./internal/platform/telemetry/...
```

Also use migration and Docker Compose checks from `docs/runbook/deployment.md`.

## 16. Related Documents

- [ANALYTICS_CONTRACT.md](../adr/ANALYTICS_CONTRACT.md)
- [SALE.md](SALE.md)
- [deployment.md](deployment.md)
- [incident_response.md](incident_response.md)
- [REPORT.md](REPORT.md)
