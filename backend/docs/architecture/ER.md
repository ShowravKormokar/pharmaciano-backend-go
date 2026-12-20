# Pharmaciano Backend — Migration-Defined Entity Relationship Diagram (ERD)

> Describes the schema defined by checked-in PostgreSQL up migrations `backend/migrations/000001` … `000036`; it is not generated from or proof of any deployed database.
> Database: PostgreSQL 16+ (extensions: `pgcrypto`, `citext`, `pg_trgm`, `btree_gin`, `btree_gist`, `unaccent`).
> Currency model: ledger and normalized inventory amounts use integer minor units (BDT poisha); legacy purchase, sale, and catalog price columns use `NUMERIC(15,4)`.
> This schema inventory includes legacy tables and does not imply that their API modules are currently enabled or wired at runtime. In particular, the purchase and sale tables are the legacy contracts from migrations `000008` and `000009`.

---

## 1. Conventions & Legend

| Element | Meaning |
|---|---|
| `PK` | Primary key (composite shown explicitly) |
| `FK` | Foreign key (see target) |
| `UK` | Unique constraint / index |
| `CK` | `CHECK` constraint (allowed enum, range, or lifecycle rule) |
| `NOT NULL` | Column required |
| `NULL` | Column optional |
| `soft delete` | `deleted_at TIMESTAMPTZ` — row may be hidden from queries but retained; only applicable tables use this pattern |
| `tenant` | Tables with `organization_id` carry tenant scope; some tables are global, legacy, or use logical rather than FK-backed associations |
| `*_minor` | Integer minor units (poisha); analytics amounts are also integer minor units but do not use this suffix |
| `TIMESTAMPTZ` | UTC-aware timestamp; `DATE` for calendar dates; `jsonb` for flexible payloads |

**Identifier strategy:** UUID surrogate keys are common, but not universal. Composite primary keys are used by `role_permissions`, `user_roles`, `notification_reads_legacy_000012`, `inventory_legacy_batch_links`, `notification_event_receipts`, `analytics_projection_checkpoints`, `ai_budget_usage`, `customer_branch_visibility`, and partitioned `audit_logs` (`id, created_at`). `category_policies.category` is a natural key; `customer_code_counters.organization_id` is its primary key; `report_idempotency` has no declared primary key. `outbox_events.id` is a UUID primary key without a database default. `audit_log_archive` has a single-column `id` primary key.

**Audit/timestamps:** timestamp columns and `set_updated_at()` triggers vary by table. Database-enforced append-only tables include `audit_logs`, `audit_log_archive`, `setting_revisions`, `inventory_movements`, `inventory_cost_allocations`, and `ledger_source_postings`; `outbox_events` protects event-content columns but allows lifecycle fields to change. Some histories are not protected from UPDATE/DELETE by a database trigger.

### Relationships notation
- `1 : N` — one parent row relates to many child rows.
- `1 : 1` — unique child FK / unique natural key.
- `N : M` — resolved by a junction/link table (composite PK or unique pair).
- `self` — recursive hierarchy (parent/child or reversal).

---

## 2. Global Entities (tenant, organization, branch, warehouse)

### `organizations`
Tenant root; many, but not all, business tables reference it directly.

| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK default `gen_random_uuid()` |
| name | VARCHAR(200) | NOT NULL |
| slug | VARCHAR(80) | NOT NULL; unique partial `WHERE deleted_at IS NULL` |
| trade_license_no | VARCHAR(80) | |
| drug_license_no | VARCHAR(80) | |
| vat_registration_no | VARCHAR(80) | |
| tin | VARCHAR(80) | |
| subscription_plan | VARCHAR(20) | NOT NULL default `free`; CK `free/pro/enterprise` |
| is_active | BOOLEAN | NOT NULL default TRUE |
| contact_phone | VARCHAR(30) | |
| contact_email | CITEXT | |
| website | VARCHAR(255) | |
| logo_url | VARCHAR(500) | |
| address_line1 / address_line2 | VARCHAR(255) | |
| city / state | VARCHAR(100) | |
| postal_code | VARCHAR(20) | |
| country | VARCHAR(100) | |
| currency | CHAR(3) | NOT NULL default `BDT` |
| timezone | VARCHAR(64) | NOT NULL default `Asia/Dhaka` |
| created_at / updated_at | TIMESTAMPTZ | NOT NULL default `now()` |
| deleted_at | TIMESTAMPTZ | soft delete |
| **rbac_generation** | BIGINT | default 1, CK `> 0` (added 000016) |

Indexes: `ux_organizations_slug` (partial), `ix_organizations_active` (partial).

---

### `branches`
Physical pharmacy store / location under an organization.

| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| organization_id | UUID | FK → `organizations(id)`, ON DELETE CASCADE |
| code | VARCHAR(40) | NOT NULL |
| name | VARCHAR(200) | NOT NULL |
| is_active | BOOLEAN | default TRUE |
| is_default | BOOLEAN | default FALSE |
| address | VARCHAR(500) | |
| city / state / postal_code / country | VARCHAR | |
| email | CITEXT | |
| phone | VARCHAR(30) | |
| latitude / longitude | DOUBLE PRECISION | |
| open_time / close_time | VARCHAR(5) | |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |

Indexes: `ux_branches_org_code` (org, code, partial), `ix_branches_org`, `ix_branches_active`; plus `ux_branches_org_id` / `ux_branches_org_id_id` (org, id) used by ledger/analytics composite FKs.

---

### `warehouses`
Stock location within a branch (inventory core). Each warehouse belongs to exactly one branch and one organization.

| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| organization_id | UUID | FK → `organizations(id)`, CASCADE |
| branch_id | UUID | FK → `branches(id)`, CASCADE |
| code / name | VARCHAR(40/200) | NOT NULL |
| location | VARCHAR(255) | |
| capacity | INTEGER | |
| is_active | BOOLEAN | default TRUE |
| is_main | BOOLEAN | default FALSE |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |

Indexes: `ux_warehouses_branch_code`, `ix_warehouses_branch`, `ux_warehouses_main_per_branch` (partial: `is_main = TRUE` — at most one main per branch), plus composite `(organization_id, branch_id, id)`.

---

## 3. RBAC & Authentication

### `roles`

| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| organization_id | UUID | FK → `organizations(id)`, ON DELETE CASCADE (nullable for system roles) |
| name | VARCHAR(80) | NOT NULL |
| description | VARCHAR(500) | |
| is_active | BOOLEAN | default TRUE |
| is_system | BOOLEAN | default FALSE |
| priority | INTEGER | default 0 |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |

Index: `ux_roles_org_name` unique on `(COALESCE(organization_id,'00000000-...'), name)` partial.

### `permissions`

| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| module | VARCHAR(60) | NOT NULL |
| action | VARCHAR(40) | NOT NULL |
| description | VARCHAR(255) | |
| is_system | BOOLEAN | default TRUE |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |

Unique constraint: `(module, action)`.

### `role_permissions` — **N:M (roles ↔ permissions)**

| Column | Type | Constraints |
|---|---|---|
| role_id | UUID | FK → `roles(id)`, ON DELETE CASCADE |
| permission_id | UUID | FK → `permissions(id)`, ON DELETE CASCADE |
| granted_at | TIMESTAMPTZ | default `now()` |
| granted_by | UUID | nullable; no FK constraint |

PK: `(role_id, permission_id)`. Index on `permission_id`.

### `users`

| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| organization_id | UUID | FK → `organizations(id)`, ON DELETE RESTRICT |
| branch_id | UUID | FK → `branches(id)`, ON DELETE SET NULL (home/primary branch) |
| employee_code | VARCHAR(40) | unique partial (org, employee_code) |
| email | CITEXT | NOT NULL, unique partial |
| username | CITEXT | unique partial (nullable) |
| phone | VARCHAR(30) | |
| password_hash | VARCHAR(255) | NOT NULL (Argon2id + pepper) |
| status | VARCHAR(20) | default `active`; CK `active/deactivated/inactive/suspended/resigned/terminated` |
| stage | VARCHAR(20) | default `unverified`; CK `unverified/pending/verified` |
| password_changed_at | TIMESTAMPTZ | |
| must_change_password | BOOLEAN | default FALSE |
| mfa_enabled | BOOLEAN | default FALSE |
| mfa_secret_encrypted | TEXT | TOTP secret (encrypted at rest) |
| last_login_at | TIMESTAMPTZ | |
| last_login_ip | INET | |
| failed_attempts | INTEGER | default 0 |
| locked_until | TIMESTAMPTZ | |
| joining_date | DATE | |
| employment_type | VARCHAR(20) | CK `full_time/part_time/contract/intern` (nullable) |
| salary_encrypted | TEXT | |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |
| **authz_version** | BIGINT | default 1, CK `> 0` (added 000015) |

Indexes: `ux_users_email`, `ux_users_username`, `ux_users_emp_code`, `ix_users_org_branch`, `ix_users_status`, `ix_users_locked`.

### `user_roles` — **N:M (users ↔ roles, branch-scoped)**

| Column | Type | Constraints |
|---|---|---|
| user_id | UUID | FK → `users(id)`, CASCADE |
| role_id | UUID | FK → `roles(id)`, RESTRICT |
| branch_id | UUID | FK → `branches(id)`, SET NULL (NULL = org-wide grant) |
| assigned_at | TIMESTAMPTZ | default `now()` |
| assigned_by | UUID | nullable; no FK constraint |
| expires_at | TIMESTAMPTZ | |

PK: `(user_id, role_id)`. Indexes on `role_id`, `branch_id`.

### `user_branch_assignments` — **N:M (users ↔ branches, explicit subset)**

| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| user_id | UUID | FK → `users(id)`, CASCADE |
| organization_id | UUID | FK → `organizations(id)`, CASCADE |
| branch_id | UUID | FK → `branches(id)`, CASCADE |
| granted_by | UUID | FK → users |
| granted_at / expires_at | TIMESTAMPTZ | CK `expires_at IS NULL OR expires_at > granted_at` |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |

Index: `ux_user_branch_assignments_live` (user_id, branch_id partial); lookups by user/org and branch; expiry index.

### `user_profiles` — **at most 1:1 with users**

| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| user_id | UUID | FK → `users(id)`, CASCADE, **UNIQUE** (1:1) |
| first_name / last_name | VARCHAR(80) | NOT NULL |
| middle_name | VARCHAR(80) | |
| display_name | VARCHAR(160) | |
| father_name / mother_name | VARCHAR(160) | |
| date_of_birth | DATE | |
| gender | VARCHAR(10) | CK `male/female/other` |
| blood_group | VARCHAR(4) | |
| marital_status | VARCHAR(20) | |
| nationality / religion | VARCHAR(60) | |
| description | TEXT | |
| avatar_url | VARCHAR(500) | |
| nid_number_encrypted / nid_last4 | TEXT / VARCHAR(4) | |
| birth_cert_number_encrypted | TEXT | |
| passport_number_encrypted | TEXT | |
| tin_encrypted | TEXT | |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |

---

### `user_addresses` — **1:N (users)**
`id` PK · `user_id` FK→users CASCADE · `kind` CK `present/permanent/mailing` · `line1/line2/city/state/postal_code/country` · `is_primary` · timestamps · soft delete. Index on `user_id`.

### `user_contacts` — **1:N (users)**
`id` PK · `user_id` FK→users CASCADE · `relation/name/phone/email/address` · `is_emergency` · timestamps · soft delete. Index on `user_id`.

### `user_educations` — **1:N (users)**
`id` PK · `user_id` FK→users CASCADE · `degree/institution/board_university/year_of_passing/grade/description` · timestamps · soft delete. Index on `user_id`.

### `user_experiences` — **1:N (users)**
`id` PK · `user_id` FK→users CASCADE · `company_name/designation/from_date/to_date/is_current/description` · CK `to_date >= from_date` · timestamps · soft delete. Index on `user_id`.

### `user_bank_accounts` — **1:N (users)**
`id` PK · `user_id` FK→users CASCADE · `account_type` CK `bank/mobile/other` · `bank_name/branch_name/account_number_encrypted/account_number_last4/account_holder/routing_number/mobile_provider` · `is_primary/is_verified` · timestamps · soft delete. Index on `user_id`.

### `user_documents` — **1:N (users)**
`id` PK · `user_id` FK→users CASCADE · `doc_type/file_url/file_hash/file_size/mime_type` · `verified/verified_at` · `verified_by` FK→users SET NULL · `expires_at/notes` · timestamps · soft delete. Index on `user_id`.

---

### `sessions` — **1:N (users)**

| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| user_id | UUID | FK → `users(id)`, CASCADE |
| family_id | UUID | refresh-token family |
| device_name / device_fp / ip / user_agent / browser / os / device_type / country / city | text/INET | |
| last_seen_at | TIMESTAMPTZ | default `now()` |
| expires_at | TIMESTAMPTZ | NOT NULL |
| revoked_at / revoked_by / revoke_reason | | `revoked_by` FK→users SET NULL |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |
| **security_generation** | BIGINT | default 1, CK `> 0` (added 000016) |

Indexes: `ix_sessions_user_active`, `ix_sessions_family`, `ix_sessions_expires`.

### `refresh_tokens` — **N:1 sessions/users, self-referential rotation**
`id` PK · `session_id` FK→sessions CASCADE · `user_id` FK→users CASCADE · `family_id` · `token_hash` unique · `expires_at` · `used_at` · `revoked_at` · `replaced_by` FK→refresh_tokens SET NULL (rotation chain) · `reuse_detected_at` · timestamps · soft delete. Index on `session_id`, `family_id`.

### `login_attempts` — **1:N (users, optional)**
`id` PK · `email` CITEXT · `ip` INET · `user_agent` · `success` BOOLEAN · `failure_reason` · `user_id` FK→users SET NULL · timestamps · soft delete. Index `(email, created_at DESC)`, `(ip, created_at DESC)`.

### `password_resets` — **1:N (users)**
`id` PK · `user_id` FK→users CASCADE · `token_hash` unique · `expires_at` · `used_at` · `ip` INET · timestamps · soft delete. Index on `user_id`.

### `mfa_challenges` — **1:N (users)**
`id` PK · `user_id` FK→users CASCADE · `token_hash` UNIQUE (SHA-256) · `expires_at` · `used_at` · timestamps · soft delete. Partial indexes on user and expiry.

### `mfa_recovery_codes` — **1:N (users)**
`id` PK · `user_id` FK→users CASCADE · `code_hash` UNIQUE partial (unused) · `used_at` · timestamps · soft delete. Index on user (unused).

### `password_history` — **1:N (users)**
`id` PK · `user_id` FK→users CASCADE · `password_hash` TEXT (retired Argon2id) · timestamps · soft delete. Index `(user_id, created_at DESC, id DESC)` partial.

---

## 4. Master Data (reference catalogs)

### `product_categories` — **self-referential hierarchy**
`id` PK · `code` UNIQUE partial · `name` VARCHAR(160) · `parent_id` FK→`product_categories(id)` SET NULL (CK `parent_id <> id`) · `description` · `sort_order` · `is_active` · timestamps · soft delete. Index on `parent_id`.

### `routes`
`id` PK · `code` UNIQUE partial · `name` VARCHAR(120) · `description` · `is_active` · timestamps · soft delete.

### `dosage_forms`
`id` PK · `code` UNIQUE partial · `name` VARCHAR(120) · `route_id` FK→`routes(id)` SET NULL · `description` · `is_active` · timestamps · soft delete. Index on `route_id`.

### `package_types`
`id` PK · `code` UNIQUE partial · `name` VARCHAR(120) · `description` · `is_active` · timestamps · soft delete.

### `unit_types` — **self-referential base unit**
`id` PK · `code` UNIQUE partial · `name` VARCHAR(120) · `symbol` VARCHAR(20) · `base_unit_id` FK→`unit_types(id)` SET NULL (CK `base_unit_id <> id`) · `conversion_factor` NUMERIC(15,6) · `is_active` · timestamps · soft delete. Index on `base_unit_id`.

### `storage_conditions`
`id` PK · `code` UNIQUE partial · `name` VARCHAR(120) · `min_temp_celsius` / `max_temp_celsius` NUMERIC(5,2) · `description` · `is_active` · timestamps · soft delete. CK `min <= max` when both present.

### `tax_rates`
`id` PK · `code` UNIQUE partial · `name` VARCHAR(120) · `rate_percent` NUMERIC(6,3) · `is_default` BOOLEAN default FALSE · `is_active` · timestamps · soft delete.

### `manufacturers` — **tenant-scoped (added 000024)**
`id` PK · `organization_id` UUID FK→organizations NOT NULL · `code` VARCHAR(40) · `name` VARCHAR(200) · `country/address/contact_person/phone/email/website` · `drug_license_no` · `is_active` · timestamps · soft delete. Composite `ux_manufacturers_org_id_id`; trigram index on name.

### `brands` — **tenant-scoped; composite FK to manufacturers (added 000024)**
`id` PK · `organization_id` UUID FK→organizations NOT NULL · `code` VARCHAR(40) · `name` VARCHAR(200) · `manufacturer_id` UUID · `country_of_origin` · `description` · `is_active` · timestamps · soft delete.
FK: `(organization_id, manufacturer_id) → manufacturers(organization_id, id)` ON DELETE RESTRICT (replaces old single-column FK).
Index: `ux_brands_org_code` (org, code partial), `ix_brands_org_manufacturer`, `ix_brands_org_active_code`.

### `suppliers` — **tenant-scoped (added 000036)**
`id` PK · `organization_id` UUID FK→organizations NOT NULL · `code` VARCHAR(40) · `name` VARCHAR(200) · `contact_person/phone/email/address/city/country` · `drug_license_no/tin` · `credit_limit` NUMERIC(15,4) CK `>= 0` · `credit_period_days` INTEGER CK `>= 0` · `opening_balance` / `current_balance` NUMERIC(15,4) default 0 · `is_active` · timestamps · soft delete.
Index: `ux_suppliers_org_code` (org, code partial), `ix_suppliers_org_active_code`, `ix_suppliers_org_name`.

### `drug_groups`
`id` PK · `code` UNIQUE partial · `name` VARCHAR(160) · `description` · `is_active` · timestamps · soft delete.

### `drug_classes`
`id` PK · `code` UNIQUE partial · `name` VARCHAR(160) · `drug_group_id` FK→`drug_groups(id)` SET NULL · `description` · `is_active` · timestamps · soft delete. Index on `drug_group_id`.

### `therapeutic_classes`
`id` PK · `code` UNIQUE partial · `name` VARCHAR(160) · `drug_class_id` FK→`drug_classes(id)` SET NULL · `description` · `is_active` · timestamps · soft delete. Index on `drug_class_id`.

### `generic_medicines`
`id` PK · `code` UNIQUE partial · `name` VARCHAR(200) · `description` · `therapeutic_class_id` FK→`therapeutic_classes(id)` SET NULL · `is_controlled` · `is_active` · timestamps · soft delete. Index on `therapeutic_class_id` + trigram name.

---

## 5. Medicines / Catalog

### `medicines` — catalog product (tenant resolved through brand)
| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| sku | VARCHAR(60) | NOT NULL, unique partial |
| barcode | VARCHAR(60) | unique partial (nullable) |
| name / display_name | VARCHAR(255) | |
| description | TEXT | |
| generic_medicine_id | UUID | FK→`generic_medicines(id)` SET NULL |
| brand_id | UUID | FK→`brands(id)` RESTRICT (must be active — trigger `tr_medicines_require_active_brand`) |
| category_id | UUID | FK→`product_categories(id)` RESTRICT |
| dosage_form_id | UUID | FK→`dosage_forms(id)` SET NULL |
| route_id | UUID | FK→`routes(id)` SET NULL |
| manufacturer_id | UUID | FK→`manufacturers(id)` SET NULL |
| storage_condition_id | UUID | FK→`storage_conditions(id)` SET NULL |
| strength / pack_size | VARCHAR(60) | |
| units_per_pack / units_per_strip | INTEGER | |
| package_type_id | UUID | FK→`package_types(id)` SET NULL |
| sales_unit_id | UUID | FK→`unit_types(id)` SET NULL |
| requires_prescription / is_controlled / is_refrigerated / is_imported | BOOLEAN | default FALSE |
| country_of_origin / importer_name / import_license_no | VARCHAR | |
| mrp / default_cost | NUMERIC(15,4) | |
| tax_rate_id | UUID | FK→`tax_rates(id)` SET NULL |
| hsn_code | VARCHAR(40) | |
| shelf_life_months | INTEGER | |
| min_stock_threshold / max_stock_threshold | INTEGER | |
| image_url | VARCHAR(500) | |
| is_active | BOOLEAN | default TRUE |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |

Notes: no `organization_id` — tenant is resolved through `brand_id → brands.organization_id`. Keyset-pagination indexes on `(name,id)`, `(COALESCE(display_name,''),id)`, `(sku,id)`, `(created_at DESC,id DESC)`, `(updated_at DESC,id DESC)`, `(brand_id,name,id)`, `(category_id,name,id)`, `(generic_medicine_id,name,id)`, `(is_active,name,id)`.

### `medicine_variants` — **1:N (medicines)**
`id` PK · `medicine_id` FK→medicines CASCADE · `name/sku/barcode/strength/pack_size/units_per_pack/mrp` · `is_active` · timestamps · soft delete. Unique partial indexes on `sku` and non-null `barcode`; index on `medicine_id` + keyset.

### `medicine_barcodes` — **1:N (medicines, optional variant)**
`id` PK · `medicine_id` FK→medicines CASCADE · `variant_id` FK→medicine_variants CASCADE · `barcode` VARCHAR(60) NOT NULL unique partial · `barcode_type` CK `EAN13/EAN8/UPC/CODE128/QR/OTHER` default `EAN13` · `is_primary` · timestamps · soft delete. Index on `medicine_id`.

### `medicine_price_history` — **1:N (medicines)**
`id` PK · `medicine_id` FK→medicines CASCADE · `price_type` CK `mrp/wholesale/retail/cost` · `old_price` / `new_price` NUMERIC(15,4) · `changed_by` FK→users RESTRICT · `effective_from` · `reason` · timestamps · soft delete. Index `(medicine_id, effective_from DESC)`.

---

## 6. Inventory

### `inventory_batches` (legacy batch model, retained)
`id` PK · `organization_id` FK→organizations CASCADE · `branch_id` FK→branches CASCADE · `warehouse_id` FK→warehouses SET NULL · `medicine_id` FK→medicines RESTRICT · `variant_id` FK→medicine_variants SET NULL · `purchase_id` FK→purchases SET NULL (added 000008) · `purchase_item_id` FK→purchase_items SET NULL (added 000008) · `supplier_id` FK→suppliers SET NULL (tenant composite added 000036) · `batch_no` VARCHAR(80) NOT NULL · `mfg_date` / `expiry_date` DATE · `barcode` · `quantity_received/available/reserved/sold/returned/damaged` INTEGER default 0 · `purchase_price_per_unit` / `mrp_per_unit` / `sale_price_per_unit` / `sale_price_per_strip` NUMERIC(15,4) · `tax_rate_percent` / `discount_percent` NUMERIC(6,3) · `status` CK `active/inactive/expired/recalled/exhausted` default `active` · `notes` · timestamps · soft delete.
Index: `ux_inventory_batches_branch_med_batch` (branch, medicine, batch_no, COALESCE(variant_id,0000...)) partial; org/branch/medicine/expiry/available indexes.

### `stock_movements` — **1:N (batches/medicines)**
`id` PK · `organization_id` FK→organizations CASCADE · `branch_id` FK→branches CASCADE · `warehouse_id` FK→warehouses SET NULL · `medicine_id` FK→medicines RESTRICT · `batch_id` FK→inventory_batches CASCADE · `movement_type` CK `purchase/sale/sale_return/transfer_in/transfer_out/adjustment_in/adjustment_out/damage/expiry` · `reference_type` / `reference_id` · `quantity_delta` / `quantity_after` INTEGER · `unit_cost` NUMERIC(15,4) · `reason` · `performed_by` FK→users RESTRICT · `created_at` (movement timestamp) / `updated_at` · soft delete. Indexes on batch/medicine/reference/created_at.

### `warehouse_transfers` — **1:N (branches/warehouses/users)**
`id` PK · `organization_id` FK→organizations CASCADE · `transfer_no` VARCHAR(40) unique partial · `from_branch_id` / `to_branch_id` FK→branches RESTRICT · `from_warehouse_id` / `to_warehouse_id` nullable FK→warehouses SET NULL · `status` CK `draft/dispatched/in_transit/received/cancelled` default `draft` · `requested_by` FK→users RESTRICT · nullable `approved_by` / `dispatched_by` / `received_by` FK→users SET NULL · `dispatched_at` / `received_at` · `notes` · timestamps · soft delete.

### `warehouse_transfer_items` — **1:N (warehouse_transfers)**
`id` PK · `transfer_id` FK→warehouse_transfers CASCADE · `medicine_id` FK→medicines RESTRICT · `batch_id` FK→inventory_batches RESTRICT · `batch_no` / `expiry_date` · `quantity` INTEGER · `unit_cost` NUMERIC(15,4) · timestamps · soft delete. Index on `transfer_id`.

### Normalized inventory core (000026)

#### `inventory_batch_identities` — canonical lot/variant identity
`id` PK · `organization_id` FK→organizations RESTRICT · `variant_id` FK→medicine_variants RESTRICT · `normalized_lot_no` VARCHAR(80) NOT NULL (lowercase/trimmed) · `display_lot_no` · `manufacturer_id` · `manufactured_on` / `expires_on` DATE (CK `manufactured_on <= expires_on`) · `expiry_precision` CK `day/month` · `recall_status` CK `clear/recalled` default `clear` · `status` CK `active/inactive/exhausted/recalled` default `active` · `source_metadata` JSONB object · timestamps.
Unique: `(organization_id, id)`, `(organization_id, id, variant_id)`, `(organization_id, variant_id, normalized_lot_no)`.

#### `inventory_legacy_batch_links` — bridge old↔new batches
`organization_id` · `legacy_batch_id` FK→inventory_batches RESTRICT · `batch_identity_id` FK→inventory_batch_identities · `linked_at` default `now()`; PK `(organization_id, legacy_batch_id)`.

#### `inventory_balances` — current stock per batch/condition
`id` PK · `organization_id` · `branch_id` FK→branches (org, id) · `warehouse_id` FK→warehouses (org, branch, id) · `batch_id` FK→inventory_batch_identities (org, id) · `condition` CK `sellable/quarantined/damaged/expired/recalled/in_transit` · `on_hand_quantity` BIGINT CK `>= 0` · `reserved_quantity` BIGINT CK `>= 0 AND <= on_hand_quantity`, CK `reserved = 0 unless sellable` · `version` BIGINT default 1 CK `> 0` · timestamps.
Unique: `(organization_id, id)`, `(organization_id, id, batch_id)`, `(organization_id, warehouse_id, batch_id, condition)`.

#### `inventory_movements` — append-only stock ledger
`id` PK · `organization_id` · `branch_id` FK→branches composite · `warehouse_id` FK→warehouses composite · `batch_id` FK→inventory_batch_identities composite · `condition` (same enum) · `movement_kind` CK `receipt/sale_consumption/sale_return/purchase_return/adjustment_increase/adjustment_decrease/damage/expiry_write_off/transfer_dispatch/transfer_receipt/transfer_loss/opening_balance/correction/reversal` · `quantity_delta` BIGINT CK `<> 0` · `quantity_after` BIGINT CK `>= 0` · `balance_version` BIGINT · `operation_id` / `operation_line_id` / `line_number` · `source_module` CK `purchase/sale/inventory/adjustment/transfer/stock_count` · `source_type` / `source_id` · `value_delta_minor` BIGINT / `currency_code` CHAR(3) CK `BDT` if value present · `performed_by` FK→users RESTRICT · `occurred_at` · `reversal_of_movement_id` FK→inventory_movements self SET NULL · `reason` · `created_at`.
Unique: `(organization_id, operation_id, operation_line_id)`, `(organization_id, operation_id, line_number)`, `(organization_id, id)`. Immutable (trigger `inventory_reject_immutable_change`).

#### `inventory_reservations` — holds stock for active operations
`id` PK · `organization_id` · `branch_id` · `warehouse_id` FK→warehouses composite · `operation_id` · `owner_type` CK `sale/checkout/order` · `owner_id` · `status` CK `active/consumed/released/expired/cancelled` default `active` · `expires_at` NOT NULL · `consumed_at` / `released_at` / `cancelled_at` · `created_by` FK→users RESTRICT · `version` BIGINT · timestamps.
Unique: `(organization_id, operation_id)`, `(organization_id, id)`. Lifecycle CK matching status ↔ timestamps.

#### `inventory_reservation_lines` — per-balance reservations
`id` PK · `organization_id` · `reservation_id` FK→inventory_reservations composite · `balance_id` FK→inventory_balances `(organization_id, id, batch_id)` · `batch_id` FK→inventory_batch_identities composite · `line_number` CK `> 0` · `reserved_quantity` BIGINT CK `> 0` · `consumed_quantity` / `released_quantity` BIGINT CK `>= 0` · `balance_version` · timestamps. Unique `(organization_id, reservation_id, line_number)`. CK `consumed + released <= reserved`.

#### `inventory_cost_layers` — FIFO cost layers
`id` PK · `organization_id` · `branch_id` · `warehouse_id` FK→warehouses composite · `batch_id` FK→inventory_batch_identities composite · `origin` CK `purchase/opening_balance/adjustment/transfer` · `origin_operation_id` / `origin_operation_line_id` · `original_quantity` BIGINT CK `> 0` · `remaining_quantity` BIGINT CK `>= 0 AND <= original` · `unit_cost_minor` BIGINT CK `>= 0` · `currency_code` CHAR(3) CK `BDT` · `acquired_at` · `created_at`. No `version` or `updated_at` column. Unique `(organization_id, id)`, `(organization_id, origin_operation_id, origin_operation_line_id)`.

#### `inventory_cost_allocations` — append-only layer consumption
`id` PK · `organization_id` · `cost_layer_id` FK→inventory_cost_layers composite · `movement_id` FK→inventory_movements composite · `operation_id` / `operation_line_id` · `allocation_kind` CK `sale/sale_return/purchase_return/write_off/transfer/adjustment` · `allocated_quantity` BIGINT CK `> 0` · `allocated_value_minor` BIGINT CK `>= 0` · `currency_code` CK `BDT` · `allocated_at`. Immutable. Unique `(organization_id, operation_id, operation_line_id, cost_layer_id, allocation_kind)`.

#### `inventory_adjustments` — approved adjustment operations
`id` PK · `organization_id` · `branch_id` · `warehouse_id` FK→warehouses composite · `operation_id` · `adjustment_no` VARCHAR(40) · `adjustment_kind` CK `count_variance/damage/expiry_write_off/opening_balance/correction/other_approved` · `status` CK `draft/submitted/approved/rejected/posted/cancelled` default `draft` · `reason` · `evidence_ref` · `requested_by` / `approved_by` / `rejected_by` / `posted_by` / `cancelled_by` FK→users ON DELETE RESTRICT · corresponding `*_at` · `reject_reason` · `version` BIGINT · timestamps.
Unique: `(organization_id, operation_id)`, `(organization_id, adjustment_no)`, `(organization_id, id)`. Lifecycle CKs ensure approver/posted/rejected actor+timestamp.

#### `inventory_adjustment_lines` — per-batch adjustment lines
`id` PK · `organization_id` · `adjustment_id` FK→inventory_adjustments composite · `line_number` CK `> 0` · `batch_id` FK→inventory_batch_identities composite · `condition` (enum) · `quantity_delta` BIGINT CK `<> 0` · `expected_balance_version` BIGINT · `reason` · `evidence_ref` · `unit_cost_minor` BIGINT CK `>= 0` / `currency_code` CK `BDT` if set · timestamps. Unique `(organization_id, adjustment_id, line_number)`.

#### `inventory_transfers` — normalized branch-to-branch transfers
`id` PK · `organization_id` FK→organizations RESTRICT · `operation_id` · `transfer_no` · `from_branch_id` / `from_warehouse_id` / `to_branch_id` / `to_warehouse_id` FK→warehouses composite · `status` CK `draft/approved/dispatched/partially_received/received/cancelled` default `draft` · `requested_by` / `approved_by` / `dispatched_by` / `received_by` / `cancelled_by` FK→users · `requested_at` / `approved_at` / `dispatched_at` / `received_at` / `cancelled_at` · `notes` · `version` BIGINT · timestamps.
CK: `from_warehouse_id <> to_warehouse_id`; dispatched stages require `dispatched_by`+`dispatched_at`. Unique `(organization_id, operation_id)`, `(organization_id, transfer_no)`, `(organization_id, id)`.

#### `inventory_transfer_lines` — per-line transfer
`id` PK · `organization_id` · `transfer_id` FK→inventory_transfers composite · `line_number` CK `> 0` · `variant_id` FK→medicine_variants RESTRICT · `batch_id` FK→inventory_batch_identities composite · `requested_quantity` BIGINT CK `> 0` · `dispatched_quantity` / `received_quantity` / `lost_quantity` BIGINT CK `>= 0` · `status` CK `pending/dispatched/partially_received/received/disputed/resolved` · `currency_code` CK `BDT` if set · `notes` · timestamps. Unique `(organization_id, transfer_id, line_number)`. CK `dispatched <= requested`, `received + lost <= dispatched`.

#### `inventory_recalls` — recall/block batches
`id` PK · `organization_id` FK→organizations RESTRICT · nullable `variant_id` FK→medicine_variants RESTRICT · nullable `batch_id` FK→inventory_batch_identities (organization,id) RESTRICT · `recall_no` VARCHAR(40) · `status` CK `active/closed` default `active` · `reason` · `source_ref` / `evidence_ref` · `effective_at` · `activated_by` FK→users RESTRICT · `activated_at` · `closed_by` / `closed_at` / `close_reason` · `version` BIGINT · timestamps. CK: at least one of variant or batch is required; active requires closed_* NULL; closed requires them NOT NULL. Unique `(organization_id, recall_no)`, `(organization_id, id)`.

#### `inventory_stock_counts` — physical count operations
`id` PK · `organization_id` · `branch_id` · `warehouse_id` FK→warehouses composite · `count_no` VARCHAR(40) · `status` CK `draft/counting/submitted/approved/posted/cancelled` default `draft` · `cutoff_strategy` CK `version_snapshot/freeze` default `version_snapshot` · `opened_by` FK→users RESTRICT · `opened_at` · `submitted_by/approved_by/posted_by/cancelled_by` FK→users · corresponding timestamps · `notes` · `version` BIGINT · timestamps. Unique `(organization_id, count_no)`, `(organization_id, id)`. Lifecycle CKs for submitted/approved/posted actors.

#### `inventory_stock_count_lines` — per-balance count lines
`id` PK · `organization_id` · `stock_count_id` FK→inventory_stock_counts composite · `line_number` CK `> 0` · `balance_id` FK→inventory_balances composite · `batch_id` FK→inventory_batch_identities composite · `condition` (enum) · `expected_quantity` BIGINT CK `>= 0` · `observed_quantity` BIGINT CK `>= 0` (nullable) · `expected_balance_version` BIGINT CK `> 0` · `observed_by` FK→users · `observed_at` · `variance` BIGINT default 0 · `reason` / `evidence_ref` · timestamps. Unique `(organization_id, stock_count_id, line_number)` and `(organization_id, stock_count_id, balance_id)`. CK observed ⇒ observed_by + observed_at set.

#### `inventory_reorder_policies` — per-warehouse variant reorder rules
`id` PK · `organization_id` · `branch_id` · `warehouse_id` FK→warehouses composite · `variant_id` FK→medicine_variants RESTRICT · `minimum_quantity` BIGINT CK `>= 0` · `target_quantity` BIGINT CK `>= minimum` · `safety_quantity` BIGINT CK `>= 0` · `lead_time_days` INTEGER CK `0..365` · `is_active` default TRUE · `effective_from` DATE default `CURRENT_DATE` · `effective_to` DATE CK `>= effective_from` · `version` BIGINT · timestamps. Unique `(organization_id, warehouse_id, variant_id)`.

---

## 7. Purchasing

### `purchases`
`id` PK · `organization_id` FK→organizations CASCADE · `branch_id` FK→branches CASCADE · `supplier_id` FK→suppliers (tenant composite since 000036) · `purchase_no` VARCHAR(40) unique partial · `reference_no` VARCHAR(80) · `status` CK `draft/pending_approval/approved/rejected/dispatched/partially_received/received/completed/cancelled` default `draft` · `payment_status` CK `unpaid/partial/paid` default `unpaid` · `subtotal` / `discount_amount` / `tax_amount` / `other_charges` / `total_amount` / `paid_amount` / `due_amount` NUMERIC(15,4) default 0 · `requested_by` FK→users RESTRICT · `approved_by` / `rejected_by` FK→users SET NULL · `approved_at` / `rejected_at` / `received_at` / `expected_delivery_at` / `completed_at` · `rejection_reason` · `notes` · timestamps · soft delete. Indexes on supplier/branch/status/payment.

### `purchase_items` — **1:N (purchases)**
`id` PK · `purchase_id` FK→purchases CASCADE · `medicine_id` FK→medicines RESTRICT · `variant_id` FK→medicine_variants SET NULL · `batch_no` · `mfg_date` / `expiry_date` DATE · `quantity_ordered` / `quantity_received` INTEGER · `unit_cost` / `line_total` NUMERIC(15,4) · `discount_percent` / `tax_rate_percent` NUMERIC(6,3) default 0 · timestamps · soft delete.

### `purchase_payments` — **1:N (purchases)**
`id` PK · `purchase_id` FK→purchases CASCADE · `payment_no` unique partial · `amount` NUMERIC(15,4) · `method` CK `cash/bank/mobile/cheque/adjustment` · `reference_no` · `paid_on` default `now()` · `paid_by` FK→users RESTRICT · `notes` · timestamps · soft delete.

### `purchase_receipts` — **1:N (purchases)**
`id` PK · `purchase_id` FK→purchases CASCADE · `receipt_no` unique partial · `delivery_challan_no` · `received_by` FK→users RESTRICT · `received_at` default `now()` · `notes` · timestamps · soft delete.

---

## 8. Sales, Customers, Coupons/Offers

### `customers` — **tenant-scoped (added 000034)**
| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| organization_id | UUID | FK→organizations CASCADE |
| code | VARCHAR(40) | unique partial (org, code) |
| name | VARCHAR(200) | NOT NULL |
| phone / email / address / city | text | |
| date_of_birth / gender | DATE / VARCHAR(10) | gender CK `male/female/other/unknown` |
| blood_group | VARCHAR(4) | |
| loyalty_points | INTEGER | default 0 |
| credit_limit / current_due | NUMERIC(15,4) | default 0 |
| notes | TEXT | |
| is_active | BOOLEAN | default TRUE |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |
| version | BIGINT | default 1 CK `> 0` |
| created_by / updated_by | UUID | FK→users SET NULL |

CK: `deleted_at IS NULL OR is_active = false`. Indexes: org+active+created, org+phone, org+email. Unique `(organization_id, id)`.

### `customer_branch_visibility` — **N:M (customers ↔ branches)**
`(organization_id, customer_id)` FK→customers (org,id) CASCADE · `(organization_id, branch_id)` FK→branches (org,id) CASCADE; PK `(customer_id, branch_id)`; `created_at`, `created_by` FK→users. Index on org/branch/customer.

### `customer_consents` — **1:N (customers)**
`id` PK · `organization_id` · `customer_id` FK→customers (org,id) CASCADE · `purpose` / `channel` VARCHAR(50) · `decision` CK `granted/withdrawn` · `evidence` VARCHAR(255) · `expires_at` · `actor_id` FK→users · `recorded_at`. Index on (org, customer, purpose, channel, recorded_at DESC).

### `customer_code_counters` — **1:1 (organizations)**
`organization_id` PK FK→organizations CASCADE · `last_value` BIGINT default 0 CK `>= 0` · `updated_at`.

### `sales`
`id` PK · `organization_id` FK→organizations CASCADE · `branch_id` FK→branches CASCADE · `warehouse_id` FK→warehouses SET NULL · `invoice_no` VARCHAR(40) unique partial · `cashier_id` FK→users RESTRICT · `customer_id` FK→customers SET NULL · `sale_type` CK `retail/wholesale/online` default `retail` · `status` CK `completed/partially_refunded/refunded/cancelled` default `completed` · `payment_status` CK `unpaid/partial/paid` default `paid` · `subtotal` / `discount_amount` / `tax_amount` / `other_charge_amount` / `coupon_amount` / `total_amount` / `paid_amount` / `change_amount` NUMERIC(15,4) default 0 · `discount_type` CK `percent/flat` (nullable) · `other_charge_type` CK `percent/flat` (nullable) · `coupon_id` · `prescription_ref` · `notes` · `sold_at` default `now()` · timestamps · soft delete.

### `sale_items` — **1:N (sales)**
`id` PK · `sale_id` FK→sales CASCADE · `medicine_id` FK→medicines RESTRICT · `variant_id` FK→medicine_variants SET NULL · `batch_id` FK→inventory_batches RESTRICT · `batch_no` · `pack_type` CK `unit/strip` · `quantity` INTEGER · `unit_price` / `cost_price` / `discount_amount` / `tax_amount` / `line_total` NUMERIC(15,4) · timestamps · soft delete.

### `sale_payments` — **1:N (sales)**
`id` PK · `sale_id` FK→sales CASCADE · `payment_no` unique partial · `amount` NUMERIC(15,4) · `method` CK `cash/card/mobile/bank/mixed` · `reference_no` · `paid_at` default `now()` · timestamps · soft delete.

### `sales_returns` — **1:N (sales)**
`id` PK · `sale_id` FK→sales CASCADE · `return_no` unique partial · `reason` TEXT NOT NULL · `refund_amount` NUMERIC(15,4) · `refund_method` CK `cash/store_credit/bank` · `processed_by` FK→users RESTRICT · `processed_at` default `now()` · `notes` · timestamps · soft delete.

### `sales_return_items` — **1:N (sales_returns)**
`id` PK · `sales_return_id` FK→sales_returns CASCADE · `sale_item_id` FK→sale_items RESTRICT · `medicine_id` FK→medicines RESTRICT · `batch_id` FK→inventory_batches RESTRICT · `batch_no` · `quantity` INTEGER · `return_price` NUMERIC(15,4) · `restockable` BOOLEAN default TRUE · timestamps · soft delete.

### `coupons`
`id` PK · `organization_id` FK→organizations CASCADE · `code` VARCHAR(80) · `name` VARCHAR(200) · `description` · `discount_type` CK `percent/flat` · `discount_value` NUMERIC(15,4) · `min_purchase_amount` / `max_discount_amount` NUMERIC(15,4) · `valid_from` / `valid_to` TIMESTAMPTZ · `usage_limit` INTEGER · `usage_count` INTEGER default 0 · `per_customer_limit` INTEGER · `is_active` default TRUE · timestamps · soft delete. Unique `(organization_id, code)` partial.

### `offers`
`id` PK · `organization_id` FK→organizations CASCADE · `name` VARCHAR(200) · `offer_type` CK `bogo/percent_off/flat_off/bundle` · `config` JSONB default `{}` · `valid_from` / `valid_to` TIMESTAMPTZ · `is_active` default TRUE · timestamps · soft delete.

### `coupon_redemptions` — **N:M (coupons ↔ sales)**
`id` PK · `coupon_id` FK→coupons CASCADE · `sale_id` FK→sales CASCADE · `customer_id` FK→customers SET NULL · `discount_amount` NUMERIC(15,4) · `redeemed_at` default `now()` · timestamps · soft delete. Unique `(coupon_id, sale_id)`.

---

## 9. Ledger / Accounting (renamed in 000027 to `ledger_*`)

### `ledger_accounts` (was `chart_of_accounts`)
| Column | Type | Constraints |
|---|---|---|
| id | UUID | PK |
| organization_id | UUID | FK→organizations RESTRICT |
| code | VARCHAR(40) | NOT NULL |
| name | VARCHAR(200) | NOT NULL |
| account_type | VARCHAR(30) | CK `asset/liability/equity/revenue/expense` |
| sub_type | VARCHAR(30) | |
| parent_id | UUID | FK→ledger_accounts (org,id) SET NULL |
| normal_side | VARCHAR(10) | CK `debit/credit` |
| is_system | BOOLEAN | default FALSE |
| is_active | BOOLEAN | default TRUE |
| is_postable | BOOLEAN | default TRUE (added 000027) |
| is_control_account | BOOLEAN | default FALSE (added 000035) |
| control_account_kind | VARCHAR(40) | CK paired with is_control_account |
| deactivation_reason | VARCHAR(500) | |
| version | BIGINT | default 1 |
| description | TEXT | |
| created_at / updated_at | TIMESTAMPTZ | |
| deleted_at | TIMESTAMPTZ | soft delete |

CKs: control-account pairing; `normal_side` matches `account_type` (asset/expense→debit; liability/equity/revenue→credit). Unique `(organization_id, id)`, `(organization_id, code)` partial.

### `ledger_periods` — fiscal periods
`id` PK · `organization_id` FK→organizations RESTRICT · `name` VARCHAR(100) · `start_date` / `end_date` DATE CK `start <= end` · `status` CK `open/closed` default `open` · `closed_at` / `closed_by` FK→users / `closed_reason` · `reopened_at` / `reopened_by` FK→users / `reopened_reason` · `version` BIGINT · timestamps · soft delete.
EXCLUDE gist on `(organization_id, daterange(start_date, end_date, '[]'))` — no overlapping periods per org. CK: closed ⇒ closed_at set.

### `ledger_journals` (was `journals`)
`id` PK · `organization_id` FK→organizations RESTRICT · `branch_id` FK→branches (org,id) SET NULL · `journal_no` VARCHAR(40) · `journal_date` TIMESTAMPTZ · `source_module` CK `manual/sale/purchase/payment/adjustment/inventory/sale_return/purchase_payment/sale_payment/warehouse_transfer/inventory_adjustment/inventory_expiry` (added 000035) · `source_id` UUID · `description` TEXT · `total_debit_minor` / `total_credit_minor` BIGINT (poisha) CK `>= 0` · `posted_by` FK→users · `posted_at` · `is_reversed` BOOLEAN · `reversed_by_journal_id` FK→ledger_journals (org,id) SET NULL · `reversal_of_journal_id` FK→ledger_journals (org,id) SET NULL · `status` CK `draft/posted/reversed` default `draft` · `idempotency_key` VARCHAR(200) · `period_id` FK→ledger_periods (org,id) NOT NULL · `currency_code` CHAR(3) default `BDT` · `posting_rule_code` VARCHAR(80) · `posting_rule_version` BIGINT · `version` BIGINT · timestamps · soft delete.
Unique `(organization_id, id)`, `(organization_id, journal_no)` partial, `(organization_id, idempotency_key)` partial, `(organization_id, reversal_of_journal_id)` partial. CK: posted/reversed require posted_by+posted_at; draft requires NULLs; no self-reversal.

### `ledger_lines` (was `journal_lines`)
`id` PK · `organization_id` (set from journal) · `journal_id` FK→ledger_journals (org,id) CASCADE · `account_id` FK→ledger_accounts (org,id) RESTRICT · `branch_id` FK→branches (org,id) SET NULL · `debit_minor` / `credit_minor` BIGINT CK `>= 0` · CK exactly one of debit/credit > 0 · `description` · `line_order` CK `>= 0` · `party_type` CK `customer/supplier` · `party_id` (paired with party_type) · timestamps · soft delete. Unique `(organization_id, journal_id, line_order)`.

### `ledger_account_balances` (was `account_balances`)
`id` PK · `organization_id` · `branch_id` FK→branches (org,id) SET NULL · `account_id` FK→ledger_accounts (org,id) RESTRICT · `period_year` INTEGER · `period_month` INTEGER CK `1..12` · `opening_debit_minor` / `opening_credit_minor` / `debit_amount_minor` / `credit_amount_minor` / `closing_debit_minor` / `closing_credit_minor` BIGINT · timestamps · soft delete. Unique `(organization_id, branch_id, account_id, period_year, period_month)`.

### `ledger_source_postings`
`id` PK · `organization_id` · `source_type` CK (same list as journals.source_module) · `source_operation_id` · `posting_kind` CK `recognition/cogs/payment/settlement/inventory_accrual/payable_recognition/receivable_recognition/write_off/stock_shortage/purchase_return/sale_return/opening_balance/reversal` · `journal_id` FK→ledger_journals (org,id) RESTRICT · `payload_hash` CHAR(64) hex · `created_at`. Immutable. Unique `(organization_id, source_type, source_operation_id, posting_kind)`.

### `ledger_subledger_accounts`
`id` PK · `organization_id` FK→organizations RESTRICT · `party_type` CK `customer/supplier` · `party_id` · `currency_code` CHAR(3) default `BDT` · `is_active` default TRUE · `version` BIGINT · timestamps · soft delete. Unique `(organization_id, id)`, `(organization_id, party_type, party_id, currency_code)`. `credit_limit_minor` CK `>= 0` (added 000035).

### `ledger_subledger_balances`
`id` PK · `organization_id` · `subledger_account_id` FK→ledger_subledger_accounts (org,id) RESTRICT · `outstanding_minor` BIGINT CK `>= 0` · `reserved_minor` BIGINT CK `>= 0` · `version` BIGINT · `updated_at`. Unique `(organization_id, subledger_account_id)`.

### `ledger_posting_rule_versions`
`id` PK · `organization_id` FK→organizations RESTRICT · `rule_code` VARCHAR(80) · `version` BIGINT CK `> 0` · `effective_from` / `effective_to` DATE CK `effective_from <= effective_to` · `mapping` JSONB · `status` CK `draft/active/deactivated` default `draft` · `approved_by` FK→users · `approved_at` · timestamps · soft delete. Unique `(organization_id, id)`, `(organization_id, rule_code, version)`.

### `ledger_balance_snapshots`
`id` PK · `organization_id` FK→organizations RESTRICT · `account_id` FK→ledger_accounts (org,id) RESTRICT · `branch_id` FK→branches (org,id) SET NULL · `period_id` FK→ledger_periods (org,id) RESTRICT · `debit_total_minor` / `credit_total_minor` BIGINT CK `>= 0` · `as_of` TIMESTAMPTZ · `generation` BIGINT default 1 CK `> 0` · `generated_at`. Unique partial on `(organization_id, account_id, period_id, generation)` (branch NULL) and `(organization_id, account_id, period_id, branch_id, generation)` (branch NOT NULL).

### `ledger_reconciliation_runs`
`id` PK · `organization_id` FK→organizations RESTRICT · `kind` VARCHAR(40) · `window_start` / `window_end` TIMESTAMPTZ CK `start <= end` · `status` CK `running/completed/failed` · `mismatch_count` INTEGER CK `>= 0` · `started_at` / `completed_at` · `evidence_ref` TEXT · `created_by` FK→users. CK: running ⇒ completed_at NULL; completed/failed ⇒ completed_at set. Unique `(organization_id, id)`.

### `ledger_reconciliation_exceptions`
`id` PK · `organization_id` · `run_id` FK→ledger_reconciliation_runs (org,id) RESTRICT · `exception_code` VARCHAR(80) · `source_ref` VARCHAR(500) · `expected_value` / `actual_value` NUMERIC(30,4) · `difference_minor` BIGINT · `status` CK `open/investigating/resolved/dismissed` default `open` · `resolution_reason` TEXT · `resolved_by` FK→users · `resolved_at` · `detected_at` default `now()`. CK: open ⇒ resolution fields NULL; non-open ⇒ may be set.

### `targets` — sales/financial goals
`id` PK · `organization_id` FK→organizations CASCADE · `branch_id` FK→branches SET NULL · `name` VARCHAR(200) · `target_type` CK `revenue/units/profit` · `scope` CK `org/branch` · `period_type` CK `monthly/quarterly/yearly` · `period_year` INTEGER · `period_month` INTEGER CK `1..12` · `period_quarter` INTEGER CK `1..4` · `amount` NUMERIC(15,4) · `created_by` FK→users RESTRICT · `notes` · timestamps · soft delete.

### `target_progress` — **1:N (targets)**
`id` PK · `target_id` FK→targets CASCADE · `achieved_amount` NUMERIC(15,4) default 0 · `achieved_percent` NUMERIC(6,3) default 0 · `as_of_date` TIMESTAMPTZ default `now()` · timestamps · soft delete. Unique `(target_id, as_of_date)`.

---

## 10. Audit

### `audit_logs` — **range-partitioned by `created_at` (monthly) + `audit_logs_default`**
`id` UUID · `created_at` TIMESTAMPTZ · PK `(id, created_at)` · `organization_id` / `branch_id` / `user_id` UUID · `role_name` VARCHAR(80) · `session_id` UUID · `request_id` VARCHAR(80) · `module` VARCHAR(60) · `action` VARCHAR(40) · `entity_type` VARCHAR(60) · `entity_id` UUID · `ip` INET · `browser` / `os` / `device` / `location` / `user_agent` · `details` / `before_data` / `after_data` JSONB · `outcome` CK `success/failure` · `error_code` VARCHAR(40) · `duration_ms` INTEGER. Append-only (`prevent_write` trigger). Timeline/trgm indexes.

### `audit_log_archive`
Same shape as `audit_logs` (LIKE ... INCLUDING ALL) with PK `(id)`; append-only; indexes on created_at/org/user.

---

## 11. Notifications

### `notifications` (replaces legacy 000012)
`id` PK · `organization_id` FK→organizations · `branch_id` FK→branches (org,id) SET NULL · `event_id` UUID · `source_module` CK `[a-z][a-z0-9_]*` · `source_event_type` / `source_aggregate_type` CK · `source_aggregate_id` UUID · `source_aggregate_version` BIGINT · `type` VARCHAR(128) · `priority` CK `low/normal/high/critical` · `title` TEXT CK `<=200` · `message` TEXT CK `<=2000` · `data` JSONB object default `{}` · `action_url` TEXT CK internal path (no `..`) · `created_by_user_id` FK→users (org,id) · `content_version` INTEGER default 1 · `created_at` TIMESTAMPTZ · `expires_at` TIMESTAMPTZ CK `> created_at`. Unique `(organization_id, id)`, `(organization_id, event_id, type)` partial on event_id. Index org+created, org+branch+created.

### `notification_recipients` — **N:M (notifications ↔ users)**
`id` PK · `organization_id` · `notification_id` FK→notifications (org,id) CASCADE · `user_id` FK→users (org,id) · `read_at` / `dismissed_at` TIMESTAMPTZ · `created_at`. Unique `(organization_id, notification_id, user_id)`. Partial index on unread recipients.

### `notification_event_receipts` — consumer dedup
PK `(organization_id, consumer_name, event_id)` · `event_type` · `processed_at` default `now()` · `result` CK `created/suppressed/ignored` · nullable `notification_id` FK→notifications (org,id) · `payload_hash` TEXT.

### `notification_broadcasts`
`id` PK · `organization_id` · `creator_user_id` FK→users (org,id) · `scope` CK `org/branch/role/user` · `target_id` · `title` CK `<=200` · `message` CK `<=2000` · `priority` CK `low/normal/high/critical` default `normal` · `action_url` · `status` CK `pending/processing/completed/partial/failed/cancelled` default `pending` · `requested_at` / `started_at` / `finished_at` · `audience_count` / `inserted_count` / `suppressed_count` / `failed_count` INTEGER default 0 CK `>= 0` · `idempotency_key` VARCHAR(255) · `request_hash` VARCHAR(64) · `failure_code` VARCHAR(48) · timestamps. Unique `(organization_id, id)`, `(organization_id, idempotency_key)`.

### `notification_broadcast_batches` — **1:N (broadcasts)**
`id` PK · `organization_id` · `broadcast_id` FK→notification_broadcasts (org,id) CASCADE · `batch_number` CK `> 0` · `status` CK `pending/processing/completed/retry/failed/cancelled` default `pending` · `lease_owner` / `lease_until` / `lease_generation` · `attempt_count` CK `>= 0` · `next_attempt_at` default `now()` · `last_error_code` VARCHAR(48) · timestamps. Unique `(organization_id, broadcast_id, batch_number)`.

### `notification_preferences`
`id` PK · `organization_id` · `user_id` FK→users (org,id) · `category` VARCHAR(128) · `channel` VARCHAR(32) default `in_app` · `enabled` BOOLEAN default true · `version` INTEGER default 1 CK `> 0` · `updated_at`. Unique `(organization_id, user_id, category, channel)`.

### `category_policies` — category policy catalog
`category` VARCHAR(128) PK · `owner_module` CK `[a-z][a-z0-9_]*` · `default_priority` CK `low/normal/high/critical` default `normal` · `mandatory` BOOLEAN default false · `preference_policy` CK `configurable/mandatory_only` default `configurable` · `content_version` INTEGER default 1 · `created_at` / `updated_at`. Seeded with inventory/purchase/sale/ledger/report/ai/system categories.

> Legacy `notification_reads` and original `notifications` are archived as `notification_reads_legacy_000012` / `notifications_legacy_000012`.

---

## 12. Settings (typed, versioned)

### `system_settings` (legacy, retained for rollback; values copied to typed tables)
`id` PK · `organization_id` FK→organizations CASCADE (nullable = global) · `key` VARCHAR(120) · `value` TEXT NOT NULL · `value_type` CK `string/int/bool/json/float` · `description` · `is_sensitive` · `updated_by` FK→users SET NULL · timestamps · soft delete. Unique `(organization_id, key)`; PostgreSQL permits multiple rows with the same key when `organization_id IS NULL`.

### `feature_flags` (legacy, retained)
`id` PK · `organization_id` FK→organizations CASCADE (nullable = global) · `key` VARCHAR(120) · `enabled` BOOLEAN default false · `description` · `target_scope` JSONB · `updated_by` FK→users SET NULL · timestamps · soft delete. Unique `(organization_id, key)`; PostgreSQL permits multiple rows with the same key when `organization_id IS NULL`.

### `setting_definitions`
`id` PK · `key` VARCHAR(120) UNIQUE · `value_type` CK `string/integer/boolean/float/json` · `schema_version` INTEGER default 1 CK `> 0` · `default_value` JSONB · `allowed_scopes` TEXT[] CK non-empty and subset of `system/organization` · `description` · `is_sensitive` · `secret_reference_only` · `validator_key` · `status` CK `active/deprecated` default `deprecated` · timestamps · soft delete.

### `system_setting_values` — **1:1 with definition (system scope)**
`id` PK · `key` FK→`setting_definitions(key)` RESTRICT · `value` JSONB NOT NULL · `version` BIGINT default 1 CK `>= 1` · `updated_by` FK→users · timestamps · soft delete. Unique `(key)` partial live.

### `organization_setting_values` — **N:1 definitions, 1:1 per org**
`id` PK · `organization_id` FK→organizations CASCADE · `key` FK→`setting_definitions(key)` RESTRICT · `value` JSONB NOT NULL · `version` BIGINT default 1 CK `>= 1` · `updated_by` FK→users · timestamps · soft delete. Unique `(organization_id, key)` partial live.

### `setting_revisions` — **append-only audit**
`id` PK · `key` FK→`setting_definitions(key)` RESTRICT · `scope` CK `system/organization` · `organization_id` (nullable, audit snapshot) · `version` BIGINT CK `>= 1` · `schema_version` INTEGER CK `> 0` · `actor_id` FK→users · `change_reason` VARCHAR(500) · `correlation_id` VARCHAR(512) · `previous_value` / `new_value` JSONB · `values_redacted` BOOLEAN default false · `changed_at` TIMESTAMPTZ default `now()`. CK: system ⇒ org NULL; organization ⇒ org NOT NULL. Immutable (trigger rejects UPDATE/DELETE). Index on key/scope/org/changed_at and actor/changed_at.

---

## 13. Backup

### `system_backup_runs`
`id` PK · `backup_type` CK `full` · `status` CK `queued/in_progress/succeeded/failed/cancelled/expired` · `trigger` CK `manual/scheduled` · `triggered_by` FK→users SET NULL · `reason` · `started_at` / `finished_at` · `size_bytes` BIGINT CK `>= 0` · `sha256` CHAR(64) hex · `storage_provider` / `storage_ref` / `manifest_ref` · `encryption_algorithm` / `encryption_key_id` · `wrapped_dek` BYTEA · `encryption_format_version` INTEGER CK `> 0` · `postgres_version` / `pg_dump_version` · `schema_version` BIGINT CK `>= 0` · `latest_verification_status` CK `queued/in_progress/succeeded/failed/unavailable` default `unavailable` · `verified_at` · `expires_at` · `legal_hold` default false · `artifact_deleted_at` · `error_code` / `error_message` · `attempt_count` CK `>= 0` default 0 · `lease_generation` CK `>= 0` default 0 · `lease_owner` / `lease_expires_at` · timestamps · soft delete.
CKs: succeeded ⇒ started/finished/size/sha/storage/encryption/wrapped_dek/format present; queued/in_progress ⇒ all artifact fields NULL; verified_at ⇒ latest status succeeded; artifact_deleted ⇒ status succeeded. Unique partial `(backup_type)` where active/in-progress.

### `system_backup_verifications` — **1:N (backup runs)**
`id` PK · `backup_id` FK→system_backup_runs RESTRICT · `verification_type` CK `integrity/restore_drill` · `status` CK `queued/in_progress/succeeded/failed/unavailable` · `started_at` / `finished_at` · `checksum_ok` / `decrypt_ok` / `restore_ok` BOOLEAN · `schema_version_expected` / `schema_version_restored` BIGINT CK `>= 0` · `sanity_check_summary` JSONB object · `measured_recovery_point` TIMESTAMPTZ · `measured_restore_time_ms` BIGINT CK `>= 0` · `scratch_target_id` / `cleanup_completed_at` · `error_code` / `error_message` · `worker_version` · `created_at`. Immutable once completed (`finished_at IS NOT NULL` ⇒ no update/delete).

---

## 14. Reports

### `report_jobs`
`id` PK · `organization_id` FK→organizations RESTRICT · `requested_by` FK→users RESTRICT · `report_code` TEXT NOT NULL (non-empty) · `definition_version` INTEGER CK `> 0` · `format` CK `csv/xlsx/pdf` · `normalized_filters` JSONB object · `filters_hash` BYTEA · `scope_snapshot` JSONB object · `scope_hash` BYTEA · `status` CK `queued/running/retry_wait/cancel_requested/succeeded/failed/cancelled` · `priority` SMALLINT default 0 CK `>= 0` · `available_at` default `now()` · `request_hash` BYTEA · `attempt_count` CK `>= 0` · `max_attempts` CK `> 0` · `queued_at` default `now()` · `started_at` / `completed_at` / `cancel_requested_at` · `lease_owner` / `lease_until` / `lease_generation` CK `>= 0` · `heartbeat_at` · `failure_code` VARCHAR(64) / `failure_message_safe` · `created_at` / `updated_at` · `version` BIGINT default 1 CK `> 0`.
CKs: lease state tied to status; terminal states have completed_at (and queued/running/retry_wait/cancel_requested do not). Unique `(organization_id, id)`. Trigger bumps `updated_at` and `version`.

### `report_idempotency` — **N:1 jobs**
No declared primary key · `organization_id` · `requested_by` FK→users RESTRICT · `key_hmac` TEXT · `hmac_key_version` INTEGER CK `> 0` · `request_hash` BYTEA · `job_id` nullable FK→report_jobs (org,id) RESTRICT · `created_at` · `expires_at`. Unique `(organization_id, requested_by, key_hmac)`.

### `report_artifacts` — **N:1 jobs, one artifact per job/format**
`id` PK · `organization_id` FK→organizations RESTRICT · `job_id` FK→report_jobs (org,id) CASCADE · `format` CK `csv/xlsx/pdf` · `storage_provider` / `storage_object_key` / `mime_type` / `file_name_safe` TEXT NOT NULL · `size_bytes` BIGINT CK `>= 0` · `checksum_sha256` TEXT (64 hex) · `encryption_key_ref` · `status` CK `staging/available/revoked/deleting/deleted/corrupt/expired` · `created_at` · `expires_at` TIMESTAMPTZ · `deleted_at`. Unique `(organization_id, job_id, format)`.

### `report_run_provenance` — **at most 1:1 jobs**
`id` PK · `organization_id` · `job_id` FK→report_jobs (org,id) CASCADE · `definition_version` INTEGER CK `> 0` · `renderer_version` TEXT NOT NULL · `normalized_request_hash` BYTEA · `scope_snapshot` JSONB object · `source_watermarks` JSONB object default `{}` · `data_as_of` TIMESTAMPTZ · `consistency_mode` CK `repeatable_read/snapshot/best_effort` · `timezone` TEXT NOT NULL · `resolved_from` / `resolved_to` TIMESTAMPTZ · `row_count` BIGINT CK `>= 0` · `warning_codes` TEXT[] default `{}` · `completeness` CK `complete/partial/degraded` · `checksum_sha256` TEXT (64 hex) · `generated_at`. Unique `(organization_id, job_id)`.

### `report_job_attempts` — **N:1 jobs, attempt history**
`id` PK · `organization_id` · `job_id` FK→report_jobs (org,id) CASCADE · `attempt_number` INTEGER CK `> 0` · `lease_generation` BIGINT CK `>= 0` · `task_id` TEXT NOT NULL · `correlation_id` TEXT · `worker_identity` · `started_at` default `now()` · `ended_at` · `outcome_class` CK `succeeded/failed/cancelled/retried` · `safe_error_code` VARCHAR(64) / `safe_error_message` · `retry_delay_ms` BIGINT CK `>= 0` · `created_at`. Unique `(organization_id, job_id, attempt_number)`. No database immutability trigger.

---

## 15. AI / Machine Learning

> 000013's old `ai_forecasts` was renamed `ai_forecasts_legacy_013`; 000031 introduces the current run/snapshot/forecast/recommendation model.

### `ai_model_definitions`
`id` PK · `code` TEXT · `version` TEXT · `capability` CK `demand/restock/business_summary/product_mix/expiry_risk` · `provider_key` TEXT · `model_name` TEXT · `input_schema_version` / `output_schema_version` / `feature_schema_version` TEXT · `is_enabled` default FALSE · `policy_json` JSONB default `{}` · `created_at` / `updated_at`. Unique `(code, version)`.

### `ai_feature_snapshots`
`id` PK · `organization_id` FK→organizations CASCADE · `scope_type` CK `org/branch/warehouse/medicine` · `scope_id` UUID · `dataset_name` / `dataset_version` / `feature_schema_version` TEXT · `data_cutoff_at` TIMESTAMPTZ · `period_from` / `period_to` TIMESTAMPTZ CK `from < to` · `horizon_days` INTEGER CK `> 0` · `source_watermarks` JSONB object default `{}` · `feature_payload` JSONB · `artifact_key` / `artifact_version` · `input_checksum` CHAR(64) · `row_count` BIGINT CK `>= 0` · `created_at` · `expires_at`. Unique `(organization_id, id)`.

### `ai_runs`
`id` PK · `organization_id` FK→organizations CASCADE · `requested_by` FK→users RESTRICT · `requested_scope_type` CK `org/branch/warehouse/medicine` · `requested_scope_id` · `effective_scope_snapshot` JSONB default `{}` · `forecast_type` CK `demand/restock/business_summary/product_mix/expiry_risk` · `period_from` / `period_to` TIMESTAMPTZ CK `from < to` · `horizon_days` INTEGER CK `> 0` · `request_payload` JSONB default `{}` · `feature_snapshot_id` FK→ai_feature_snapshots (org,id) SET NULL · `model_definition_id` FK→ai_model_definitions SET NULL · `model_name` / `model_version` / `provider_key` / `prompt_template_version` · `status` CK `queued/preparing_features/running/validating/succeeded/succeeded_with_fallback/failed/cancel_requested/cancelled/expired` default `queued` · `operation_id` UUID default `gen_random_uuid()` · `idempotency_key_hash` TEXT · `request_fingerprint` CHAR(64) · `attempt_count` CK `>= 0` · `lease_owner` / `lease_generation` / `lease_expires_at` · `queued_at` default `now()` · `started_at` / `finished_at` · `estimated_cost_micros` / `actual_cost_micros` BIGINT CK `>= 0` · `tokens_input` / `tokens_output` BIGINT CK `>= 0` · `error_code` / `error_message_safe` · `created_at` / `updated_at`. Unique `(organization_id, id)`, `(organization_id, operation_id)`, partial unique `(organization_id, idempotency_key_hash)`.

### `ai_forecasts` — **N:1 runs**
`id` PK · `organization_id` FK→organizations CASCADE · `run_id` FK→ai_runs (org,id) CASCADE · `branch_id` FK→branches SET NULL · `warehouse_id` FK→warehouses SET NULL · `medicine_id` FK→medicines SET NULL · `forecast_date` DATE · `predicted_units` NUMERIC(20,6) CK `>= 0` · `lower_bound` / `upper_bound` NUMERIC(20,6) CK `>= 0` · `confidence_level` NUMERIC(5,4) CK `0..1` · `confidence_method` TEXT · `unit_code` TEXT NOT NULL · `predicted_revenue` NUMERIC(20,6) CK `>= 0` · `currency_code` CHAR(3) · `created_at`. CK bounds contain prediction. Unique `(run_id, COALESCE(branch_id,0000…), COALESCE(warehouse_id,0000…), COALESCE(medicine_id,0000…), forecast_date)`.

### `ai_recommendations` — **N:1 runs**
`id` PK · `organization_id` FK→organizations CASCADE · `run_id` FK→ai_runs (org,id) CASCADE · `kind` CK `reorder/expiry_risk/product_mix/anomaly_review` · `branch_id` / `warehouse_id` / `medicine_id` FK SET NULL · `proposed_quantity` NUMERIC(20,6) CK `>= 0` · `unit_code` · `rationale_code` / `rationale_text` TEXT NOT NULL · `confidence_class` · `evidence` JSONB default `{}` · `expires_at` · `status` CK `pending_review/accepted/rejected/deferred/expired/superseded` default `pending_review` · `version` BIGINT default 1 CK `> 0` · `created_at` / `updated_at`. Unique `(organization_id, id)`.

### `ai_review_decisions` — **N:1 recommendations**
`id` PK · `organization_id` · `recommendation_id` FK→ai_recommendations (org,id) CASCADE · `reviewer_id` FK→users RESTRICT · `decision` CK `accepted/rejected/deferred` · `reason` TEXT · `recommendation_version` BIGINT CK `> 0` · `created_at`.

### `ai_budget_usage` — **1:1 org per budget period**
`organization_id` + `budget_period` (composite PK) · `limit_cost_micros` / `reserved_cost_micros` / `spent_cost_micros` BIGINT CK `>= 0` · `version` BIGINT default 1 CK `> 0` · `updated_at`. FK org→organizations CASCADE.

### `ai_provider_attempts` — **N:1 runs, attempt history**
`id` PK · `organization_id` · `run_id` FK→ai_runs (org,id) CASCADE · `attempt_number` INTEGER CK `> 0` · `provider_key` / `model_name` TEXT · `request_hash` CHAR(64) · `started_at` / `finished_at` · `latency_ms` BIGINT CK `>= 0` · `input_tokens` / `output_tokens` BIGINT CK `>= 0` · `estimated_cost_micros` / `actual_cost_micros` BIGINT default 0 CK `>= 0` · `outcome` TEXT · `provider_error_class` · `retryable` BOOLEAN default FALSE · `created_at`. Unique `(organization_id, run_id, attempt_number)`. No database immutability trigger.

### `ai_evaluation_runs`
`id` PK · `organization_id` · `capability` CK (same 5) · `model_definition_id` FK→ai_model_definitions SET NULL · `model_name` / `model_version` / `feature_schema_version` TEXT · `evaluation_from` / `evaluation_to` TIMESTAMPTZ CK `from < to` · `metrics` JSONB · `dataset_checksum` CHAR(64) · `created_by` FK→users RESTRICT · `created_at`.

---

## 16. Analytics (sales projections)

### `analytics_sales_daily` — **one row per org/branch/date/currency**
`id` PK · `organization_id` FK→organizations CASCADE · `branch_id` FK→branches (org,id) CASCADE · `business_date` DATE · `currency` CHAR(3) CK `BDT` default `BDT` · `completed_sale_count` / `gross_sales` / `discount_total` / `tax_total` / `net_sales` / `return_total` / `units_sold` BIGINT default 0 CK `>= 0` · `projection_version` INTEGER default 1 CK `> 0` · `source_status` CK `current/delayed/rebuilding/degraded` default `current` · `data_as_of` TIMESTAMPTZ · `source_watermark` TEXT · timestamps. Unique `(organization_id, branch_id, business_date, currency)`.

### `analytics_sales_daily_contribution` — event-sourced deltas
`id` PK · `organization_id` · `branch_id` FK→branches (org,id) CASCADE · `business_date` DATE · `currency` CHAR(3) CK `BDT` · `event_id` UUID NOT NULL · `source_module` / `aggregate_type` TEXT · `aggregate_id` UUID · `aggregate_version` BIGINT CK `> 0` · `source_operation_id` UUID · `occurred_at` TIMESTAMPTZ · delta columns (`completed_sale_count_delta`, `gross_sales_delta`, `discount_total_delta`, `tax_total_delta`, `net_sales_delta`, `return_total_delta`, `units_sold_delta`) BIGINT default 0 · `created_at`. Unique `event_id`.

### `analytics_projection_checkpoints` — composite PK
`consumer_name` VARCHAR(128) · `organization_id` FK→organizations CASCADE · `projection_name` VARCHAR(128) · `schema_version` INTEGER CK `> 0` · `source_cursor` TEXT · `source_sequence` BIGINT · `watermark` TIMESTAMPTZ · `updated_at`. PK `(organization_id, consumer_name, projection_name)`.

### `analytics_projection_failures`
`id` PK · nullable `organization_id` FK→organizations CASCADE · `event_id` UUID · `consumer_name` VARCHAR(128) · `projection_name` VARCHAR(128) · `error_class` VARCHAR(48) · `attempt_count` INTEGER default 1 CK `> 0` · `first_failed_at` / `last_failed_at` default `now()` · `next_retry_at` · `diagnostic` TEXT · `created_at` / `updated_at`. Unique `(event_id, consumer_name)`.

### `analytics_projection_runs`
`id` PK · nullable `organization_id` FK→organizations CASCADE · `projection_name` VARCHAR(128) · `projection_version` INTEGER CK `> 0` · `status` VARCHAR(32) · `source_watermark` TEXT · `started_at` default `now()` · `completed_at` · `reason` · `details` JSONB default `{}` · `created_at` / `updated_at`.

### `analytics_reconciliation_runs`
`id` PK · nullable `organization_id` FK→organizations CASCADE · `projection_name` / `source_name` VARCHAR(128) · `projection_version` INTEGER CK `> 0` · `status` VARCHAR(32) · `source_as_of` TIMESTAMPTZ · `source_watermark` TEXT · `started_at` / `completed_at` · `mismatch_count` BIGINT default 0 CK `>= 0` · `severity` VARCHAR(16) · `details` JSONB default `{}` · `created_at` / `updated_at`.

### `analytics_dimension_snapshots` — **SCD2-like dimensions**
`id` PK · `organization_id` FK→organizations CASCADE · `branch_id` UUID (no FK) · `dimension_type` VARCHAR(64) · `dimension_id` UUID · `effective_from` TIMESTAMPTZ · `effective_to` TIMESTAMPTZ CK `NULL or > from` · `label` TEXT NOT NULL · `attributes` JSONB default `{}` · `source_version` TEXT · `created_at` / `updated_at` · `deleted_at`. Unique `(organization_id, dimension_type, dimension_id, effective_from)`.

---

## 17. Transactional Outbox

### `outbox_events`
`id` UUID PK (no default) · `organization_id` · `source_module` CK `[a-z][a-z0-9_]*` · `branch_id` · `correlation_id` / `causation_id` · `aggregate_type` CK `[a-z][a-z0-9_]*` · `aggregate_id` · `aggregate_version` BIGINT CK `> 0` · `event_type` CK `[a-z][a-z0-9_.-]*` · `schema_version` INTEGER CK `> 0` · `payload` JSONB object · `occurred_at` TIMESTAMPTZ · `status` CK `pending/processing/completed/failed` default `pending` · `retry_count` / `dispatch_count` INTEGER CK `>= 0` default 0 · `next_retry_at` default `now()` · `lease_token` / `lease_expires_at` · `last_error_class` / `last_error_at` · `processed_at` / `failed_at` · `created_at`.
CKs: processing ⇒ lease set; terminal states ↔ processed_at/failed_at as appropriate. Unique `(organization_id, aggregate_type, aggregate_id, aggregate_version)`. Content immutable (trigger). Index on ready/failed.

---

## 18. Relationship Summary

### 1:1
| Parent | Child | FK / key |
|---|---|---|
| `users` | `user_profiles` | `user_profiles.user_id` UNIQUE; a user need not have a profile |
| `organizations` | `customer_code_counters` | PK `organization_id` |
| `setting_definitions` | `system_setting_values` | unique live `key` (system scope) |
| `report_jobs` | `report_run_provenance` | unique `(organization_id, job_id)` |

These keys allow at most one matching child/value row; they do not require that every parent has one. A report job may have multiple artifacts (one per format).

### 1:N and N:M
The Mermaid diagram below shows selected direct foreign-key relationships; it is not exhaustive. A nullable FK is shown as optional on the child side. Relationship-like identifiers without an FK are intentionally excluded.

### N:M (junction tables)
| Relationship | Junction | Key |
|---|---|---|
| users ↔ roles | `user_roles` | PK `(user_id, role_id)` |
| roles ↔ permissions | `role_permissions` | PK `(role_id, permission_id)` |
| users ↔ branches (subset) | `user_branch_assignments` | unique `(user_id, branch_id)` live |
| customers ↔ branches (visibility) | `customer_branch_visibility` | PK `(customer_id, branch_id)` |
| coupons ↔ sales | `coupon_redemptions` | unique `(coupon_id, sale_id)` |
| notifications ↔ users (recipients) | `notification_recipients` | unique `(organization_id, notification_id, user_id)` |

### Hierarchies and self-references
- `product_categories.parent_id → product_categories.id`
- `unit_types.base_unit_id → unit_types.id`
- Master-data chain: `drug_groups → drug_classes → therapeutic_classes → generic_medicines → medicines`
- `ledger_accounts.parent_id → ledger_accounts.id`
- `ledger_journals.reversal_of_journal_id / reversed_by_journal_id → ledger_journals.id`
- `inventory_movements.reversal_of_movement_id → inventory_movements.id`
- `refresh_tokens.replaced_by → refresh_tokens.id`

### Logical associations without foreign keys
- `sales` and `ledger_journals` are correlated by source fields; there is no FK from a sale to a journal.
- `sales.coupon_id` is not an FK; coupon-to-sale redemption records are represented by `coupon_redemptions`.
- `analytics_sales_daily_contribution` rows share a reporting grain with `analytics_sales_daily`; no FK links the two tables.
- `outbox_events` stores polymorphic aggregate references and its organization/branch/aggregate identifiers have no FK to source rows.
- `audit_logs.organization_id`, `branch_id`, and `user_id` are audit snapshots, not FKs.
- `notification_event_receipts.notification_id` is optional; notification source/event identifiers and broadcast `target_id` are not aggregate/target FKs.
- `ai_feature_snapshots.scope_id` and `ai_runs.requested_scope_id` are polymorphic and are not FKs to each possible domain table.
- `ledger_subledger_accounts.party_id` and `ledger_lines.party_id` are polymorphic (`customer` or `supplier`) and are not FKs to either table.

---

## 19. Mermaid ER Diagram

```mermaid
erDiagram
    organizations ||--o{ branches : "has"
    organizations ||--o{ warehouses : "has"
    branches ||--o{ warehouses : "contains"

    organizations o|--o{ roles : "tenant roles"
    organizations ||--o{ users : "employs"
    roles ||--o{ role_permissions : "grants"
    permissions ||--o{ role_permissions : "granted by"
    users ||--o{ user_roles : "assigned"
    roles ||--o{ user_roles : "assigned to"
    users ||--o{ user_branch_assignments : "subset"
    branches ||--o{ user_branch_assignments : "assigned"

    branches o|--o{ users : "home branch"
    users ||--o| user_profiles : "optional profile"
    users ||--o{ user_addresses : "has"
    users ||--o{ user_contacts : "has"
    users ||--o{ user_educations : "has"
    users ||--o{ user_experiences : "has"
    users ||--o{ user_bank_accounts : "has"
    users ||--o{ user_documents : "has"
    users ||--o{ sessions : "logs in"
    users ||--o{ refresh_tokens : "issues"
    sessions ||--o{ refresh_tokens : "contains"
    users ||--o{ password_resets : "requests"
    users ||--o{ mfa_challenges : "challenges"
    users ||--o{ mfa_recovery_codes : "codes"
    users ||--o{ password_history : "retires"

    product_categories o|--o{ product_categories : "parent"
    unit_types o|--o{ unit_types : "base"
    drug_groups o|--o{ drug_classes : "contains"
    drug_classes o|--o{ therapeutic_classes : "contains"
    therapeutic_classes o|--o{ generic_medicines : "contains"
    routes o|--o{ dosage_forms : "defines"
    organizations ||--o{ manufacturers : "owns"
    organizations ||--o{ brands : "owns"
    organizations ||--o{ suppliers : "owns"
    manufacturers ||--o{ brands : "makes"
    brands ||--o{ medicines : "sells"
    product_categories ||--o{ medicines : "categorizes"
    generic_medicines o|--o{ medicines : "is"
    dosage_forms o|--o{ medicines : "is"
    routes o|--o{ medicines : "route"
    manufacturers o|--o{ medicines : "manufactures"
    storage_conditions o|--o{ medicines : "stores"
    package_types o|--o{ medicines : "packaged as"
    unit_types o|--o{ medicines : "sold in"
    tax_rates o|--o{ medicines : "taxed by"

    medicines ||--o{ medicine_variants : "has"
    medicines ||--o{ medicine_barcodes : "has"
    medicines ||--o{ medicine_price_history : "tracks"
    medicine_variants o|--o{ medicine_barcodes : "identifies"

    organizations ||--o{ inventory_batches : "owns"
    branches ||--o{ inventory_batches : "stocked at"
    warehouses o|--o{ inventory_batches : "located in"
    medicines ||--o{ inventory_batches : "stocked as"
    medicine_variants o|--o{ inventory_batches : "variant"
    suppliers o|--o{ inventory_batches : "from"
    purchases o|--o{ inventory_batches : "creates"
    purchase_items o|--o{ inventory_batches : "creates"
    inventory_batches ||--o{ stock_movements : "moves"
    medicines ||--o{ stock_movements : "moves"
    branches ||--o{ stock_movements : "moves"
    warehouses o|--o{ stock_movements : "moves"
    users ||--o{ stock_movements : "performed by"

    inventory_batch_identities ||--o{ inventory_balances : "stocked as"
    inventory_batch_identities ||--o{ inventory_movements : "moves"
    inventory_batch_identities ||--o{ inventory_cost_layers : "costed"
    inventory_batch_identities ||--o{ inventory_transfer_lines : "transferred"
    inventory_batch_identities ||--o{ inventory_adjustment_lines : "adjusted"
    inventory_batch_identities ||--o{ inventory_stock_count_lines : "counted"
    inventory_batch_identities o|--o{ inventory_recalls : "recalled batch"
    medicine_variants o|--o{ inventory_recalls : "recalled variant"
    inventory_reservations ||--o{ inventory_reservation_lines : "holds"
    inventory_balances ||--o{ inventory_reservation_lines : "reserved in"
    inventory_balances ||--o{ inventory_stock_count_lines : "counted in"
    inventory_cost_layers ||--o{ inventory_cost_allocations : "consumed by"
    inventory_movements ||--o{ inventory_cost_allocations : "allocated by"
    inventory_transfers ||--o{ inventory_transfer_lines : "has"
    inventory_adjustments ||--o{ inventory_adjustment_lines : "has"
    inventory_stock_counts ||--o{ inventory_stock_count_lines : "has"
    inventory_reservations ||--o{ inventory_reservation_lines : "has"

    suppliers ||--o{ purchases : "supplies"
    purchases ||--o{ purchase_items : "contains"
    purchases ||--o{ purchase_payments : "paid by"
    purchases ||--o{ purchase_receipts : "received via"

    organizations ||--o{ customers : "owns"
    branches ||--o{ customer_branch_visibility : "visible at"
    customers ||--o{ customer_branch_visibility : "visible at"
    customers ||--o{ customer_consents : "consents"

    sales ||--o{ sale_items : "contains"
    sales ||--o{ sale_payments : "paid by"
    sales ||--o{ sales_returns : "returns"
    sales ||--o{ coupon_redemptions : "redeems"
    sale_items ||--o{ sales_return_items : "returns"
    sales_returns ||--o{ sales_return_items : "contains"
    coupons ||--o{ coupon_redemptions : "redeemed by"
    customers o|--o{ coupon_redemptions : "redeems"

    organizations ||--o{ ledger_accounts : "chart"
    ledger_accounts o|--o{ ledger_accounts : "parent"
    ledger_periods ||--o{ ledger_journals : "contains"
    ledger_journals ||--o{ ledger_lines : "contains"
    ledger_accounts ||--o{ ledger_lines : "debited"
    ledger_journals ||--o{ ledger_source_postings : "source"
    ledger_subledger_accounts ||--o{ ledger_subledger_balances : "balance"
    ledger_reconciliation_runs ||--o{ ledger_reconciliation_exceptions : "finds"
    targets ||--o{ target_progress : "progress"

    organizations ||--o{ notifications : "notifies"
    branches o|--o{ notifications : "scoped"
    users o|--o{ notifications : "creator"
    notifications ||--o{ notification_recipients : "delivered to"
    users ||--o{ notification_recipients : "receives"
    notifications o|--o{ notification_event_receipts : "receipt target"
    notification_broadcasts ||--o{ notification_broadcast_batches : "batched"
    organizations o|--o{ system_settings : "scoped settings"
    organizations o|--o{ feature_flags : "scoped flags"
    organizations ||--o{ notification_preferences : "scopes"
    users ||--o{ notification_preferences : "prefers"

    setting_definitions ||--o{ system_setting_values : "defines"
    setting_definitions ||--o{ organization_setting_values : "defines"
    setting_definitions ||--o{ setting_revisions : "versioned"

    system_backup_runs ||--o{ system_backup_verifications : "verified by"

    report_jobs o|--o{ report_idempotency : "optional job link"
    report_jobs ||--o{ report_artifacts : "produces"
    report_jobs ||--o| report_run_provenance : "provenance"
    report_jobs ||--o{ report_job_attempts : "attempted"

    ai_model_definitions o|--o{ ai_runs : "used by"
    ai_feature_snapshots o|--o{ ai_runs : "fed by"
    ai_runs ||--o{ ai_forecasts : "produces"
    ai_runs ||--o{ ai_recommendations : "produces"
    ai_recommendations ||--o{ ai_review_decisions : "reviewed"
    ai_runs ||--o{ ai_provider_attempts : "attempted via"
    ai_model_definitions o|--o{ ai_evaluation_runs : "evaluated"

    organizations ||--o{ analytics_sales_daily : "projected"
    branches ||--o{ analytics_sales_daily : "projected at"

    organizations ||--o{ ai_budget_usage : "budgets"
    audit_logs {
        UUID id PK
        TIMESTAMPTZ created_at PK
    }
    audit_log_archive {
        UUID id PK
    }
    outbox_events {
        UUID id PK
    }
```

---

## 20. Data Lifecycle & Integrity Notes

1. **Soft delete:** many catalog/business tables use `deleted_at`; indexes are partial only where explicitly defined, so reuse-after-delete is not universal. Rules such as "customer soft-deleted ⇒ is_active=false" are enforced by a CK on `customers`.
2. **Append-only evidence:** `audit_logs`, `audit_log_archive`, `inventory_movements`, `inventory_cost_allocations`, `setting_revisions`, and `ledger_source_postings` reject UPDATE/DELETE via triggers. `outbox_events` protects event identity/content columns while permitting lifecycle updates. Completed `system_backup_verifications` are immutable.
3. **Ledger invariants:** posted journals must have ≥2 lines, balanced debits/credits, and match `total_debit_minor/total_credit_minor` (deferred constraint trigger). Posted journals/lines are immutable; posting validates open fiscal period, org currency, active/postable accounts, and blocks manual postings to control accounts (000035).
4. **Inventory invariants:** balances track per-condition on-hand/reserved quantities; each balance enforces `reserved_quantity <= on_hand_quantity`, and non-sellable balances cannot be reserved. Reservation lines enforce `consumed_quantity + released_quantity <= reserved_quantity`. Cost layers cannot be consumed beyond their original quantity; transfers require source ≠ destination warehouse and dispatch timestamps when dispatched; adjustments require actor+timestamp by lifecycle status.
5. **Tenant isolation:** tenant composite FKs enforce same-tenant references in the explicitly tenant-scoped contracts, including brands/manufacturers, supplier references added by 000036, normalized inventory, ledger accounts/journals/lines/balances/snapshots, notification recipients/preferences, and report job children. Not every tenant-looking identifier has such a composite FK: legacy tables and polymorphic/logical references rely partly on application scoping.
6. **Money:** ledger and normalized inventory amounts use integer minor units (`*_minor` BIGINT, BDT poisha). Analytics amounts are also integer minor units stored as BIGINT, without the `_minor` suffix. Legacy purchase/sale/price columns use `NUMERIC(15,4)`.
7. **Immutability & versioning:** explicit `version` columns exist on customers, inventory balances/reservations/adjustments/transfers/recalls/stock counts/reorder policies, report jobs, AI recommendations, AI budget usage, ledger accounts/periods/journals/subledger accounts/subledger balances/posting rules, notification preferences, and typed setting values. `users.authz_version` is an authorization-generation counter, not a general row version; AI runs and inventory cost layers have no `version` column.
8. **Partitioning:** `audit_logs` is range-partitioned by month on `created_at` with a default partition; `audit_log_archive` is a standalone unpartitioned copy.

---

## 21. Application ↔ Schema Map

| Domain | Tables |
|---|---|
| Organization/Branch/Warehouse | `organizations`, `branches`, `warehouses` |
| Auth / RBAC / Users | `users`, `user_profiles`, `user_addresses`, `user_contacts`, `user_educations`, `user_experiences`, `user_bank_accounts`, `user_documents`, `user_roles`, `user_branch_assignments`, `roles`, `permissions`, `role_permissions`, `sessions`, `refresh_tokens`, `login_attempts`, `password_resets`, `mfa_challenges`, `mfa_recovery_codes`, `password_history` |
| Master data | `product_categories`, `routes`, `dosage_forms`, `package_types`, `unit_types`, `storage_conditions`, `tax_rates`, `manufacturers`, `brands`, `suppliers`, `drug_groups`, `drug_classes`, `therapeutic_classes`, `generic_medicines` |
| Catalog / Inventory (legacy) | `medicines`, `medicine_variants`, `medicine_barcodes`, `medicine_price_history`, `inventory_batches`, `stock_movements`, `warehouse_transfers`, `warehouse_transfer_items` |
| Inventory (core) | `inventory_batch_identities`, `inventory_legacy_batch_links`, `inventory_balances`, `inventory_movements`, `inventory_reservations`, `inventory_reservation_lines`, `inventory_cost_layers`, `inventory_cost_allocations`, `inventory_adjustments`, `inventory_adjustment_lines`, `inventory_transfers`, `inventory_transfer_lines`, `inventory_recalls`, `inventory_stock_counts`, `inventory_stock_count_lines`, `inventory_reorder_policies` |
| Purchasing | `purchases`, `purchase_items`, `purchase_payments`, `purchase_receipts` |
| Sales / Customer | `customers`, `customer_branch_visibility`, `customer_consents`, `customer_code_counters`, `sales`, `sale_items`, `sale_payments`, `sales_returns`, `sales_return_items`, `coupons`, `offers`, `coupon_redemptions` |
| Ledger / Targets | `ledger_accounts`, `ledger_periods`, `ledger_journals`, `ledger_lines`, `ledger_account_balances`, `ledger_source_postings`, `ledger_subledger_accounts`, `ledger_subledger_balances`, `ledger_posting_rule_versions`, `ledger_balance_snapshots`, `ledger_reconciliation_runs`, `ledger_reconciliation_exceptions`, `targets`, `target_progress` |
| Audit | `audit_logs`, `audit_log_archive` |
| Notifications | `notifications`, `notification_recipients`, `notification_event_receipts`, `notification_broadcasts`, `notification_broadcast_batches`, `notification_preferences`, `category_policies` |
| Settings | `system_settings`, `feature_flags`, `setting_definitions`, `system_setting_values`, `organization_setting_values`, `setting_revisions` |
| Backup | `system_backup_runs`, `system_backup_verifications` |
| Reports | `report_jobs`, `report_idempotency`, `report_artifacts`, `report_run_provenance`, `report_job_attempts` |
| AI | `ai_model_definitions`, `ai_feature_snapshots`, `ai_runs`, `ai_forecasts`, `ai_recommendations`, `ai_review_decisions`, `ai_budget_usage`, `ai_provider_attempts`, `ai_evaluation_runs` |
| Analytics | `analytics_sales_daily`, `analytics_sales_daily_contribution`, `analytics_projection_checkpoints`, `analytics_projection_failures`, `analytics_projection_runs`, `analytics_reconciliation_runs`, `analytics_dimension_snapshots` |
| Outbox | `outbox_events` |
