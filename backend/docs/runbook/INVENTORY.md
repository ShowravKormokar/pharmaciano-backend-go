# Inventory Module Runbook

This runbook describes operations, monitoring, troubleshooting, reconciliation,
and release procedures for the Inventory module
(`backend/internal/modules/inventory`). Read it with
[`INVENTORY_CONTRACT.md`](../adr/INVENTORY_CONTRACT.md),
[`PURCHASE.md`](PURCHASE.md), [`SALE.md`](SALE.md), [`LEDGER.md`](LEDGER.md),
and [`deployment.md`](deployment.md).

---

## 1. Module Overview

### 1.1 Purpose

Inventory is the authoritative operational record for physical stock. It owns
lot/batch identity, warehouse balances, reservations, stock movements, cost
layers and allocations, adjustments, transfers, recalls, stock counts, and
reorder policies.

Inventory is transactional domain data, not a generic quantity CRUD resource.
Stock writes must conserve quantities, preserve append-only movement evidence,
respect tenant and warehouse scope, and coordinate Ledger and the owning
Purchase or Sale workflow.

### 1.2 Ownership

- Inventory owns batch identity, stock balances, reservations, movements,
  cost layers, adjustments, transfers, recalls, stock counts, and reorder
  policies.
- Medicine owns medicine/variant identity and canonical unit conversion.
- Purchase owns procurement and orchestrates Purchase-originated stock effects.
- Sale owns checkout and orchestrates Sale-originated stock effects.
- Ledger owns chart of accounts and accounting journals.
- Warehouse and Branch own location master data.

Inventory must not create or maintain duplicate medicine, supplier, customer,
warehouse, journal, user, or permission records.

### 1.3 Module Status

The API currently exposes one read route:

```text
GET /api/v1/inventory/batches
```

The normalized Inventory schema is installed additively by
`000026_inventory_core.up.sql`, while legacy tables from `000007_inventory_batch`
remain in use by the existing Purchase/Sale and other legacy schema paths.

The Inventory module is mounted unconditionally. It has no public mutation
routes. Reservation, FEFO, movement, adjustment, transfer, recall, stock-count,
and cost-layer operations must remain internal service capabilities until their
transactions, RBAC, audit, idempotency, and OpenAPI contracts are complete.

---

## 2. Scope and Boundaries

| Concern | Owning module |
|---|---|
| Lot identity and physical stock | Inventory |
| Medicine/variant and base-unit conversion | Medicine |
| Purchase orders and goods receipts | Purchase |
| Sale checkout and customer returns | Sale |
| COA and journal entries | Ledger |
| Warehouse and branch master data | Warehouse / Branch |
| Authentication, tenant scope, and RBAC | Auth / Middleware / RBAC |
| Audit and idempotency infrastructure | Shared infrastructure |

### Dependency direction

```text
Purchase -> Inventory application port
Sale -> Inventory application port
Inventory -> Medicine conversion definitions
Inventory -> Warehouse/Branch validated scope
Inventory -> Ledger through an orchestrating workflow
```

The Purchase or Sale workflow owns the outer transaction for commercial
operations and passes the same PostgreSQL transaction context to Inventory,
Ledger, audit, and outbox writes. Inventory must never independently
begin or commit a transaction inside a Purchase or Sale workflow.

---

## 3. Endpoint and Permission Inventory

### Implemented route

| Method | Path | Handler | Permission | Rate policy |
|---|---|---|---|---|
| `GET` | `/api/v1/inventory/batches` | `ListBatches` | `inventory:view` | `auth_read` |

The route is organization-scoped and additionally applies the caller's effective
branch scope.

### Query parameters

| Parameter | Type | Behavior |
|---|---|---|
| `cursor` | string | Signed cursor from a previous response |
| `limit` | integer | Cursor-page size; normalized to a maximum of 100 |
| `branch_id` | UUID | Optional branch filter within caller scope |
| `warehouse_id` | UUID | Optional warehouse filter within caller scope |
| `variant_id` | UUID | Optional medicine variant filter |
| `status` | enum | `active`, `inactive`, `exhausted`, or `recalled` |
| `condition` | enum | `sellable`, `quarantined`, `damaged`, `expired`, `recalled`, or `in_transit` |
| `q` | string | Case-insensitive lot-number prefix, maximum 80 characters |

Unsupported query parameters are rejected. Sorting is not accepted; batch
responses use:

```text
created_at DESC, id DESC
```

The response is a cursor page containing `items`, `has_more`, and optional
`next_cursor`. Cost values and purchase valuation fields are not exposed.

### Authorization invariants

- Organization ID comes only from the trusted authenticated context.
- Branch scope comes from the caller's effective scope.
- A `branch_id` or `warehouse_id` is a resource filter, not a tenant override.
- `organization_id`, `branch_id`, `warehouse_id`, `performed_by`, and
  `approved_by` cannot be trusted from request bodies.
- `X-Branch-ID` is not an arbitrary branch selector.
- Cross-tenant inventory IDs must not leak data; repository queries are
  organization-scoped.
- Warehouse filters must resolve to a warehouse in the caller's organization
  and effective branch scope.

---

## 4. Requests and Responses

### List batches example

```powershell
$headers = @{ Authorization = "Bearer $env:ACCESS_TOKEN" }

$uri = "http://localhost:8080/api/v1/inventory/batches" +
       "?limit=50&status=active&condition=sellable"

Invoke-RestMethod -Method Get -Uri $uri -Headers $headers
```

Follow-up page:

```powershell
$nextCursor = [uri]::EscapeDataString($result.pagination.next_cursor)
$uri = "http://localhost:8080/api/v1/inventory/batches" +
       "?limit=50&cursor=$nextCursor"

Invoke-RestMethod -Method Get -Uri $uri -Headers $headers
```

The exact response envelope follows the shared API contract.

### Batch list fields

Each item contains:

- Batch ID
- Medicine variant ID
- Lot number
- Expiry date and precision
- Recall status
- Batch status
- Sellable on-hand quantity
- Active reserved quantity
- Available quantity
- Non-sellable on-hand quantity

Available quantity is calculated as:

```text
sellable_on_hand - active_reserved
```

No cost, Ledger, supplier, purchase, or movement detail is included.

---

## 5. Data Model Summary

### 5.1 Legacy schema

Migration `000007_inventory_batch.up.sql` creates the legacy operational tables:

- `inventory_batches`
- `stock_movements`
- `warehouse_transfers`
- `warehouse_transfer_items`

These tables remain compatible with existing Purchase/Sale data. Do not assume
legacy quantities or stock movements are automatically equivalent to the
normalized Inventory model.

### 5.2 Normalized core schema

Migration `000026_inventory_core.up.sql` additively creates the normalized
inventory model:

- `inventory_batch_identities`
- `inventory_legacy_batch_links`
- `inventory_balances`
- `inventory_movements`
- `inventory_reservations`
- `inventory_reservation_lines`
- `inventory_cost_layers`
- `inventory_cost_allocations`
- `inventory_adjustments`
- `inventory_adjustment_lines`
- `inventory_transfers`
- `inventory_transfer_lines`
- `inventory_recalls`
- `inventory_stock_counts`
- `inventory_stock_count_lines`
- `inventory_reorder_policies`

### 5.3 Quantity conventions

- Quantities use `int64` canonical base units.
- Package or strip quantities must be converted through Medicine's conversion
  definitions.
- Monetary values use integer minor units and `BDT` in the normalized model.
- Binary floating-point quantity or monetary arithmetic is prohibited.

### 5.4 Balance invariants

```text
available = on_hand - reserved
0 <= reserved <= on_hand
on_hand >= 0
```

Additional invariants:

- Negative stock is forbidden.
- Reservations cannot exceed sellable available quantity.
- Only the `sellable` condition may reserve stock.
- Quarantined, damaged, expired, recalled, and in-transit stock is not sellable.
- Batch identity is organization-scoped.
- Balances are organization, branch, warehouse, batch, and condition scoped.
- Movements are append-only and trigger-based changes/deletes are rejected.
- Replay of an operation line cannot append another movement.

### 5.5 FEFO policy

The implemented FEFO allocator:

1. Filters by organization, branch, warehouse, and variant.
2. Requires a sellable balance.
3. Requires an active, clear-recall batch.
4. Requires day-level expiry precision.
5. Excludes expired batches.
6. Uses earliest expiry date first.
7. Uses batch ID as a stable tie-breaker.
8. Allocates from available quantity (`on_hand - reserved`).

The allocator only calculates allocations. It does not lock or mutate balances.
Callers must reload candidates and apply PostgreSQL row locks in a transaction.

---

## 6. Configuration

Inventory is a core module and is not behind a feature flag.

### Required configuration

| Key | Purpose |
|---|---|
| `pagination.cursor_signing_key` | Signs and validates Inventory cursors |
| `pagination.default_limit` | Default cursor page size |
| `pagination.max_limit` | Maximum cursor page size |

The API rejects startup if the cursor signing key is shorter than 32 bytes.
Inventory also requires database connectivity and valid tenant/RBAC middleware.

The API process does not run migrations. Apply migrations explicitly before
starting or rolling Inventory API replicas.

---

## 7. Pre-Deployment Migration Procedure

### 7.1 Backup

Take a verified PostgreSQL backup and record the migration version. Confirm that
legacy Inventory, Purchase, and Sale data is included.

### 7.2 Verify migration readiness

Migration `000026` is additively normalized and depends on organization,
branch, warehouse, medicine variant, supplier, and user data already being
available.

Before applying it:

1. Verify migrations `000002` onward through `000025` are applied.
2. Verify organization, branch, and warehouse composite keys exist.
3. Verify medicine variants exist.
4. Verify the legacy `inventory_batches` table exists.
5. Verify user IDs used for movement evidence exist.
6. Decide how legacy batch rows will be linked to normalized batch identities.
7. Obtain approval for any initial balance or cost-layer reconciliation.

Do not use migration down scripts as application rollback. Migration
`000026_inventory_core.down.sql` removes normalized Inventory tables and helper
indexes and must not be run during a normal application rollback.

### 7.3 Apply migrations

From `backend/`:

```powershell
go run ./cmd/migrate -direction up
```

For Docker:

```powershell
docker compose -f deployments/docker/docker-compose.yaml run --rm migrate
docker compose -f deployments/docker/docker-compose.yaml logs migrate
```

Do not bypass migration failure or force a migration version without a documented
database incident procedure.

---

## 8. Post-Deployment Verification

### 8.1 Health

```powershell
Invoke-RestMethod "http://localhost:8080/livez"
Invoke-RestMethod "http://localhost:8080/health"
Invoke-RestMethod "http://localhost:8080/readyz"
```

`/livez`, `/healthz`, and `/health` indicate process liveness. `/readyz`
includes dependency readiness and is the traffic-eligibility probe.

### 8.2 Schema verification

```sql
SELECT table_name
FROM information_schema.tables
WHERE table_schema = 'public'
  AND table_name LIKE 'inventory_%'
ORDER BY table_name;
```

Verify normalized balances, movements, reservations, cost layers, and the
movement immutability trigger:

```sql
SELECT tgname, tgenabled
FROM pg_trigger
WHERE tgrelid = 'inventory_movements'::regclass
  AND NOT tgisinternal;
```

Expected trigger:

```text
tr_inventory_movements_immutable
```

### 8.3 API smoke test

Use an authenticated principal with `inventory:view`:

1. Call `/api/v1/inventory/batches?limit=20`.
2. Confirm `200`, organization scope, and bounded item count.
3. Follow `next_cursor` if `has_more=true`.
4. Reuse the same cursor with a different filter and expect invalid-cursor
   rejection.
5. Filter by `variant_id`, `warehouse_id`, `status`, `condition`, and lot prefix.
6. Confirm no cost or purchase valuation fields appear.
7. Request another organization's warehouse or branch and confirm no cross-tenant
   data is returned.

### 8.4 Reconciliation

Run normalized balance and movement checks:

```sql
-- Negative or invalid normalized balances
SELECT id, organization_id, branch_id, warehouse_id, batch_id,
       condition, on_hand_quantity, reserved_quantity
FROM inventory_balances
WHERE on_hand_quantity < 0
   OR reserved_quantity < 0
   OR reserved_quantity > on_hand_quantity
   OR (condition <> 'sellable' AND reserved_quantity <> 0);

-- Invalid reservation totals
SELECT r.id,
       SUM(l.reserved_quantity) AS reserved,
       SUM(l.consumed_quantity) AS consumed,
       SUM(l.released_quantity) AS released
FROM inventory_reservations r
JOIN inventory_reservation_lines l
  ON l.organization_id = r.organization_id
 AND l.reservation_id = r.id
WHERE r.status = 'active'
GROUP BY r.id
HAVING SUM(l.reserved_quantity) <= 0
    OR SUM(l.consumed_quantity + l.released_quantity) > SUM(l.reserved_quantity);

-- Negative cost-layer remainders
SELECT id, organization_id, batch_id, original_quantity,
       remaining_quantity
FROM inventory_cost_layers
WHERE remaining_quantity < 0
   OR remaining_quantity > original_quantity;
```

Compare normalized movements with balance quantities only after all links are
initialized and reconciled. Movement quantity does not include a value-only
adjustment unless explicitly modelled.

### 8.5 Legacy reconciliation

```sql
-- Legacy batch movement imbalance
SELECT b.id,
       b.quantity_received,
       b.quantity_available,
       b.quantity_reserved,
       b.quantity_sold,
       b.quantity_returned,
       b.quantity_damaged,
       COALESCE(SUM(sm.quantity_delta), 0) AS movement_delta
FROM inventory_batches b
LEFT JOIN stock_movements sm ON sm.batch_id = b.id
WHERE b.deleted_at IS NULL
GROUP BY b.id
HAVING b.quantity_available < 0
    OR b.quantity_reserved < 0;
```

Investigate mismatches; do not write corrective legacy rows until the normalized
and legacy authorities have been reconciled and approved.

---

## 9. Monitoring and Alerts

Monitor the Inventory API, PostgreSQL, and application metrics.

### Suggested alerts

| Signal | Trigger |
|---|---|
| Batch-list `5xx` rate | Sustained increase above API baseline |
| Batch-list latency | Database or cursor-work regression |
| Invalid cursor responses | Spike may indicate key rotation or client replay |
| Negative normalized balance | Zero tolerance; page immediately |
| Reservation overage | Reserved quantity exceeds on-hand or non-sellable reservation |
| Movement immutability error | Update/delete attempt against append-only evidence |
| FEFO insufficient stock | Increased failures may indicate expiry, recall, or data issue |
| Cost-layer remainder negative | Page Inventory/Ledger owners immediately |
| Cross-tenant query mismatch | Investigate tenant middleware and repository filters |
| Legacy reconciliation mismatch | Create an incident and stop unreviewed writes |

Check:

- Inventory batch-list request rate and latency
- Cursor decode failures
- Database query latency
- Balance invariant violations
- Movement replay or duplicate-operation errors
- Reservation expiry and consumption failures
- Cost allocation failures
- FEFO allocation failures
- Purchase/Sale orchestration rollbacks

---

## 10. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| Empty batch list | No balances in scope, branch filter, or normalized data | Check organization/branch scope and legacy/normalized linkage |
| `400 invalid inventory batch query` | Unsupported parameter or invalid UUID/status/limit/cursor | Compare request with route contract |
| `400 cursor invalid` | Tampered, expired, different-filter, or wrong-signing-key cursor | Re-run from the first page; verify key rotation |
| `403` or `401` | Missing `inventory:view`, tenant context, or auth session | Verify RBAC assignment and principal context |
| Cross-tenant data appears | Repository or tenant-scope regression | Stop writes; inspect organization predicates |
| Slow batch list | Missing warehouse/branch index or broad lot search | Check migration indexes and filters |
| FEFO insufficient stock | No eligible batch or available sellable quantity | Check expiry, recall, status, reservations, and conditions |
| Negative balance attempt | Bug or invariant bypass | Stop mutation and reconcile movement history |
| Reserved exceeds on-hand | Reservation or balance update bug | Reconcile reservation lines and balance row |
| Movement update/delete rejected | Append-only trigger | Use reversal or compensating movement |
| Cost remainder negative | Over-allocation or wrong cost source | Reconcile movement/cost allocations |
| Purchase or Sale stock mismatch | Workflow transaction or port implementation bug | Compare outer transaction, movement operation ID, and journal |

### Diagnostic queries

```sql
SELECT *
FROM inventory_batch_identities
WHERE id = '<batch-uuid>';

SELECT *
FROM inventory_balances
WHERE batch_id = '<batch-uuid>';

SELECT *
FROM inventory_movements
WHERE batch_id = '<batch-uuid>'
ORDER BY occurred_at DESC, id DESC
LIMIT 100;

SELECT *
FROM inventory_reservations
WHERE owner_type = 'sale'
  AND owner_id = '<sale-or-checkout-uuid>';
```

Capture audit and operation IDs before running a correction.

---

## 11. Reconciliation

Reconcile Inventory after migrations, stock corrections, Purchase receipts,
Sale consumption, transfers, and stock counts:

1. Every normalized balance has organization, branch, warehouse, and batch scope.
2. Every normalized balance satisfies non-negative and reservation invariants.
3. Every active reservation line references a valid sellable balance and batch.
4. Every movement references its operation, operation line, balance, branch,
   warehouse, and batch.
5. Movement replay is blocked by operation and operation-line uniqueness.
6. Movement updates and deletes are rejected.
7. Cost-layer remaining quantities remain within original quantities.
8. Cost allocations sum to no more than the related movement and layer evidence.
9. FEFO eligibility excludes expired, recalled, inactive, non-sellable, and
   insufficient-availability stock.
10. Purchase receipt and Sale checkout effects reconcile with Inventory movements
    and Ledger journals.
11. Legacy `inventory_batches` values reconcile with approved migration/linkage
    plans before normalized values become authoritative.

Do not reconcile through direct balance edits. Use compensating movements,
approved adjustments, reversals, or the owning workflow.

---

## 12. Release Procedure

1. Back up PostgreSQL and record migration version.
2. Apply migrations `000007` and `000026` as required by the target schema.
3. Confirm normalized/legacy batch mapping and reconciliation sign-off.
4. Verify cursor signing key is at least 32 bytes and consistent across replicas.
5. Run formatting and targeted tests:

   ```powershell
   cd backend
   gofmt -w .
   go test ./internal/modules/inventory/...
   go vet ./...
   make oapi-all
   ```

6. Deploy API replicas only after migrations complete successfully.
7. Verify `/livez`, `/health`, `/readyz`, PostgreSQL, and RBAC.
8. Smoke test `/api/v1/inventory/batches`.
9. Verify signed cursor pagination across replicas.
10. Verify cross-tenant and branch/warehouse isolation.
11. Verify FEFO unit tests and staging allocation behavior.
12. Run normalized and legacy reconciliation checks.
13. Monitor `5xx`, cursor failures, negative balances, and movement rollbacks.

Do not enable undocumented public writes. Public mutation endpoints require
separate feature, migration, audit, idempotency, and OpenAPI review.

---

## 13. Incident Response

- Treat negative stock or a stock-Ledger mismatch as a P1 inventory incident.
- Stop unreviewed Inventory, Purchase, and Sale mutations.
- Preserve database backup, audit records, operation IDs, movements, and
  reservation/cost evidence.
- Investigate append-only movement history; do not manually edit balances.
- Use compensating movements or approved reversals.
- Coordinate Purchase or Sale rollback with Ledger reversal/reconciliation.
- Do not run migration down scripts during application rollback.
- Follow [`incident_response.md`](incident_response.md) for escalation and
  restoration.

---

## 14. Related Documents

- [`INVENTORY_CONTRACT.md`](../adr/INVENTORY_CONTRACT.md)
- [`PURCHASE.md`](PURCHASE.md)
- [`SALE.md`](SALE.md)
- [`LEDGER.md`](LEDGER.md)
- [`MEDICINE.md`](MEDICINE.md)
- [`WAREHOUSE.md`](WAREHOUSE.md)
- [`deployment.md`](deployment.md)
- [`incident_response.md`](incident_response.md)
- [`db_backup_restore.md`](db_backup_restore.md)
