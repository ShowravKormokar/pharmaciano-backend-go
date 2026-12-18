-- Supplier tenant ownership hardening.
-- Existing supplier identities cannot be assigned to an organization safely.
-- Refuse the migration unless the table is empty; after an approved data
-- ownership reconciliation, a separate migration may backfill organizations.
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM suppliers) THEN
    RAISE EXCEPTION
      'supplier tenant migration requires explicit organization_id mapping for existing suppliers';
  END IF;
END;
$$;

ALTER TABLE suppliers
  ADD COLUMN organization_id UUID NOT NULL
    REFERENCES organizations(id) ON DELETE RESTRICT;

ALTER TABLE suppliers
  ADD CONSTRAINT uq_suppliers_org_id UNIQUE (organization_id, id);

ALTER TABLE suppliers
  ADD CONSTRAINT suppliers_credit_limit_nonnegative
    CHECK (credit_limit IS NULL OR credit_limit >= 0);

ALTER TABLE suppliers
  ADD CONSTRAINT suppliers_credit_period_nonnegative
    CHECK (credit_period_days IS NULL OR credit_period_days >= 0);

DROP INDEX IF EXISTS ux_suppliers_code;
CREATE UNIQUE INDEX ux_suppliers_org_code
  ON suppliers(organization_id, code)
  WHERE deleted_at IS NULL;

CREATE INDEX ix_suppliers_org_active_code
  ON suppliers(organization_id, is_active, code, id)
  WHERE deleted_at IS NULL;

CREATE INDEX ix_suppliers_org_name
  ON suppliers(organization_id, name);

-- Prevent cross-tenant purchase and inventory references.
ALTER TABLE purchases
  DROP CONSTRAINT IF EXISTS purchases_supplier_id_fkey,
  ADD CONSTRAINT purchases_org_supplier_fkey
    FOREIGN KEY (organization_id, supplier_id)
    REFERENCES suppliers(organization_id, id)
    ON DELETE RESTRICT;

ALTER TABLE inventory_batches
  DROP CONSTRAINT IF EXISTS inventory_batches_supplier_id_fkey,
  ADD CONSTRAINT inventory_batches_org_supplier_fkey
    FOREIGN KEY (organization_id, supplier_id)
    REFERENCES suppliers(organization_id, id)
    ON DELETE SET NULL;
