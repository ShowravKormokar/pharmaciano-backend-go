# Medicine Module Runbook

This runbook describes the operational, monitoring, troubleshooting, and release
procedures for the Pharmaciano ERP Medicine module (`internal/modules/medicine`).

------------------------------------------------------------------------

## 1. Module Overview

### 1.1 Purpose

Medicine owns the central product catalogue: product/formulation identity, MasterData
and Brand references, package variants, and barcodes used for POS lookup. It does
not own branch/warehouse stock, acquisition cost, selling price, reorder policy,
or import/export job execution.

### 1.2 Ownership

- Medicine owns `medicines`, `medicine_variants`, and `medicine_barcodes`.
- The legacy `medicine_price_history` table is not served by Medicine; price
  history belongs to Pricing and the API remains blocked until an approved
  Pricing adapter exists.
- It does NOT own stock (Inventory), pricing (Pricing), purchase cost (Purchase),
  or brand/supplier master data (those are separate modules).
- Brand's organization determines tenant scope (medicines table has no
  organization_id column; tenant resolved via brand).

### 1.3 Module Status

Implemented and mounted. Provides catalogue CRUD, search, exact lookup,
variants, and barcodes. Composition/revision history and import/export are
target-contract capabilities, not implemented APIs. Price history is blocked
pending a Pricing adapter.

------------------------------------------------------------------------

## 2. Scope and Boundaries

### 2.1 In scope

- Medicine CRUD (create, list, get, update, archive).
- Bounded text search and exact lookup.
- Variant management (add, update, archive).
- Barcode management (add, deactivate).
- Price-history compatibility route (returns 501 until a Pricing adapter exists).

### 2.2 Out of scope

| Concern | Owning module |
|---|---|
| Branch/warehouse stock | Inventory |
| Acquisition cost | Purchase / Inventory |
| Selling price / price books | Pricing |
| Reorder policy | Inventory |
| Brand/supplier master data | Brand / Supplier |
| Import/export jobs | Shared job framework |

### 2.3 Dependency direction

```
Medicine -> MasterData (reference lookups), Brand (tenant scope)
Inventory -> Medicine (variant identity, unit conversion)
Purchase -> Medicine (product identity)
Sale -> Medicine (product lookup)
```

------------------------------------------------------------------------

## 3. Endpoint and Permission Inventory

### 3.1 Routes (registered in `routes.go`, mounted under `/api/v1/medicines`)

| Method | Path | Handler | Rate policy | Permission |
|---|---|---|---|---|
| POST | `/medicines` | `Create` | `auth_write` | `medicines:create` |
| GET | `/medicines` | `List` | `auth_read` | `medicines:view` |
| GET | `/medicines/search` | `Search` | `search` | `medicines:view` |
| POST | `/medicines/lookup` | `Lookup` | `auth_read` | `medicines:view` |
| GET | `/medicines/:id` | `Get` | `auth_read` | `medicines:view` |
| PATCH | `/medicines/:id` | `Update` | `auth_write` | `medicines:update` |
| DELETE | `/medicines/:id` | `Delete` | `auth_write` | `medicines:delete` |
| GET | `/medicines/:id/variants` | `ListVariants` | `auth_read` | `medicines:view` |
| POST | `/medicines/:id/variants` | `CreateVariant` | `auth_write` | `medicines:update` |
| PATCH | `/medicines/:id/variants/:variant_id` | `UpdateVariant` | `auth_write` | `medicines:update` |
| DELETE | `/medicines/:id/variants/:variant_id` | `DeleteVariant` | `auth_write` | `medicines:update` |
| GET | `/medicines/:id/barcodes` | `ListBarcodes` | `auth_read` | `medicines:view` |
| POST | `/medicines/:id/barcodes` | `CreateBarcode` | `auth_write` | `medicines:update` |
| DELETE | `/medicines/:id/barcodes/:bc_id` | `DeleteBarcode` | `auth_write` | `medicines:update` |
| GET | `/medicines/:id/price-history` | `PriceHistory` | `auth_read` | `medicines:view` |

### 3.2 RBAC permissions

- `medicines:view`, `medicines:create`, `medicines:update`, `medicines:delete`
- All reads require the matching permission. Every medicine write additionally
  requires the `SUPER_ADMIN` role; having a write permission alone is not
  sufficient.

### 3.3 Rate policies

- `auth_read`, `auth_write`, `search` --- dedicated search rate policy.

------------------------------------------------------------------------

## 4. Configuration

### 4.1 Feature gating

Medicine is not behind a feature flag; it is mounted unconditionally. It is a
core platform module.

### 4.2 Cursor pagination

List requests without `cursor` use offset pagination and allow the shared
multi-field `sort` syntax. List requests with `cursor`, and all search requests,
use signed keyset pagination and allow exactly one sort field. The cursor
contains one sort-key boundary plus an ID tie-breaker; a multi-field cursor
request returns a field-level 400 validation error. Configure the same
`CURSOR_SIGNING_KEY` for every API replica and restart; cursor key rotation
invalidates outstanding cursors.

Docker Compose intentionally has no default signing key. Generate a unique
secret (for example `openssl rand -hex 32`) and put it in the Compose
environment or `.env` file before starting the stack. Do not reuse the example
value from an old deployment; changing the key invalidates cursors.

------------------------------------------------------------------------

## 5. Data Model Summary

### 5.1 Core entities

- `medicines` --- product catalogue with classification, presentation,
  regulatory, commercial (denormalized MRP/cost), and ops fields.
- `medicine_variants` --- sellable/stockable package identities with SKU,
  barcode, pack size, units per pack/strip.
- `medicine_barcodes` --- barcode records with type (EAN13, EAN8, UPC,
  CODE128, QR, OTHER).
- `medicine_price_history` --- legacy schema only; not exposed by the Medicine
  API because Pricing owns authoritative price books and history.

### 5.2 Key invariants

- SKU unique among non-deleted rows.
- Barcode unique among non-deleted rows when present.
- Variant pack size and units-per-pack must not be mutated after referenced by
  purchase/inventory/sale (semantic change creates new variant).
- MRP and DefaultCost are denormalized copies; pricing and purchase/inventory
  own authoritative values.
- Tenant resolved via brand (brands.organization_id), not medicines table.

------------------------------------------------------------------------

## 6. Operational Procedures

### 6.1 Health checks

- `GET /health` --- general liveness.
- `GET /ready` --- readiness (DB connectivity).

### 6.2 Monitoring

- Medicine CRUD request rates.
- Search/lookup latency.
- `medicine_operations_total` by operation/outcome. Correlate API errors using
the response `meta.request_id`, also included in error logs.
- Barcode uniqueness violations.

### 6.3 Price history

`GET /medicines/:id/price-history` is blocked (returns not implemented) until
an approved Pricing interface exists. Do not expose without pricing adapter.

------------------------------------------------------------------------

## 7. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| 404 on medicine | Cross-tenant or archived | Verify brand org scope; check soft-delete |
| 409 on create | Duplicate SKU or barcode | Use unique values |
| Cursor decode errors | Invalid/tampered cursor | Re-issue query without cursor |
| Cursor sort validation | More than one `sort` field with a cursor | Use one sort field for cursor/list search; omit `cursor` to use multi-field offset sorting |
| The exact repository error from the incident | Usually a cursor request with multiple sort fields; bare list requests cannot reach that code path | Check the complete request URL for `cursor` and `sort`; if both are absent, compare the running container image with the source and rebuild/recreate the API container |
| Search returns empty | Query too short or no matches | Check min query length and data |
| Price history 501 | Pricing adapter not wired | Expected; do not enable without pricing module |

------------------------------------------------------------------------

## 8. Reconciliation

- Medicine count must reconcile with active variants/barcodes.
- Archived medicines should not appear in active lookups.
- Brand organization must match tenant scope on all reads.

------------------------------------------------------------------------

## 9. Release Procedure

1. Apply all current migrations.
2. Run `go build ./...` and `go test ./internal/modules/medicine/...`.
3. Generate and verify `CURSOR_SIGNING_KEY` is configured consistently across
   API replicas and supporting Compose services.
4. Smoke test CRUD, search, lookup, variant, barcode flows.

------------------------------------------------------------------------

## 10. Incident Response

- If catalogue data is corrupted, restore from backup.
- Do not hard-delete medicines referenced by inventory/purchase/sale; use
  archive (soft-delete).
- Variant package changes after operational use require new variant creation.

------------------------------------------------------------------------

## 11. Related Documents

- `docs/adr/MEDICINE_CONTRACT.md` --- architecture and implementation contract.
- `docs/runbook/MASTERDATA.md` --- MasterData operational runbook.
- `docs/runbook/deployment.md` --- deployment procedures.
- `docs/runbook/incident_response.md` --- incident response procedures.
