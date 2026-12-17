-- Ledger financial evidence is append-only. This migration is forward-only.
DO $$
BEGIN
  RAISE EXCEPTION 'ledger contract hardening migration is forward-only; preserve financial evidence';
END;
$$;
