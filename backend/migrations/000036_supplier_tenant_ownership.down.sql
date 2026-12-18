-- Supplier tenant migration rollback.
ALTER TABLE inventory_batches
  DROP CONSTRAINT IF EXISTS inventory_batches_org_supplier_fkey,
  ADD CONSTRAINT inventory_batches_supplier_id_fkey
    FOREIGN KEY (supplier_id) REFERENCES suppliers(id) ON DELETE SET NULL;

ALTER TABLE purchases
  DROP CONSTRAINT IF EXISTS purchases_org_supplier_fkey,
  ADD CONSTRAINT purchases_supplier_id_fkey
    FOREIGN KEY (supplier_id) REFERENCES suppliers(id) ON DELETE RESTRICT;

DROP INDEX IF EXISTS ix_suppliers_org_name;
DROP INDEX IF EXISTS ix_suppliers_org_active_code;
DROP INDEX IF EXISTS ux_suppliers_org_code;
CREATE UNIQUE INDEX ux_suppliers_code
  ON suppliers(code)
  WHERE deleted_at IS NULL;

ALTER TABLE suppliers
  DROP CONSTRAINT IF EXISTS suppliers_credit_period_nonnegative,
  DROP CONSTRAINT IF EXISTS suppliers_credit_limit_nonnegative,
  DROP CONSTRAINT IF EXISTS uq_suppliers_org_id,
  DROP COLUMN IF EXISTS organization_id;
