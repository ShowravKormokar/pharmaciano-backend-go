# Supplier Module Runbook

This runbook describes operations, monitoring, troubleshooting, reconciliation,
and release procedures for the Supplier module
(`backend/internal/modules/supplier`). Read it with
[`SUPPLIER_CONTRACT.md`](../adr/SUPPLIER_CONTRACT.md),
[`PURCHASE.md`](PURCHASE.md), [`LEDGER.md`](LEDGER.md), and
[`deployment.md`](deployment.md).

---

## 1. Module Overview

### 1.1 Purpose

Supplier owns organization-scoped supplier master data: supplier code and name,
contact details, regulatory identifiers, credit terms, and active/archive
status. It is the identity source used by Purchase and Inventory references.

Supplier does **not** own:

- Purchase orders, receipts, invoices, returns, or payments
- Accounts payable, journals, or supplier balances
- Inventory stock, batches, movements, or valuation
- Manufacturer or medicine catalog data

### 1.2 Module Status

Implemented and mounted at `/api/v1/suppliers`. The module provides create,
filtered paginated list, detail, partial update, and archive operations.

Tenant-safe operation requires migration
`000036_supplier_tenant_ownership.up.sql`. The migration is intentionally
destructive to tenant ambiguity: it refuses to run when `suppliers` contains
existing rows.

### 1.3 Ownership

- Supplier owns the `suppliers` table and its supplier identity fields.
- Purchase owns procurement documents and stores supplier references.
- Ledger owns payable balances and opening entries.
- Inventory owns stock and batch evidence.

Do not update supplier balance or purchase data from the Supplier module.

---

## 2. Scope and Boundaries

| Concern | Owning module |
|---|---|
| Supplier identity and commercial terms | Supplier |
| Purchase documents and procurement lifecycle | Purchase |
| Payables, journals, and reconciliations | Ledger |
| Stock, batches, and valuation | Inventory |
| Manufacturer, brand, and medicine catalog | MasterData / Medicine |
| Organization and branch scope | Organization / Middleware |

### Dependency direction

```text
Supplier -> shared context, database, middleware, audit, validator
Purchase -> Supplier (supplier reference validation)
Inventory -> Supplier (supplier reference on batch/receipt records)
Ledger -> Supplier (supplier-party reference)
```

Supplier must not query purchase, inventory, or ledger tables directly and must
not expose balances or purchase history through its HTTP API.

---

## 3. Endpoint and Permission Inventory

All endpoints are mounted below `/api/v1`.

| Method | Path | Permission | Rate policy | Response |
|---|---|---|---|---|
| `POST` | `/api/v1/suppliers` | `suppliers:create` | `auth_write` | `201` |
| `GET` | `/api/v1/suppliers` | `suppliers:view` | `auth_read` | `200` |
| `GET` | `/api/v1/suppliers/:id` | `suppliers:view` | `auth_read` | `200` |
| `PATCH` | `/api/v1/suppliers/:id` | `suppliers:update` | `auth_write` | `200` |
| `DELETE` | `/api/v1/suppliers/:id` | `suppliers:delete` | `auth_write` | `204` |

Mutation middleware includes idempotency and audit. Send `Idempotency-Key` for
supplier writes; if the API requires a request correlation ID, also send
`X-Request-ID`.

### Authorization invariants

- `organization_id` is derived only from the trusted authenticated context.
- Request payloads cannot set or change organization ownership.
- Cross-tenant supplier IDs return `404 Not Found`, not an existence-revealing
  conflict or forbidden response.
- Supplier code is immutable after creation.
- An archived supplier is excluded from normal reads and detail calls.
- A soft delete sets `deleted_at` and `is_active=false`; no normal API path
  physically deletes a supplier.

### List parameters

| Parameter | Type | Behavior |
|---|---|---|
| `q` | string | Case-insensitive supplier-name search, maximum 200 characters |
| `city` | string | Exact city filter, maximum 100 characters |
| `is_active` | boolean | Filter active or inactive supplier state |
| `page` | integer | Page number |
| `limit` | integer | Page size |
| `sort` | string | Allowed: `code`, `name`, `city`, `created_at`, `is_active`; prefix with `-` for descending |

`GET /suppliers` returns a compact list item. It omits contact, address, TIN,
license, and purchase/ledger data.

---

## 4. Requests and Responses

### Create example

```powershell
$headers = @{
  Authorization    = "Bearer $env:ACCESS_TOKEN"
  "Idempotency-Key" = [guid]::NewGuid().ToString()
  "Content-Type"   = "application/json"
}

$body = @{
  code              = "SUP-DHAKA-001"
  name              = "Example Pharma Supplier"
  contact_person    = "Operations Manager"
  phone             = "+8801000000000"
  email             = "supplier@example.com"
  address           = "Example address"
  city              = "Dhaka"
  country           = "Bangladesh"
  drug_license_no   = "DL-123456"
  tin               = "1234567890"
  credit_limit      = 100000
  credit_period_days = 30
  is_active         = $true
} | ConvertTo-Json

Invoke-RestMethod `
  -Method Post `
  -Uri "http://localhost:8080/api/v1/suppliers" `
  -Headers $headers `
  -Body $body
```

The create request must include `code` and `name`. Organization, purchase
balances, and ledger balances are not accepted Supplier fields.

### Partial update example

```powershell
$body = @{
  phone               = "+8801700000000"
  credit_limit        = 150000
  credit_period_days  = 45
  email               = $null
} | ConvertTo-Json

Invoke-RestMethod `
  -Method Patch `
  -Uri "http://localhost:8080/api/v1/suppliers/<supplier-uuid>" `
  -Headers $headers `
  -Body $body
```

PATCH semantics:

- Omitted fields remain unchanged.
- Explicit JSON `null` clears supported nullable string fields.
- `name` may not be blank.
- `credit_limit` must be finite, non-negative, and fit `NUMERIC(15,4)`
  (maximum `99999999999.9999`).
- `credit_period_days` must be non-negative.
- `code` and `organization_id` are not update fields.
- An empty PATCH is treated as a detail read.

### Archive example

```powershell
$headers["Idempotency-Key"] = [guid]::NewGuid().ToString()

Invoke-RestMethod `
  -Method Delete `
  -Uri "http://localhost:8080/api/v1/suppliers/<supplier-uuid>" `
  -Headers $headers
```

Successful archive returns `204 No Content`. The row remains in PostgreSQL for
historical references and the supplier code becomes reusable within the same
organization because unique code enforcement excludes deleted rows.

### Response redaction

Supplier detail and create/update responses mask TIN. For example, a stored TIN
ending in `7890` is returned as `***7890`. TIN is omitted from list items.
Masked TIN is display data only; it is not an identifier lookup mechanism.

---

## 5. Data Model Summary

### 5.1 Core entity

`suppliers` stores:

| Column | Notes |
|---|---|
| `id` | UUID primary key |
| `organization_id` | Tenant owner; added by migration `000036` |
| `code` | Organization-unique among non-deleted rows; immutable |
| `name` | Required supplier name |
| `contact_person`, `phone`, `email` | Optional contact fields |
| `address`, `city`, `country` | Optional address fields |
| `drug_license_no`, `tin` | Regulatory/sensitive identifiers |
| `credit_limit` | Optional commercial limit; non-negative |
| `credit_period_days` | Optional commercial period; non-negative |
| `is_active` | Current active state |
| `created_at`, `updated_at` | Managed timestamps |
| `deleted_at` | Archive timestamp |

### 5.2 Legacy balance columns

The original `000005_master_data.up.sql` supplier table contains
`opening_balance` and `current_balance`. The Supplier module explicitly does
not expose or maintain these fields as financial truth.

Before migrating or retiring legacy values:

1. Export and reconcile non-zero values.
2. Convert approved opening values into Ledger opening entries.
3. Reconcile payables through Ledger.
4. Obtain a signed financial sign-off.
5. Only then plan a separate schema migration to remove or isolate legacy columns.

Do not silently drop, overwrite, or copy these values.

### 5.3 Tenant constraints

Migration `000036` adds:

- `organization_id UUID NOT NULL` with a restricted organization foreign key
- `(organization_id, id)` uniqueness required by composite foreign keys
- Organization-scoped supplier-code uniqueness
- Organization plus active/code and organization plus name indexes
- Non-negative credit limit and credit period constraints
- Composite Purchase and Inventory supplier foreign keys

---

## 6. Configuration

Supplier is a core module and is not feature-gated. It is mounted
unconditionally when the API starts.

Required startup dependencies:

- PostgreSQL with migration `000036` applied
- Configured organization context from authentication and tenant middleware
- RBAC permissions `suppliers:view/create/update/delete`
- Read/write rate-policy configuration

The API process does not run migrations. Apply migrations explicitly before
starting or rolling the Supplier API.

Relevant API configuration includes:

| Key | Purpose |
|---|---|
| `pagination.default_limit` | Default list page size |
| `pagination.max_limit` | Maximum list page size |
| `features.*` | Supplier itself has no feature flag |

---

## 7. Pre-Deployment Migration Procedure

### 7.1 Backup

Take a verified backup and record the migration version before proceeding.

### 7.2 Verify migration readiness

Migration `000036` requires the supplier table to be empty. If it contains any
rows, the migration fails and raises an ownership-mapping exception.

Before adding organization ownership:

1. Export supplier IDs and codes.
2. Identify the intended organization for every supplier.
3. Reconcile duplicate codes across organizations.
4. Reconcile active, archived, and legacy balance states.
5. Reconcile Purchase and Inventory supplier references.
6. Have an authorized operator approve a mapping document.
7. Apply an approved data-mapping migration or one-time reconciliation script
   before enabling migration `000036`.

Do not assign existing suppliers to an arbitrary default organization.

### 7.3 Apply migrations

From `backend/`:

```powershell
go run ./cmd/migrate -direction up
```

For a Docker deployment, use the migration service and inspect it:

```powershell
docker compose -f deployments/docker/docker-compose.yaml run --rm migrate
docker compose -f deployments/docker/docker-compose.yaml logs migrate
```

Do not bypass migration failure or force migration versions without a documented
database incident procedure.

---

## 8. Post-Deployment Verification

### 8.1 Health

```powershell
Invoke-RestMethod "http://localhost:8080/livez"
Invoke-RestMethod "http://localhost:8080/health"
Invoke-RestMethod "http://localhost:8080/readyz"
```

`/livez`, `/healthz`, and `/health` indicate process liveness. `/readyz` includes
dependency readiness and should be used for traffic eligibility.

### 8.2 Migration and ownership checks

```sql
SELECT COUNT(*) AS supplier_rows
FROM suppliers;
```

After migration `000036`, verify the column and constraints:

```sql
SELECT column_name, is_nullable
FROM information_schema.columns
WHERE table_name = 'suppliers'
  AND column_name = 'organization_id';

SELECT conname
FROM pg_constraint
WHERE conrelid = 'suppliers'::regclass
  AND conname IN (
    'uq_suppliers_org_id',
    'suppliers_credit_limit_nonnegative',
    'suppliers_credit_period_nonnegative'
  );
```

Do not rely on the column check alone; verify indexes and the inbound composite
foreign keys in `000036`.

### 8.3 Tenant and data checks

```sql
-- Duplicate active codes within an organization
SELECT organization_id, code, COUNT(*) AS copies
FROM suppliers
WHERE deleted_at IS NULL
GROUP BY organization_id, code
HAVING COUNT(*) > 1;

-- Supplier references that disagree with Purchase organization scope
SELECT p.id AS purchase_id, p.organization_id, p.supplier_id
FROM purchases p
JOIN suppliers s ON s.id = p.supplier_id
WHERE p.organization_id <> s.organization_id;

-- Supplier references that disagree with Inventory organization scope
SELECT b.id AS batch_id, b.organization_id, b.supplier_id
FROM inventory_batches b
JOIN suppliers s ON s.id = b.supplier_id
WHERE b.supplier_id IS NOT NULL
  AND b.organization_id <> s.organization_id;
```

All mismatch result sets must be empty.

### 8.4 API smoke test

Use an authenticated principal with `suppliers:*` permissions:

1. Create a supplier.
2. List it with organization scope.
3. Get it by ID.
4. PATCH a mutable field.
5. Verify TIN masking.
6. Archive it.
7. Confirm it is absent from list/detail.
8. Attempt a detail request for another organization's supplier ID and expect
   `404`.
9. Verify the supplier code is no longer included in normal active-code usage.

---

## 9. Monitoring and Alerts

Monitor Supplier operations through API logs, application metrics, audit records,
and PostgreSQL.

### Suggested alerts

| Signal | Trigger |
|---|---|
| Supplier `5xx` rate | Sustained increase above the API baseline |
| Supplier `409` | Repeated duplicate-code or database-conflict bursts |
| Supplier `404` | Sharp increase may indicate tenant probing or stale IDs |
| Supplier `403` / `401` | Permission, token, or organization-context regression |
| Supplier create/update latency | PostgreSQL or transaction latency regression |
| Archive events | Unexpected volume or activity outside change windows |
| Migration failure | `000036` ownership guard or inbound-FK conflict |

Check:

- Create/list/get/update/archive request rates
- Duplicate-code conflict rate
- Cross-tenant detail misses
- Archive rate and actor
- Audit and idempotency failures
- PostgreSQL unique violations and transaction rollbacks

---

## 10. Troubleshooting

| Symptom | Likely cause | Action |
|---|---|---|
| `403 organization scope is required` | Principal or tenant context missing | Verify login tenant selection and organization middleware |
| `400` on create/update | Blank required field or invalid credit term | Check field limits and finite/non-negative values |
| `409 supplier code` | Code already exists in the organization | Use an organization-unique code or verify deleted code reuse |
| `404 supplier` | Missing, archived, or cross-tenant ID | Verify organization, UUID, and archive state |
| Delete returns `204` but supplier remains | Archive is soft-delete | Check `deleted_at` and `is_active`; this is expected |
| TIN appears masked | Ordinary detail redaction | This is intentional; no full-TIN route is implemented |
| Migration `000036` guard failure | Existing suppliers lack organization mapping | Stop; reconcile ownership before retrying |
| Composite foreign-key failure | Purchase or Inventory row has mismatched organization | Reconcile both the supplier and referencing row |
| Archived supplier used by Purchase | Historical references remain valid | Do not restore or remove history; block new commitments |
| Payable discrepancy | Supplier is not a balance authority | Investigate Ledger journals and payables |
| Slow list query | Missing tenant index or broad search | Check migration indexes and list filters |

### Common diagnostic queries

```sql
SELECT id, code, name, organization_id, is_active, deleted_at
FROM suppliers
WHERE code = 'SUP-DHAKA-001';

SELECT id, organization_id, supplier_id
FROM purchases
WHERE supplier_id = '<supplier-uuid>';

SELECT id, organization_id, supplier_id
FROM inventory_batches
WHERE supplier_id = '<supplier-uuid>';
```

For security incidents, capture audit and API log references before running
corrective writes.

---

## 11. Reconciliation

Run reconciliation after migrations and before financial close:

1. Supplier codes are unique within each organization among non-deleted rows.
2. Every active supplier has a non-null organization.
3. Every Purchase supplier reference matches the Purchase organization.
4. Every Inventory supplier reference is null or matches the Inventory
   organization.
5. Archived suppliers remain retrievable for historical rows but are excluded
   from normal list/detail operations.
6. Legacy `opening_balance` and `current_balance` values are reconciled in Ledger
   and are never changed by Supplier API calls.
7. TIN values are stored internally and masked in ordinary API responses.

Do not use Supplier row counts or credit terms as payable-balance evidence.

---

## 12. Release Procedure

1. Back up PostgreSQL and record the current migration version.
2. Confirm migration `000036` data mapping is approved if existing suppliers
   exist.
3. Apply migrations before rolling API replicas.
4. Run formatting and targeted tests:

   ```powershell
   cd backend
   gofmt -w .
   go test ./internal/modules/supplier/...
   go vet ./...
   make oapi-all
   ```

5. Verify OpenAPI supplier paths match mounted routes.
6. Deploy API and worker images.
7. Verify `/livez`, `/health`, `/readyz`, RBAC, and database pools.
8. Smoke test create/list/get/PATCH/archive and TIN masking.
9. Verify cross-tenant IDs return `404`.
10. Verify Purchase and Inventory composite references contain no mismatch.
11. Confirm no Supplier write updates legacy balance or purchase/ledger data.
12. Monitor `5xx`, conflicts, audit failures, and latency after rollout.

---

## 13. Incident Response

- Stop new Supplier mutations if schema or tenant scope is suspect.
- Take a database backup before corrective writes.
- Restore from backup only when approved under the incident runbook.
- Never physically delete a supplier referenced by Purchase or Inventory.
- Archive instead of deleting a supplier that should no longer be selected.
- For payable or payment discrepancies, investigate Ledger and Purchase records;
  do not edit Supplier balance fields.
- Preserve audit and idempotency records for every Supplier mutation.
- Follow [`incident_response.md`](incident_response.md) for escalation and
  rollback.

---

## 14. Related Documents

- [`SUPPLIER_CONTRACT.md`](../adr/SUPPLIER_CONTRACT.md)
- [`PURCHASE.md`](PURCHASE.md)
- [`LEDGER.md`](LEDGER.md)
- [`INVENTORY.md`](INVENTORY.md)
- [`deployment.md`](deployment.md)
- [`incident_response.md`](incident_response.md)
- [`db_backup_restore.md`](db_backup_restore.md)
