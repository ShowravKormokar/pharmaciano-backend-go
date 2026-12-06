# AI Module Contract — Pharmaciano:ERP

**File:** `AI_CONTRACT.md`  
**Module:** `internal/modules/ai`  
**Status:** Architecture and implementation contract  
**Architecture baseline:** `answer_in_markdown.md` (Astra)  
**Primary purpose:** Reproducible, secure, cost-controlled decision support for pharmacy operations

---

## 1. Executive Summary

The AI module provides validated decision support for:

- Demand forecasting by medicine, branch, warehouse and forecast horizon.
- Restock/reorder suggestions based on forecast demand and authoritative inventory/purchase facts.
- Expiry-risk and sell-through analysis using batch-level inventory facts.
- Business summaries and product-mix recommendations from authorized Analytics datasets.
- Later, constrained natural-language analytics over an allow-listed semantic query layer.

AI is **not** an operational system of record. It must never directly:

- Increase, decrease, reserve, transfer, adjust or consume stock.
- Create, approve, receive, cancel or modify a Purchase Order.
- Create a Sale, payment, refund, journal entry or ledger posting.
- Change batch expiry, cost layers, stock balances or movement history.
- Bypass existing approval, credit, pricing, dispensing or RBAC rules.
- Execute arbitrary SQL, shell commands, tools or model-generated API calls.

An AI result is a versioned proposal backed by a reproducible feature snapshot. A human may use the proposal to initiate an ordinary Purchase workflow. Purchase, Inventory and Ledger retain complete ownership of their own validation and state transitions.

### 1.1 Non-negotiable invariants

1. PostgreSQL is authoritative for AI runs, forecasts, recommendations, reviews and budget accounting.
2. Redis is optional acceleration/queue/cache infrastructure, never the only durable record.
3. Analytics is the primary source for approved aggregate time-series features.
4. Inventory owns stock balances, movements, batches, reservations and valuation facts.
5. Purchase owns purchase orders, supplier lead times, outstanding quantities and receipt lifecycle.
6. Ledger owns posted financial facts. AI must not infer official profit or account balances from dashboard approximations.
7. Every forecast records dataset cutoff, feature schema/version, model version, scope, parameters and input checksum.
8. Provider execution occurs outside database transactions.
9. Every billed or expensive request has durable idempotency and budget reservation.
10. Model output is untrusted input until schema, bounds, scope and business validation succeed.
11. A stale worker cannot overwrite a newer run result.
12. AI outage or latency must never block POS checkout, purchase receipt, inventory adjustment or ledger posting.
13. No customer PII, prescription details or unnecessary employee-level records are sent to an external provider.
14. Recommendation acceptance is a review decision, not an executable command.
15. A forecast is not a guarantee. Confidence and limitations must be represented honestly.

---

## 2. Architecture Alignment

### 2.1 Astra module definition

| Concern | Contract |
|---|---|
| Purpose | Validated decision support for demand, reorder, expiry risk, anomalies and constrained natural-language analytics |
| Ownership | Organization-owned runs and recommendations; branch/warehouse dimensions come from authorized datasets |
| Depends on | Analytics datasets, Settings, Audit, shared auth/RBAC, workers and observability |
| Used by | Authorized managers/planners; Purchase UI only through explicit human action |
| Database ownership | AI-owned run/output/recommendation/review/budget records |
| External dependency | Optional approved AI/ML provider |
| Module structure | Features, models/providers, validation, reviews, jobs |
| Redis | Optional queue/cache/circuit-breaker acceleration |
| Source-of-truth rule | AI owns its output and provenance, never operational source facts |

### 2.2 Dependency classification

| Dependency | Type | Rule |
|---|---|---|
| Analytics → AI | Hard data contract | AI consumes versioned, authorized aggregate datasets |
| Inventory → Analytics → AI | Data lineage | Stock/batch facts are exposed through Analytics-approved features |
| Purchase → Analytics → AI | Data lineage | Open orders, lead time and receipts are sourced through approved read contracts |
| Settings → AI | Policy/configuration | Forecast horizons, model allow-list, budget and thresholds |
| Audit → AI | Mandatory evidence | Sensitive requests, reviews, budget changes and privileged actions are auditable |
| AI → Purchase | No direct mutation dependency | UI may prefill a draft; Purchase revalidates every field |
| AI → Inventory | Read-only feature dependency | No stock write interface is exposed to AI |
| AI → Ledger | Read-only, restricted | Financial facts only through approved Analytics/read contracts |
| Notification → AI | Soft event | Forecast-ready/failed notifications are downstream |
| Report → AI | Optional read dependency | Forecast history/quality reports may read AI-owned records |

### 2.3 Dependency direction

```mermaid
flowchart TD
    Auth["Auth / Tenant / RBAC / Rate Limit"] --> API["AI API"]
    Settings["Settings + AI Policy"] --> Service["AI Application Service"]
    Audit["Audit Append Port"] --> Service
    Analytics["Versioned Analytics Datasets"] --> Features["Feature Builder"]
    Inventory["Inventory Facts"] --> Analytics
    Purchase["Purchase Facts"] --> Analytics
    Ledger["Posted Ledger Facts"] --> Analytics
    API --> Service
    Service --> Features
    Features --> Snapshot["Immutable Feature Snapshot"]
    Snapshot --> Worker["AI Worker"]
    Worker --> Provider["Approved Model / Statistical Provider"]
    Provider --> Validator["Output Validator"]
    Validator --> DB[("PostgreSQL AI Records")]
    DB --> Outbox["Transactional Outbox"]
    Outbox --> Notification["Notification"]
    UI["Human Review UI"] --> Review["Review Service"]
    Review --> PurchaseUI["Normal Purchase Draft UI"]
    PurchaseUI --> Purchase
```

The diagram does not authorize direct cross-module table access. Use existing typed read ports and Analytics dataset contracts.

---

## 3. Scope and Capabilities

### 3.1 Initial release (required)

1. Demand forecast.
2. Restock recommendation.
3. Business summary/product-mix forecast where supported by validated Analytics metrics.
4. Forecast history and detail.
5. Durable asynchronous job lifecycle.
6. Provider/model policy, validation and provenance.
7. Cost budgets and rate/circuit controls.
8. Audit and operational observability.
9. Human review for recommendations.

### 3.2 Later capabilities (not prerequisites for first release)

- Expiry-risk prediction at batch level.
- Forecast backtesting and drift evaluation.
- Model comparison/champion-challenger.
- Natural-language analytics using a strict semantic query compiler.
- Organization-configurable model policy, if product governance permits.
- Additional statistical/ML providers.

Do not add an LLM merely because an endpoint is named AI. Use deterministic SQL aggregation and statistical baselines when they produce more reliable, explainable results.

### 3.3 Explicit exclusions

- Autonomous procurement or auto-purchase.
- Automatic stock adjustment or batch disposal.
- Automated accounting decisions.
- Clinical diagnosis, prescribing or dosage advice.
- Unrestricted chat over all ERP data.
- Raw SQL generation/execution from model output.
- External provider access to customer identities, prescription content or full transaction records.
- Model training on tenant data without a separate explicit governance, consent and privacy design.

---

## 4. Domain Model

The supplied `AIForecast` struct is useful as a compatibility starting point, but it combines request, execution, result, cost and cache state in one row. A production design should separate the durable run lifecycle from dimension-level forecast outputs and recommendations.

Do not blindly replace existing schema. First inspect current migrations, model conventions, `BaseModel`, `JSONMap`, UUID handling and repository/service patterns. If compatibility requires retaining `ai_forecasts`, evolve it through additive migrations and explicit mapping.

### 4.1 Core entities

| Entity | Responsibility | Mutability |
|---|---|---|
| Model Definition | Approved model/provider/capability/version metadata | Versioned; changes audited |
| Feature Snapshot | Exact aggregate input data and lineage used by a run | Immutable |
| AI Run | Request, lifecycle, model, scope, cost and failure evidence | Controlled state transitions |
| Forecast Output | Predicted values and calibrated intervals per dimension/date | Immutable after success |
| Recommendation | Proposed reorder/product-mix action and rationale | Controlled review status |
| Review Decision | Human accept/reject/defer decision and reason | Append-only |
| Budget Usage | Reserved/spent cost per organization and period | Atomic accounting |
| Provider Attempt | Individual provider call, latency, retry and response metadata | Append-only/retained safely |
| Evaluation Run | Backtest, accuracy, bias and drift metrics | Immutable result |
| NL Analytics Request | Future allow-listed semantic query and provenance | Redacted, bounded |

### 4.2 Suggested persistence model

The exact schema must be reconciled with the existing migration sequence and naming conventions.

#### `ai_model_definitions`

Suggested fields:

- `id`
- `code`
- `version`
- `capability` (`demand`, `restock`, `business_summary`, `product_mix`, later `expiry_risk`)
- `provider_key` (logical identifier, never a secret)
- `model_name`
- `input_schema_version`
- `output_schema_version`
- `feature_schema_version`
- `is_enabled`
- `policy_json`
- `created_at`, `updated_at`

Constraints:

- Unique `(code, version)`.
- Capability and schema versions are non-empty.
- Disabled/deprecated model cannot receive new runs.
- Provider credentials are stored in secret management/environment, never this table.

#### `ai_feature_snapshots`

Suggested fields:

- `id`
- `organization_id`
- `scope_type`
- `scope_id` (nullable only for organization scope)
- `dataset_name`
- `dataset_version`
- `feature_schema_version`
- `data_cutoff_at`
- `period_from`, `period_to`
- `horizon_days`
- `source_watermarks` JSON
- `feature_payload` JSONB or private artifact reference
- `input_checksum`
- `row_count`
- `created_at`
- optional `expires_at` for retention policy

Constraints:

- Immutable after creation.
- Unique deduplication key may include `(organization_id, input_checksum, feature_schema_version)`.
- Never store raw PII in the feature payload.
- Large payloads should use private object storage with checksum and access controls; PostgreSQL retains metadata.

#### `ai_runs`

Suggested fields:

- `id`
- `organization_id`
- `requested_by`
- `requested_scope_type`
- `requested_scope_id`
- `effective_scope_snapshot` JSONB
- `forecast_type`
- `period_from`, `period_to`
- `horizon_days`
- `request_payload` JSONB (validated, normalized, redacted)
- `feature_snapshot_id`
- `model_definition_id`
- `model_name`, `model_version`, `provider_key`
- `prompt_template_version` (only if prompt-based)
- `status`
- `operation_id`
- `idempotency_key_hash`
- `request_fingerprint`
- `attempt_count`
- `lease_owner`
- `lease_generation`
- `lease_expires_at`
- `queued_at`, `started_at`, `finished_at`
- `estimated_cost`
- `actual_cost`
- `tokens_input`, `tokens_output`
- `error_code`, `error_message_safe`
- `created_at`, `updated_at`

Constraints/indexes:

- Unique `(organization_id, operation_id)`.
- Unique idempotency scope/key fingerprint according to existing idempotency contract.
- Index `(organization_id, created_at DESC, id DESC)`.
- Index `(organization_id, status, queued_at)`.
- Index `(organization_id, requested_scope_type, requested_scope_id, forecast_type)`.
- `attempt_count >= 0`; costs nonnegative.
- Error text must not contain provider secrets, raw prompts with sensitive data or stack traces.

#### `ai_forecasts`

Forecast output rows, not run control:

- `id`
- `organization_id`
- `run_id`
- `branch_id`
- `warehouse_id` (nullable only where capability permits)
- `medicine_id` or stable medicine/variant reference
- `forecast_date`
- `predicted_units`
- `lower_bound`, `upper_bound`
- `confidence_level` (if statistically calibrated)
- `confidence_method`
- `unit_code`
- `predicted_revenue` only when valid pricing and currency semantics are available
- `currency_code`
- `created_at`

Constraints:

- Unique `(run_id, branch_id, warehouse_id, medicine_id, forecast_date)` with correct nullable-dimension handling.
- `predicted_units >= 0` unless a specific model contract explicitly represents signed change.
- `lower_bound >= 0`, `upper_bound >= lower_bound`.
- All values finite; reject NaN and infinities.
- Revenue is not inferred from units without a versioned price basis and currency.

#### `ai_recommendations`

Suggested fields:

- `id`, `organization_id`, `run_id`
- `kind` (`reorder`, `expiry_risk`, `product_mix`, `anomaly_review`)
- `branch_id`, `warehouse_id`, `medicine_id` as applicable
- `proposed_quantity`
- `unit_code`
- `rationale_code`
- `rationale_text` (bounded, sanitized)
- `confidence_class`
- `evidence` JSONB (bounded, typed, no secrets)
- `expires_at`
- `status` (`pending_review`, `accepted`, `rejected`, `deferred`, `expired`, `superseded`)
- `created_at`, `updated_at`

A recommendation must not contain executable SQL, arbitrary URLs, shell commands, direct mutation payloads or tool instructions.

#### `ai_review_decisions`

- `id`
- `organization_id`
- `recommendation_id`
- `reviewer_id`
- `decision`
- `reason`
- `recommendation_version`
- `created_at`

Append-only. A changed decision creates a new review event or follows an explicitly designed review state machine; do not silently overwrite historical evidence.

#### `ai_budget_usage`

- `organization_id`
- `budget_period` (UTC date/month or policy-defined period)
- `limit_cost`
- `reserved_cost`
- `spent_cost`
- `version`
- `updated_at`

Primary key `(organization_id, budget_period)`. All amounts nonnegative. Reservations and settlement must be atomic and idempotent.

#### `ai_provider_attempts`

- `id`, `organization_id`, `run_id`
- `attempt_number`
- `provider_key`, `model_name`
- `request_hash`
- `started_at`, `finished_at`
- `latency_ms`
- `input_tokens`, `output_tokens`
- `estimated_cost`, `actual_cost`
- `outcome`, `provider_error_class`
- `retryable`
- `created_at`

Never store API keys, authorization headers or unrestricted raw provider request/response bodies.

### 4.3 Mapping the supplied `AIForecast`

| Supplied field | Contract interpretation |
|---|---|
| `OrganizationID` | Required tenant owner |
| `BranchID` | Requested/effective branch dimension; not authorization by itself |
| `MedicineID` | Optional medicine dimension; must be validated against authorized dataset |
| `ForecastType` | Capability/operation enum, not arbitrary string |
| `Scope` | Explicit enum (`org`, `branch`, `medicine`, and optionally warehouse only after contract update) |
| `PeriodFrom`, `PeriodTo` | Historical feature window; inclusive/exclusive semantics must be documented |
| `HorizonDays` | Forecast horizon validated by capability/model policy |
| `RequestPayload` | Normalized request, not untrusted raw JSON |
| `ResponsePayload` | Validated output/provenance only; avoid storing raw provider response |
| `PredictedUnits` | Summary field only; dimension-level outputs belong in forecast rows |
| `PredictedRevenue` | Optional; requires price/currency basis |
| `Confidence` | Only calibrated confidence with documented method |
| `ModelName` | Model identity; also record model version/provider |
| `TokensUsed` | Prefer separate input/output token counts |
| `CostUSD` | Cost accounting; use decimal/numeric representation, not binary float for money |
| `RequestedBy` | Authenticated actor |
| `ExpiresAt` | Result cache freshness/retention hint, not deletion of audit/provenance |
| `Status` | Durable lifecycle state |
| `ErrorMessage` | Safe public error summary; detailed class/correlation in logs |

**Important:** `float64` is unsuitable for financial cost persistence. Use PostgreSQL `NUMERIC` and the repository's established decimal type. Forecast quantities may be numeric/decimal depending on medicine unit rules; do not silently round fractional units if the product supports fractional dispensing.

---

## 5. Forecast Lifecycle and State Machine

### 5.1 Run states

Recommended states:

- `queued`
- `preparing_features`
- `running`
- `validating`
- `succeeded`
- `succeeded_with_fallback`
- `failed`
- `cancel_requested`
- `cancelled`
- `expired`

Only valid transitions are permitted.

```mermaid
stateDiagram-v2
    [*] --> queued
    queued --> preparing_features
    preparing_features --> running
    running --> validating
    validating --> succeeded
    validating --> succeeded_with_fallback
    queued --> failed
    preparing_features --> failed
    running --> failed
    validating --> failed
    queued --> cancel_requested
    preparing_features --> cancel_requested
    running --> cancel_requested
    cancel_requested --> cancelled
    succeeded --> expired
    succeeded_with_fallback --> expired
```

Terminal states: `succeeded`, `succeeded_with_fallback`, `failed`, `cancelled`, `expired`. A terminal run is not reopened. A new attempt requiring changed inputs creates a new run.

### 5.2 Synchronous request vs asynchronous execution

The HTTP request should validate, authorize, deduplicate, reserve budget and create/return a durable run. It should not hold an HTTP connection open while a third-party model is running.

Typical behavior:

1. Validate and authorize.
2. Resolve current effective scope.
3. Normalize the request.
4. Compute request fingerprint.
5. Check idempotency and compatible fresh cache.
6. Reserve budget atomically if a provider call may be needed.
7. Persist run and durable job/outbox record.
8. Return `202 Accepted` with run ID and status URL.
9. Worker prepares features and executes.
10. Client polls status or receives a realtime hint.
11. Client fetches validated result.

A fast deterministic cache hit may return `200 OK` with an existing completed run, provided authorization and cache compatibility are revalidated.

### 5.3 No false "instant" guarantee

- A cache hit can be near-instant.
- A deterministic local baseline may complete quickly.
- A provider-backed run is asynchronous and latency varies.
- UI should show `queued`, `preparing`, `running`, `validating`, `completed` and safe failure states.
- Never claim a forecast is complete merely because a queue enqueue succeeded.

---

## 6. API Contract

The provided API list is the baseline. Keep existing route naming if already frozen in OpenAPI; any endpoint addition must be reflected in the contract-first OpenAPI 3.1 source.

### 6.1 Existing endpoints

| Method & path | Rate policy | Permission | Purpose |
|---|---|---|---|
| `POST /api/v1/ai/forecast/demand` | `rate_ai` | `ai:forecast` | Demand prediction |
| `POST /api/v1/ai/forecast/restock` | `rate_ai` | `ai:forecast` | Reorder suggestions |
| `POST /api/v1/ai/forecast/business` | `rate_ai` | `ai:forecast` | Business summary |
| `POST /api/v1/ai/forecast/product-mix` | `rate_ai` | `ai:forecast` | Product/category mix suggestions |
| `GET /api/v1/ai/forecasts` | `rate_auth_read` | `ai:view` | Scoped history |
| `GET /api/v1/ai/forecasts/{id}` | `rate_auth_read` | `ai:view` | Detail, provenance and actual-vs-predicted when available |

The earlier Astra module contract also identifies recommendation review, constrained NL analytics and budget configuration as future/extended operations. Do not silently expose them until permissions, DTOs and OpenAPI are approved.

### 6.2 Recommended lifecycle endpoints

Add only if the current API contract has no equivalent:

| Method & path | Permission | Purpose |
|---|---|---|
| `GET /api/v1/ai/runs/{run_id}` | `ai:view` | Run status and safe progress |
| `POST /api/v1/ai/runs/{run_id}/cancel` | `ai:forecast` or owner-scoped cancel permission | Request cancellation |
| `GET /api/v1/ai/runs/{run_id}/result` | `ai:view` | Validated result |
| `POST /api/v1/ai/recommendations/{id}/reviews` | `ai:review` | Record human decision |
| `GET /api/v1/ai/recommendations` | `ai:view` | List scoped recommendations |
| `GET /api/v1/ai/budget` | `ai:budget-view` | Read effective budget |
| `PUT /api/v1/ai/budget` | `ai:manage-budget` | Update approved budget policy |

### 6.3 Request DTO principles

Demand request example:

```json
{
  "from": "2026-09-01",
  "to": "2026-11-30",
  "horizon_days": 30,
  "scope": "branch",
  "branch_id": "uuid",
  "medicine_id": null
}
```

Rules:

- `from` and `to` must be valid dates in the agreed business timezone semantics.
- Historical window must satisfy capability minimum (at least 30 complete days per the supplied API; 90 days is a reasonable default only when data exists).
- `horizon_days` must be in an explicit allow-list, e.g. 7/14/30/60/90, subject to model validation.
- Reject future historical cutoff dates.
- Reject `from >= to`.
- Limit maximum historical window and output cardinality.
- Validate branch and medicine IDs through tenant-scoped typed read ports.
- Do not treat omitted branch ID as permission for organization-wide access.
- Effective scope is derived from Principal + permissions + requested scope.
- Reject unknown JSON fields where project DTO conventions support strict decoding.
- Bound request body size and nested JSON depth.

Restock request should accept only necessary scope/horizon controls. It must not accept a client-supplied authoritative on-hand quantity, purchase lead time, batch cost or supplier balance. Those are server-derived from approved source datasets.

### 6.4 Response contract

For a newly queued run:

```json
{
  "run_id": "uuid",
  "status": "queued",
  "forecast_type": "demand",
  "created_at": "2026-12-06T00:00:00Z",
  "status_url": "/api/v1/ai/runs/uuid"
}
```

A completed result should include:

- Run ID and status.
- Forecast type and normalized scope.
- Period and horizon.
- Model/provider/version and feature schema version.
- Data cutoff and source freshness.
- Forecast output rows or paginated result reference.
- Prediction interval/confidence method.
- Warnings and limitations.
- Cost/token metadata only when caller has permission to see operational usage.
- `generated_at`, `expires_at` and result freshness.

Never return raw prompt, internal chain-of-thought, provider credentials, hidden system prompts or private feature payloads.

### 6.5 Error semantics

Use the project's centralized error envelope and error catalog. Suggested semantic categories:

- `AI_INSUFFICIENT_HISTORY`
- `AI_SCOPE_NOT_AUTHORIZED`
- `AI_BUDGET_EXCEEDED`
- `AI_PROVIDER_UNAVAILABLE`
- `AI_CIRCUIT_OPEN`
- `AI_MODEL_DISABLED`
- `AI_OUTPUT_INVALID`
- `AI_RUN_NOT_FOUND`
- `AI_RUN_NOT_CANCELLABLE`
- `AI_DATASET_STALE`
- `AI_IDEMPOTENCY_CONFLICT`

Do not reveal whether a foreign tenant's run ID exists. Return the project's not-found/forbidden behavior consistently to prevent enumeration.

---

## 7. Authentication, Authorization and Scope Security

### 7.1 Middleware order

Use the existing versioned router and middleware chain. Do not create a parallel authentication or RBAC implementation.

Expected logical order:

1. Request ID / recovery / security headers as currently standardized.
2. Authentication and session validation.
3. Principal construction.
4. Tenant and effective organization resolution.
5. Effective branch resolution.
6. Existing RBAC permission resolution/enforcement.
7. AI-specific rate limit and concurrency guard.
8. Idempotency middleware for billed POST operations.
9. Request DTO validation.
10. Handler → application service → repository/provider ports.

Actual order must follow the repository's established middleware contract. Do not duplicate checks in a way that produces inconsistent tenant context.

### 7.2 Permissions

The provided routes use:

- `ai:forecast`
- `ai:view`

Recommended additional permissions, only after aligning with the current permission catalog:

- `ai:review`
- `ai:budget-view`
- `ai:manage-budget`
- `ai:models-manage`
- `ai:evaluate`

Do not invent or hardcode permission constants before inspecting the existing RBAC seed/catalog and Casbin policy conventions.

### 7.3 Role policy

The supplied API states `SUPER_ADMIN only` via `super_admin` middleware. Preserve that restriction for the initial release unless the product owner explicitly changes it.

Important distinctions:

- A role name is not a substitute for permission enforcement.
- `SUPER_ADMIN` must still be constrained to the authenticated organization/tenant context unless the platform explicitly supports cross-tenant platform administration.
- Do not let an organization administrator infer global access from the role label.
- Recommendation review may later be granted to authorized managers through explicit permission and branch scope.
- Budget/model configuration must be separate from forecast execution permission.

### 7.4 Scope derivation

A request's `branch_id` is a requested filter, not proof of access.

The service must:

1. Read the authenticated Principal.
2. Resolve organization and effective branch using existing context.
3. Verify requested scope against effective permissions.
4. Validate all referenced IDs in the same tenant.
5. Build an immutable effective-scope snapshot.
6. Pass that scope to Analytics dataset reads.
7. Persist the effective scope with the run.
8. Reauthorize when reading run/results/recommendations.

A user must not widen access by omitting `branch_id`, supplying another organization ID, changing a UUID or replaying a cached run ID.

### 7.5 Revocation and reauthorization

- Reauthorize every history/detail/result/review request.
- Reauthorize scheduled/background execution if scheduling is later added.
- If access is revoked while a run is queued, worker should verify current scope policy before extracting sensitive data and before publishing result.
- A result generated under a broader scope must not be returned to a narrower user.
- Keep immutable original scope for audit, but intersect result access with current authorization.
- If the requester's access is revoked, the run may continue only under an explicitly approved system-owned execution policy; otherwise cancel/fail safely.

---

## 8. Feature Engineering and Data Lineage

### 8.1 Analytics is the input boundary

AI should not build ad hoc queries against every transactional module. Analytics owns versioned, tested, tenant-scoped datasets. AI consumes typed dataset contracts.

Potential datasets:

- `medicine_daily_sales`
- `branch_daily_demand`
- `inventory_position`
- `inventory_batch_expiry`
- `purchase_open_orders`
- `supplier_lead_time`
- `posted_revenue_daily` (only for approved business summary)
- `category_sales_mix`

Dataset names and schemas must be verified against the actual Analytics module. These names are conceptual until confirmed.

### 8.2 Inventory facts required for restock

For each medicine × branch × warehouse (where warehouse dimension is supported):

- Current sellable on-hand quantity.
- Reserved/allocated quantity.
- Quarantined, damaged, expired and blocked quantities excluded from sellable stock.
- Available-to-promise quantity under Inventory's definition.
- Batch expiry distribution.
- Open inbound purchase quantities, with expected receipt dates.
- Stock in transit only where the transfer lifecycle makes it available at the target date.
- Safety stock policy.
- Reorder point/minimum/maximum settings.
- Unit conversion and base unit.
- Supplier lead-time statistics and uncertainty.
- Recent stockout intervals and availability censoring.

**Never calculate available stock as a naive sum of all batch quantities.** Inventory's authoritative availability rules decide which stock is sellable and allocatable.

### 8.3 Demand history

Sales history must be adjusted for:

- Returns and cancellations.
- Voids/refunds according to Analytics' signed/adjusted demand definition.
- Stockout periods (observed sales during stockout are censored demand).
- Promotions and price changes where available.
- Weekday/seasonality.
- Branch opening days and operating hours.
- Product launches/discontinuations.
- Medicine substitutions only when the product equivalence contract explicitly supports them.
- Data gaps and late-arriving events.

Do not treat zero sales as zero demand when stock was unavailable. Mark censored periods and either use a documented correction method or lower the forecast quality.

### 8.4 Snapshot reproducibility

Every run stores:

- Dataset ID/name and version.
- Dataset refresh/watermark.
- Feature schema version.
- Data cutoff timestamp.
- Historical period and horizon.
- Scope dimensions.
- Normalized parameter set.
- Input checksum.
- Feature-generation code/version where available.

A rerun with changed source data, model, feature schema, parameters or scope must produce a new run or a distinct cache key. Never overwrite an old forecast and claim it is reproducible.

### 8.5 Snapshot storage

- Small aggregate feature vectors may be stored in PostgreSQL JSONB if size is bounded.
- Large feature matrices should be stored as private immutable artifacts.
- Record checksum, object version, encryption metadata and retention.
- Never place public object URLs in run records.
- Do not store raw customer or prescription details in snapshots.
- Use deterministic serialization before hashing; key order and numeric representation must be stable.

---

## 9. Forecast and Recommendation Semantics

### 9.1 Demand forecast

Output should be dimensioned by:

- Organization.
- Branch.
- Warehouse if supported.
- Medicine/variant.
- Forecast date or forecast bucket.
- Base unit.
- Predicted units.
- Lower/upper prediction interval.
- Model/version and confidence method.

A single `PredictedUnits` value in the supplied struct may represent a summary only; it is insufficient for a multi-medicine, multi-day organization forecast.

### 9.2 Restock calculation

Restock should combine forecast with actual supply position. A simple transparent baseline:

```text
LeadTimeDemand = ForecastDemand over supplier lead-time window

SafetyStock = policy/statistical buffer

TargetStock = LeadTimeDemand + SafetyStock

InventoryPosition =
    SellableOnHand
  + ConfirmedInboundBeforeNeedDate
  - ReservedDemand
  - OtherCommittedDemand

SuggestedOrderQty = max(0, TargetStock - InventoryPosition)
```

Then apply:

- Minimum order quantity.
- Pack size and purchase unit conversion.
- Supplier constraints.
- Maximum stock policy.
- Shelf-life/expiry constraints.
- Existing open purchase orders.
- Expected delivery date.
- Warehouse-specific storage rules.
- Current medicine active/discontinued status.

Round only using the medicine's configured purchase unit conversion and pack rules. Do not round blindly to an integer if fractional quantities are valid.

This is a proposal only. The normal Purchase service validates supplier, price, approvals, quantities, tax, warehouse and all other business rules again.

### 9.3 Expiry risk

For each batch:

- Expiry date and remaining shelf life.
- Sellable quantity and quality/status.
- Recent and forecast demand for that medicine at that branch.
- Transfer eligibility between branches.
- FEFO allocation rules.
- Regulatory minimum shelf-life policy.
- Expected sell-through before expiry.

AI may flag risk and suggest review/transfer planning. It must not automatically transfer, discount, write off or dispose of stock.

### 9.4 Business summary/product mix

- Use approved Analytics metrics and metric definitions.
- Financial values must originate from posted Ledger facts through Analytics.
- Keep revenue, gross margin, cash and profit semantics distinct.
- Do not calculate official profit by subtracting approximate costs from sales charts.
- Product-mix suggestions must include period, scope, supporting metric and limitations.
- Do not present correlation as causation.

### 9.5 Confidence and uncertainty

Do not let an LLM invent a confidence percentage.

- Statistical models may provide prediction intervals with a documented calibration method.
- If calibration is unavailable, return a quality class such as `high`, `medium`, `low`, `insufficient_data` only when the class is based on defined criteria.
- Record the confidence method and evaluation window.
- Show forecast interval and quality warnings in the UI.
- Never label an uncalibrated model's self-reported confidence as statistical confidence.

### 9.6 Insufficient data

Minimum history is 30 days per the supplied API, but 30 days does not guarantee adequate seasonal signal.

Possible outcomes:

- `insufficient_history`
- `sparse_data`
- `stockout_censored`
- `new_product`
- `unstable_history`

A documented baseline fallback may be used only when approved for that capability. Mark fallback output clearly and never silently return a degraded forecast as a normal model result.

---

## 10. Model and Provider Architecture

### 10.1 Provider abstraction

Define a narrow internal port, adapted to actual project conventions:

```go
type ForecastProvider interface {
    Forecast(ctx context.Context, input ForecastInput) (ForecastOutput, ProviderUsage, error)
}
```

This is a conceptual contract, not an instruction to introduce a new interface if an equivalent provider abstraction already exists.

Provider adapters must:

- Have explicit timeout.
- Accept only typed, bounded inputs.
- Use approved model IDs from configuration/policy.
- Return typed output and usage metadata.
- Classify retryable vs permanent errors.
- Redact sensitive provider error content.
- Never log credentials or raw sensitive prompts.
- Support context cancellation.
- Avoid provider-specific types leaking into domain/service layers.

### 10.2 Model selection

Model policy should consider:

- Capability.
- Feature schema compatibility.
- Input/output schema versions.
- Organization policy.
- Availability and circuit state.
- Cost limits.
- Quality/backtest threshold.
- Provider region/data-processing constraints.

Do not silently switch to a different model with different semantics. A fallback model is explicitly configured and recorded in the run provenance.

### 10.3 Statistical baseline first

Prefer a deterministic baseline for initial demand/restock:

- Seasonal naive baseline where enough history exists.
- Moving average / weighted moving average.
- Exponential smoothing.
- Day-of-week seasonal profile.
- Intermittent-demand method for sparse medicines where validated.

A third-party LLM may explain a result or summarize approved aggregate metrics, but should not be trusted as the sole numerical forecasting engine unless evaluation demonstrates adequate accuracy.

### 10.4 Prompt construction (if an LLM is used)

- Build prompts from typed server-owned templates.
- Treat all data labels, medicine names and external text as untrusted data.
- Delimit data clearly; do not let data values become instructions.
- No customer identities, phone numbers, addresses, prescription notes or employee PII.
- No secrets, credentials, internal URLs or unrestricted system details.
- Use strict output schema / structured response mode when available.
- Bound prompt length and output token count.
- Version templates and hash normalized prompt inputs.
- Do not expose hidden system prompts or internal reasoning to clients.
- Request concise, evidence-based explanations, not chain-of-thought.

### 10.5 Output validation pipeline

Provider output is untrusted. Validate in this order:

1. Transport/response size limit.
2. JSON/structured decoding.
3. Schema version.
4. Required fields and enum allow-lists.
5. Finite numeric values.
6. Nonnegative quantities and valid intervals.
7. Valid date range/horizon.
8. Valid tenant and dimension references.
9. Unit and currency consistency.
10. Business-rule constraints.
11. Recommendation safety rules.
12. Persist only validated normalized result.

Reject malformed or out-of-scope output. Do not attempt permissive "repair" of material business values.

---

## 11. Idempotency, Caching and Duplicate Prevention

### 11.1 Idempotency for POST requests

All expensive/billed forecast requests require idempotency according to the existing platform idempotency contract.

Fingerprint should include:

- Organization ID.
- Authenticated actor or approved idempotency principal scope.
- Operation/forecast type.
- Normalized scope.
- Historical period.
- Horizon.
- Medicine/branch/warehouse dimensions.
- Feature schema version.
- Model policy version where relevant.
- Normalized request body.

Do not include secrets or raw provider credentials.

Behavior:

- Same key + same fingerprint: return the original run/status/result.
- Same key + different fingerprint: conflict.
- Concurrent same-key requests: one durable run; others observe it.
- Completed compatible run: may be reused only under explicit cache policy.
- Failed run: retry semantics must be explicit; same key should not silently create multiple billable attempts.
- A user may submit a new key to intentionally request a new run.

Persist idempotency in PostgreSQL. Redis locks may reduce contention but cannot be the correctness mechanism.

### 11.2 Cache key

A result cache key must include at least:

```text
organization
+ effective scope
+ forecast type
+ normalized period
+ horizon
+ feature dataset version/checksum
+ feature schema version
+ model definition/version
+ policy version
```

Cache only successful validated results. A fallback result has a separate status/identity and must not be mistaken for a normal model output.

### 11.3 Cache TTL

The supplied model uses `ExpiresAt`. Treat it as freshness/reuse policy, not automatic deletion.

TTL depends on dataset refresh frequency and business volatility. A daily forecast cache may be appropriate for daily aggregated sales, but intraday inventory changes can make a restock recommendation stale much sooner.

Before returning a cached restock recommendation, either:

- verify relevant inventory/purchase source watermarks are still compatible; or
- label it as a historical forecast, not current reorder advice.

A cached forecast never changes source-of-truth stock.

---

## 12. Transactions, Budget Reservation and Concurrency

### 12.1 Short transaction boundary

The request transaction should perform only durable coordination:

- Insert/resolve idempotency record.
- Verify budget and reserve estimated cost.
- Create AI run.
- Persist outbox/job intent.
- Append mandatory audit evidence.
- Commit.

Provider call and feature extraction do not occur inside a long database transaction.

If feature snapshot creation is expensive, use a separate durable job stage and explicit state transition.

### 12.2 Atomic budget reservation

Budget must not be checked with a simple read-then-write race.

Use an atomic conditional update or row lock:

```sql
UPDATE ai_budget_usage
SET reserved_cost = reserved_cost + :estimate,
    version = version + 1,
    updated_at = now()
WHERE organization_id = :org_id
  AND budget_period = :period
  AND spent_cost + reserved_cost + :estimate <= limit_cost
RETURNING *;
```

Adapt SQL to existing database conventions and use NUMERIC for currency.

Rules:

- If no row is returned, budget is exhausted or unavailable.
- Create budget row safely under concurrent first-use.
- Reservation has a durable reference to the run.
- On success, convert reserved amount to actual spent amount atomically.
- On permanent failure/cancel before provider execution, release reservation.
- If provider execution outcome is unknown, do not release blindly; reconcile attempt/provider usage.
- Settlement is idempotent by run/attempt ID.
- Enforce both organization budget and global platform/provider safety cap.

### 12.3 Lease and stale-worker protection

Worker claim should be atomic and durable.

- Claim only eligible queued/retryable run.
- Set `lease_owner`, `lease_expires_at`.
- Increment monotonic `lease_generation`.
- Worker must include generation in every state/result write.
- A worker whose lease expired cannot overwrite a newer generation.
- Heartbeat only while actively processing.
- Recovery worker reclaims expired leases.
- Provider timeout does not imply provider did not process the request; track ambiguous outcome and reconcile before duplicate billing where supported.

### 12.4 Retry policy

- Retry only transient network, rate-limit or provider availability errors.
- Do not retry invalid input, authorization, schema mismatch or permanent provider rejection.
- Use bounded exponential backoff with jitter.
- Honor provider `Retry-After` within configured maximum.
- Cap attempts per run.
- Every provider attempt has a unique attempt record.
- Do not retry a non-idempotent provider operation unless its semantics are understood.
- Keep retries within run deadline and budget reservation.

The earlier architecture notes suggest a 30-second hard provider timeout, at most three attempts, and a circuit breaker that opens after repeated failures. These are initial policy defaults, not universal constants; make them configuration-driven and validate them against actual provider limits and worker budgets.

### 12.5 Cancellation

Cancellation is cooperative:

- Mark `cancel_requested`.
- Cancel context where supported.
- Worker checks cancellation between stages.
- A provider call may not be cancellable after submission.
- Record actual provider cost even if caller cancels.
- Release only unused reservation.
- A late provider response must not overwrite `cancelled` unless state transition policy explicitly allows reconciliation.

---

## 13. Worker and Job Architecture

### 13.1 Job types

Use the existing worker framework (Astra indicates Asynq) and existing task registration, queue names, retry policies, tracing and shutdown patterns. Do not create a second worker system.

Conceptual tasks:

- `ai.prepare_features`
- `ai.run_forecast`
- `ai.validate_persist`
- `ai.evaluate_backtest`
- `ai.evaluate_drift`
- `ai.reconcile_provider_usage`
- `ai.cleanup_expired_artifacts`

Only add jobs needed by the approved release.

### 13.2 Worker pipeline

```mermaid
flowchart TD
    API["POST forecast"] --> Auth["Auth + RBAC + scope"]
    Auth --> Idem["Idempotency + budget reservation"]
    Idem --> DB["Persist run + outbox"]
    DB --> Queue["Durable worker enqueue"]
    Queue --> Claim["Atomic claim + lease generation"]
    Claim --> Snapshot["Build/read immutable features"]
    Snapshot --> Provider["Baseline / approved provider"]
    Provider --> Validate["Validate typed output"]
    Validate --> Persist["Persist outputs + settle budget"]
    Persist --> Event["Outbox: ForecastCompleted"]
    Event --> Notify["Notification / realtime hint"]
    Persist --> Client["Poll run/result"]
```

### 13.3 Queue reliability

- PostgreSQL run/outbox record is durable source of truth.
- Redis/Asynq queue is delivery/processing infrastructure.
- Outbox publisher retries queue enqueue.
- Duplicate task delivery is expected and harmless due to run claim/idempotency.
- Worker startup reconciles queued jobs and expired leases.
- Graceful shutdown stops new claims, drains bounded active work and leaves recoverable leases.
- Queue loss must not lose the AI run.

### 13.4 Queue isolation and concurrency

Use separate concurrency limits for:

- Feature extraction/database reads.
- External provider calls.
- Evaluation/backtesting.
- Cleanup/reconciliation.

Prevent AI jobs from exhausting the main database connection pool. Use bounded worker concurrency, per-org concurrency limits and provider-specific semaphore/circuit limits.

### 13.5 Dead-letter handling

After retry exhaustion:

- Mark run failed with safe error code.
- Persist attempt evidence.
- Settle/release budget according to actual provider usage.
- Emit `ForecastFailed` outbox event.
- Notify user through Notification where configured.
- Expose correlation ID and safe retry guidance.
- Do not silently drop the task.

---

## 14. Realtime and User Experience

### 14.1 Delivery model

Recommended initial model:

- Durable status in PostgreSQL.
- Client polling `GET /ai/runs/{id}` with a sensible interval and backoff.
- Notification event when completed/failed.
- Optional WebSocket/SSE push as a UX optimization.

Realtime push is not the source of truth. If a client disconnects, it must recover by fetching run status/result.

### 14.2 Realtime event payload

Send only:

- Event ID.
- Run ID.
- Event type.
- Status.
- Occurred timestamp.
- Safe short message.

Do not push full forecast payloads, private features or provider responses through Redis Pub/Sub. Client fetches authorized result through HTTP.

### 14.3 User-visible status

Show:

- Request accepted.
- Data preparation.
- Forecast processing.
- Validating result.
- Complete / complete with fallback.
- Failed with safe reason.
- Stale result warning.
- Budget limit reached.

Never display a stale cached restock suggestion as if it reflects current inventory.

---

## 15. Security Threat Model

### 15.1 Tenant isolation

Threats:

- Cross-organization run ID guessing.
- Branch scope widening by omitted filters.
- Cache key collisions across tenants.
- Provider prompt containing another tenant's data.
- Result download via leaked URL.

Controls:

- Organization ID comes from Principal, never request body.
- All repositories require tenant scope.
- Every source dataset query is scoped.
- Cache key includes organization and full effective scope.
- Snapshot object keys are tenant-scoped and private.
- Result access rechecks current permissions.
- Do not expose raw storage paths or public object URLs.
- Add cross-tenant negative tests for every read route.

### 15.2 Prompt injection and data exfiltration

- Treat medicine names, supplier names, user-entered descriptions and imported text as untrusted data.
- Never allow data values to override model instructions.
- No unrestricted tool/function execution.
- No provider tools that can access ERP APIs, database, filesystem or arbitrary URLs.
- Keep input aggregate and minimized.
- Use strict output schemas.
- Do not include secrets or PII in prompts.
- Treat model output URLs and markdown as untrusted; escape/sanitize for UI.
- Avoid rendering provider-generated HTML.
- Do not expose raw prompts in logs.

### 15.3 SQL injection / arbitrary query risk

- The model never writes or executes SQL.
- NL analytics must compile to a typed allow-listed semantic query.
- Query compiler owns table/metric/dimension mapping.
- Enforce allowed dimensions, operators, aggregations, date bounds and row limits.
- Execute through read-only Analytics repository role.
- Use parameterized SQL.
- Apply tenant and permission scope outside the model output.
- Reject unsupported semantic plans.

### 15.4 Provider security

- API keys from secret manager/environment only.
- Rotate credentials; never put secrets in DB or source control.
- TLS certificate verification enabled.
- Restrict provider egress to approved endpoints where deployment supports it.
- Set provider data-retention/training policy appropriately.
- Do not send regulated or sensitive data without legal/product approval.
- Redact provider errors before API response/logging.
- Record provider request ID only if non-sensitive.
- Never log authorization headers.

### 15.5 Model output injection

- Output is data, not instructions.
- Validate URLs and do not auto-link arbitrary links.
- Sanitize text and enforce maximum lengths.
- Validate medicine IDs against the requested snapshot.
- Reject unknown dimensions.
- Never trust generated price, cost, stock or lead-time values over authoritative source facts.
- A generated recommendation cannot directly trigger a command.

### 15.6 Abuse and denial of wallet

- AI-specific rate limit.
- Per-user and per-organization concurrent-run limit.
- Daily/monthly cost budget.
- Global provider budget.
- Maximum input rows/tokens/output tokens.
- Maximum history period and forecast horizon.
- Circuit breaker.
- Request fingerprint deduplication.
- Provider timeout and bounded retries.
- Alert on unusual spend/volume.

### 15.7 Data retention and privacy

- Define retention separately for run metadata, feature snapshots, output rows, provider attempts and evaluation artifacts.
- Delete/anonymize unnecessary prompt text.
- Keep audit evidence according to Audit retention policy.
- Retention expiry must not delete legally required audit records.
- Provider retention terms must be reviewed before production.
- Provide a documented process for tenant data deletion/export consistent with legal requirements.

---

## 16. Cost, Rate Limits and Provider Resilience

### 16.1 Rate limiting

Use existing `rate_ai` policy from the supplied API. Additionally enforce:

- Per-user request rate.
- Per-organization request rate.
- Per-organization active-run limit.
- Per-provider concurrent request limit.
- Per-capability limits for expensive operations.

Rate limit is not a substitute for budget accounting.

### 16.2 Cost estimation

Estimate cost before provider call using:

- Model/provider.
- Expected input size.
- Maximum output tokens.
- Pricing configuration version.
- Number of planned attempts.

Reserve conservative maximum cost. After completion reconcile actual provider usage. Do not trust a client-supplied cost.

### 16.3 Circuit breaker

Per provider/model:

- Closed: calls allowed.
- Open: fail fast or use approved baseline/cache.
- Half-open: limited probe calls.

Initial architecture reference: open after 5 failures in 60 seconds for 5 minutes. Tune from real provider reliability and traffic. Circuit state may live in Redis, but durable run status remains in PostgreSQL.

### 16.4 Degraded operation

When provider is unavailable:

- Use an approved local baseline if the capability supports it.
- Mark `succeeded_with_fallback`.
- Include `fallback_reason` and baseline version.
- Otherwise fail safely and preserve previous valid result as historical data.
- Never return an old result as current without a stale marker.
- Never block core ERP operations.

---

## 17. Inventory, Purchase and Ledger Correctness

This section is mandatory because recommendations influence pharmacy stock decisions.

### 17.1 Inventory authority

AI does not own:

- Stock balance.
- Batch quantity.
- Reserved quantity.
- Movement records.
- Adjustment records.
- Transfer state.
- FEFO allocation.
- Valuation/cost layer.

AI may read only through approved Analytics features or typed read contracts that preserve Inventory semantics.

### 17.2 Stock balance correctness

A restock recommendation must not calculate stock using a naive sum of historical movements. Use the authoritative Inventory projection/snapshot and record its watermark/cutoff.

The feature dataset must distinguish:

- Sellable stock.
- Reserved/allocated stock.
- Quarantined/damaged/expired stock.
- In-transit stock.
- Confirmed inbound stock.
- Unreceived purchase commitments.
- Backorders/committed demand where modeled.

Avoid double-counting inbound quantities that appear both in purchase order lines and inventory in-transit facts.

### 17.3 Batch and expiry correctness

- Batch expiry date and status come from Inventory.
- FEFO policy remains owned by Inventory.
- Expiry risk is an estimate, not a batch mutation.
- A recommendation to transfer stock must be revalidated by the normal transfer command.
- Do not assume stock is sellable merely because expiry date is in the future; quality/quarantine/recall status matters.

### 17.4 Adjustment correctness

- AI never proposes or writes a direct inventory adjustment payload as an approved action.
- An anomaly can point to evidence for human investigation.
- Any adjustment must use the existing adjustment workflow, reason, approval and audit controls.
- AI must not infer that a discrepancy proves theft, fraud or employee misconduct.

### 17.5 Purchase correctness

A restock recommendation may contain proposed quantity and preferred need-by date. It cannot create or approve a PO.

If user selects "Create draft purchase":

1. Frontend sends a normal Purchase draft command.
2. Purchase service revalidates medicine, supplier, warehouse, unit, pack size, current stock and open orders.
3. Purchase service applies approval rules.
4. Inventory and Ledger are untouched until their normal lifecycle events.
5. The draft stores optional AI recommendation/run reference for traceability.
6. User can edit or reject the proposal.

### 17.6 Ledger correctness

- AI does not post journals or calculate official account balances.
- Financial summaries use posted Ledger facts through Analytics.
- Predicted revenue is a forecast, not recognized revenue.
- Forecast revenue must specify price basis, tax treatment and currency.
- Do not use AI estimates for ledger posting, statutory statements or official financial close.
- A failed AI run cannot roll back or alter any Ledger transaction.

### 17.7 Transaction boundary guarantee

AI work is downstream and asynchronous. The operational transaction commits independently. The only cross-module interaction is a read-only dataset/read-port contract and optional soft event. No AI provider call belongs inside Purchase, Sale, Inventory or Ledger transaction boundaries.

---

## 18. Auditability and Events

### 18.1 Audit events

Audit at minimum:

- Forecast request accepted (actor, organization, scope, operation ID).
- Privileged budget/model policy changes.
- Recommendation review decision.
- Sensitive result access if required by policy.
- Manual retry/cancel action.
- Provider policy override.

Avoid logging full feature data or prompts into the audit record. Audit should capture identifiers, hashes, scope and action metadata.

Use the existing Audit append port and transaction behavior. If a mandatory audit append fails, follow the project's established fail-closed policy for that action.

### 18.2 Domain events

Consumes:

- `AnalyticsDatasetReady` or the existing equivalent dataset freshness signal.
- Optional policy/model activation event.

Produces:

- `ForecastQueued`
- `ForecastCompleted`
- `ForecastFailed`
- `RecommendationReady`
- `RecommendationReviewed`
- `AIBudgetThresholdReached`

Event names and envelope must match the existing shared outbox/event catalog before implementation.

### 18.3 Outbox

Persist event intent in the same transaction as the AI state transition that requires publication.

- Outbox publisher retries.
- Consumers deduplicate by event ID.
- Notification failure cannot change forecast success.
- Duplicate completion events must not create duplicate notifications or side effects.

---

## 19. Performance and Scalability

### 19.1 Data processing

- Aggregate at source before inference.
- Use materialized views/Analytics projections where available.
- Fetch only required columns and dimensions.
- Bound date windows, row counts and payload sizes.
- Use batch reads rather than N+1.
- Avoid loading full transaction histories into application memory.
- Stream or chunk large feature extraction.
- Use bounded worker memory and context deadlines.

### 19.2 Database

- Keep indexes aligned with tenant, scope, status and created time.
- Use keyset pagination for history.
- Avoid unbounded JSONB response payloads.
- Partition only when measured volume justifies it.
- Keep hot run metadata separate from large artifacts.
- Use transaction isolation appropriate to snapshot consistency; document the cutoff/watermark semantics.
- Never hold a DB transaction open during external inference.

### 19.3 Worker resource budgets

Set independent caps for:

- Feature extraction DB connections.
- Provider concurrency.
- CPU/memory per worker.
- Per-org active jobs.
- Maximum snapshot bytes.
- Maximum result rows.
- Maximum runtime.
- Retry backlog.

AI workers must not starve POS and critical transaction pools.

### 19.4 Caching

- Cache deterministic feature aggregates only when dataset version/watermark is part of the key.
- Cache successful validated forecasts.
- Use Redis TTL and bounded memory.
- PostgreSQL remains durable result authority.
- Never cache an authorization decision without the existing auth cache version/invalidation contract.
- Do not share cache entries across tenants.

---

## 20. Observability and SLOs

Use existing structured logger, Prometheus metrics, OpenTelemetry traces and correlation IDs. Do not introduce a parallel observability stack.

### 20.1 Metrics

Counters:

- `ai_runs_created_total`
- `ai_runs_completed_total`
- `ai_runs_failed_total`
- `ai_runs_fallback_total`
- `ai_provider_attempts_total`
- `ai_output_validation_failures_total`
- `ai_budget_rejections_total`
- `ai_cache_hits_total`
- `ai_circuit_open_total`

Histograms:

- Queue wait time.
- Feature extraction duration.
- Provider latency.
- End-to-end run duration.
- Input/output tokens.
- Estimated/actual cost.
- Output row count.
- Backtest execution duration.

Gauges:

- Active AI jobs.
- Queue depth.
- Reserved budget.
- Spent budget.
- Provider circuit state.
- Expired leases.

Forecast quality metrics:

- MAE / WAPE / MASE as appropriate.
- Bias.
- Prediction interval coverage.
- Stockout-censored data share.
- Baseline-vs-model performance.
- Drift indicators.

Avoid high-cardinality labels such as user ID, medicine ID, run ID or arbitrary tenant ID in Prometheus labels. Put identifiers in traces/logs.

### 20.2 Trace spans

- `ai.request`
- `ai.idempotency`
- `ai.budget.reserve`
- `ai.feature.prepare`
- `ai.snapshot.persist`
- `ai.provider.call`
- `ai.output.validate`
- `ai.result.persist`
- `ai.budget.settle`
- `ai.review`

Do not add prompts or sensitive data as span attributes.

### 20.3 Alerting

Alert on:

- Provider error rate/circuit open duration.
- Queue age/backlog.
- Repeated lease recovery.
- Budget burn rate anomalies.
- Output validation failures.
- Feature dataset staleness.
- Forecast quality degradation/drift.
- Worker crash loop.
- AI DB connection pool saturation.

---

## 21. Testing Contract

### 21.1 Unit tests

- Request normalization and fingerprint.
- Scope resolution.
- Horizon/window validation.
- Restock calculation and unit conversion.
- Safety stock and inbound supply semantics.
- Forecast interval validation.
- Confidence classification.
- Budget estimate and settlement math.
- Provider error classification.
- State transition guard.
- Prompt/data serialization.

### 21.2 Integration tests

- Tenant-scoped Analytics dataset retrieval.
- PostgreSQL idempotency uniqueness under concurrency.
- Atomic budget reservation race.
- Worker lease fencing.
- Outbox enqueue retry.
- Provider timeout and retry.
- Provider usage reconciliation.
- Cancellation and late response.
- Cache invalidation by dataset/model version.
- Notification event delivery.

### 21.3 Security tests

- Cross-tenant run/result IDOR.
- Branch scope widening by omission.
- Unauthorized model/budget mutation.
- Prompt injection via medicine/supplier names.
- Provider output containing arbitrary URLs/HTML/SQL.
- PII leakage into feature snapshot/prompt/log.
- Cache key collision.
- Rate-limit and budget bypass.
- Secret leakage in errors/logs.
- Oversized provider output and JSON depth attacks.

### 21.4 Forecast quality tests

- Time-based train/test split; no random leakage across time.
- Backtesting using only data available at each historical cutoff.
- Stockout-censored demand.
- New medicine/sparse history.
- Seasonal demand.
- Promotions/holiday spikes where data exists.
- Branch opening/closing.
- Medicine discontinued.
- Unit conversion and pack sizes.
- Expiry risk with batch-level data.
- Baseline comparison.
- Prediction interval coverage.

### 21.5 Cross-module invariants

Tests must prove:

- AI forecast request does not mutate inventory balances.
- AI forecast request does not create a purchase order.
- AI output cannot post a ledger entry.
- AI provider outage does not affect Sale/Purchase/Inventory/Ledger endpoints.
- An AI job retry does not duplicate budget charge beyond reconciled provider usage.
- A stale worker cannot overwrite a newer successful run.
- A failed notification does not change AI run success.
- A recommendation accepted by a user still goes through normal Purchase validation/approval.

---

## 22. Failure Matrix

| Failure | Required behavior |
|---|---|
| Analytics dataset unavailable | Keep run retryable/failed according to bounded policy; do not query random domain tables |
| Insufficient history | Return explicit insufficient-data state or approved baseline |
| Provider timeout | Bounded retry; track ambiguous provider usage |
| Provider 429 | Honor bounded Retry-After; protect budget and queue |
| Circuit open | Fail fast or use clearly marked approved baseline |
| Invalid model output | Reject and record validation failure |
| Budget exhausted | Reject before provider call; no hidden overrun |
| Redis unavailable | Durable run remains in PostgreSQL; enqueue/recovery follows platform fallback |
| Duplicate task | Claim/idempotency prevents duplicate result and charge |
| Worker crash | Lease expiry/recovery; stale generation cannot commit |
| Outbox unavailable | Run state commits with durable outbox intent; publisher retries |
| Notification failure | Forecast remains successful |
| User loses access | Reauthorize result; do not disclose broader scope |
| Source data changes | Old result remains historical; new cache key/run for refreshed data |
| Provider reports unknown usage | Mark usage pending reconciliation; do not release reservation blindly |
| Result artifact missing | Mark result unavailable/repair; do not return partial data as complete |

---

## 23. Retention and Data Lifecycle

Define explicit retention policy for:

- Run metadata.
- Forecast output rows.
- Recommendations and review decisions.
- Feature snapshots.
- Provider attempt metadata.
- Raw/normalized provider output (prefer not retaining raw).
- Evaluation/backtest artifacts.
- Idempotency records.
- Budget usage and audit evidence.

Rules:

- `ExpiresAt` controls cache freshness/reuse, not automatic loss of audit history.
- Expired recommendations become non-actionable.
- Historical forecasts remain identifiable as historical if retained.
- Feature artifacts can be deleted after retention only if required provenance/checksum metadata remains and policy permits.
- Never delete immutable audit evidence through ordinary AI cleanup.
- Cleanup jobs are bounded, observable, idempotent and tenant-safe.

---

## 24. Suggested Internal Package Structure

Follow current module conventions and introduce subpackages only where justified.

```text
internal/modules/ai/
├── model.go
├── dto.go
├── service.go
├── repository.go
├── handler.go
├── routes.go
├── validation.go
├── errors.go
├── features/              # feature preparation and snapshot contracts
├── providers/             # approved provider adapters
├── forecasts/             # forecast calculation and output validation
├── recommendations/       # reviewable proposals and review decisions
├── budget/                # atomic reservation and reconciliation
└── jobs/                  # only if task handlers are module-owned
```

This is a conceptual structure. Preserve existing repository layout if equivalent files/packages already exist. Do not create empty directories or duplicate shared infrastructure.

### 24.1 Layer boundaries

- Handler: HTTP parsing, response mapping, no business calculations.
- Service: authorization-aware orchestration, idempotency, budget and lifecycle.
- Feature port: reads versioned Analytics datasets.
- Provider port: external inference abstraction.
- Validator: schema and business invariants.
- Repository: AI-owned persistence, always tenant-scoped.
- Worker: durable job execution and lease lifecycle.
- Audit/outbox: existing platform ports.

---

## 25. Configuration and Secrets

Configuration should be typed, validated at startup and follow the existing config package.

Suggested settings:

- AI enabled/disabled.
- Allowed capabilities.
- Provider key (logical name).
- Model name/version allow-list.
- Provider endpoint from trusted config only.
- Request timeout.
- Maximum retries.
- Maximum output tokens.
- Max input rows/bytes.
- Per-org concurrency.
- Global provider concurrency.
- Daily/monthly budgets.
- Circuit breaker thresholds/cooldown.
- Default history window.
- Maximum history window.
- Allowed horizons.
- Cache TTL by capability.
- Snapshot retention.
- Provider data-retention policy identifier.

Secrets:

- Provider API keys only through deployment secret mechanism.
- Never commit `.env` secrets.
- Never return secret config through settings APIs.
- Redact configuration dumps.
- Rotate provider keys without changing domain records.

If the provider is disabled or unconfigured, deterministic local capabilities may continue where available; otherwise return a clear controlled unavailable state.

---

## 26. OpenAPI and API Documentation

- OpenAPI 3.1 is the source of truth.
- Redocly lint must pass.
- Use existing oapi-codegen strict Gin patterns.
- Use kin-openapi validation as already configured.
- Do not add Swagger annotations.
- Define request/response schemas and enums explicitly.
- Document `202 Accepted`, cache-hit `200`, and error semantics.
- Document idempotency header requirement.
- Document scope and permission behavior.
- Mark sensitive operational fields as not exposed to ordinary callers.
- Add examples for queued, success, fallback, insufficient history and failure.

---

## 27. Implementation Phases

### Phase 0 — Repository and contract verification

Before coding:

1. Read current `answer_in_markdown.md` and relevant module contracts.
2. Inspect actual AI module files, migrations and OpenAPI source.
3. Inspect `BaseModel`, `JSONMap`, decimal conventions and UUID types.
4. Inspect Auth Principal, tenant/branch context and RBAC permission catalog.
5. Inspect idempotency middleware/storage contract.
6. Inspect transaction manager, outbox, Asynq task registration and worker lifecycle.
7. Inspect Analytics dataset/read-port APIs and watermarks.
8. Inspect Inventory and Purchase read semantics exposed to Analytics.
9. Inspect Audit append interface.
10. Inspect logging, metrics and tracing conventions.
11. Check applied migration versions; never reuse an applied version.
12. Produce a gap report before implementation.

Do not invent interfaces or claim an existing port exists without finding it in the repository.

### Phase 1 — Safe baseline

- Freeze AI request DTOs and permission behavior.
- Build Analytics feature read contract.
- Build deterministic demand baseline and backtesting fixture.
- Persist run and immutable feature snapshot.
- Add strict output validation.
- Add tenant-safe history/detail.
- Add idempotency.

### Phase 2 — Durable worker and budgets

- Integrate existing outbox/Asynq infrastructure.
- Add atomic run claim and lease fencing.
- Add budget reservation/settlement.
- Add retry/circuit breaker.
- Add recovery and reconciliation jobs.
- Add status polling.

### Phase 3 — Restock and operational integration

- Add Inventory/Purchase-derived supply position features.
- Implement explainable reorder calculation.
- Add unit/pack constraints.
- Add batch expiry risk if dataset supports it.
- Add human review.
- Verify normal Purchase draft handoff only.

### Phase 4 — Provider integration

- Add approved provider adapter.
- Enforce privacy and provider policy.
- Add structured output and schema validation.
- Add cost accounting and fallback.
- Run backtesting and quality gate before enabling.

### Phase 5 — Production hardening

- Security/load/failure tests.
- Observability dashboards and alerts.
- Retention/cleanup.
- Provider cost reconciliation.
- Model version governance.
- Disaster recovery and operational runbook.

### Phase 6 — Optional advanced features

- NL analytics semantic compiler.
- Drift evaluation and champion/challenger.
- Model comparison.
- More advanced statistical/ML methods.

Do not start with NL analytics or unrestricted LLM chat.

---

## 28. Acceptance Criteria

AI module is not production-ready until all are true:

- [ ] Current repository contracts were inspected and reused.
- [ ] OpenAPI 3.1 contract and generated strict handlers are synchronized.
- [ ] Every run is tenant-owned and scope-checked.
- [ ] Organization-wide scope cannot be obtained by omitting branch ID.
- [ ] Analytics dataset version and cutoff are persisted.
- [ ] Feature snapshot is immutable and checksum-verifiable.
- [ ] Demand history handles stockout-censored observations or marks limitation.
- [ ] Restock calculation uses authoritative sellable stock and inbound supply semantics.
- [ ] Batch/expiry logic uses Inventory authority.
- [ ] AI cannot mutate Inventory, Purchase or Ledger.
- [ ] All expensive requests are idempotent.
- [ ] Budget reservation is race-safe and settled idempotently.
- [ ] Worker lease fencing prevents stale writes.
- [ ] Provider calls occur outside DB transactions.
- [ ] Provider output is strictly validated.
- [ ] Provider secrets and PII are not logged or exposed.
- [ ] Redis outage does not erase durable run state.
- [ ] Realtime push is optional; polling recovers state.
- [ ] Notification failure does not affect forecast completion.
- [ ] Rate, concurrency, token, runtime and cost limits are enforced.
- [ ] Backtests prevent future-data leakage.
- [ ] AI outage does not block POS or core ERP operations.
- [ ] Cross-tenant, prompt-injection, budget-race and failure-recovery tests pass.
- [ ] Metrics, traces, logs and alerts are operational.
- [ ] Retention and provider data policy are documented.

---

## 29. Final Architectural Decisions

| Question | Decision |
|---|---|
| Is AI synchronous? | Request acceptance is synchronous; execution is normally asynchronous |
| Is it realtime? | Optional WebSocket/SSE notification; PostgreSQL polling remains authoritative |
| Is it instant? | Only cache hits/local baselines may be fast; provider inference has variable latency |
| What owns stock truth? | Inventory |
| What owns purchase truth? | Purchase |
| What owns financial truth? | Ledger |
| What supplies AI features? | Versioned Analytics datasets/read contracts |
| Can AI create a PO? | No; it may prefill a normal user-initiated draft |
| Can AI adjust stock? | Never |
| Can AI post Ledger? | Never |
| Can an LLM execute SQL/tools? | No |
| Is Redis authoritative? | No |
| Is provider output trusted? | No; strict validation is mandatory |
| Can failed AI affect checkout? | No |
| Is a forecast reproducible? | It must be traceable to immutable feature snapshot, model and schema versions |
| Can a cached restock result be treated as current? | Only after source freshness is revalidated; otherwise mark stale |

**The production rule:** AI may recommend; the authorized business module decides and commits. Every operational change must pass through the same Inventory, Purchase, Sale and Ledger transaction boundaries that apply when no AI is involved.
