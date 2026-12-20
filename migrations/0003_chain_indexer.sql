-- chain-indexer writes chain_events and its own checkpoint only.
-- It must not change executions or settlement_instructions.

CREATE INDEX IF NOT EXISTS chain_events_settlement_id_idx
    ON chain_events (settlement_id)
    WHERE settlement_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS chain_events_slot_idx
    ON chain_events (slot);

CREATE OR REPLACE FUNCTION guard_chain_indexer_write()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF current_setting('app.service', true) IS DISTINCT FROM 'chain-indexer' THEN
        IF TG_OP = 'DELETE' THEN
            RETURN OLD;
        END IF;
        RETURN NEW;
    END IF;

    RAISE EXCEPTION 'chain-indexer cannot write %', TG_TABLE_NAME
        USING ERRCODE = '42501';
END;
$$;

DROP TRIGGER IF EXISTS executions_chain_indexer_guard ON executions;
CREATE TRIGGER executions_chain_indexer_guard
    BEFORE INSERT OR UPDATE OR DELETE ON executions
    FOR EACH ROW
    EXECUTE FUNCTION guard_chain_indexer_write();

DROP TRIGGER IF EXISTS settlement_instructions_chain_indexer_guard ON settlement_instructions;
CREATE TRIGGER settlement_instructions_chain_indexer_guard
    BEFORE INSERT OR UPDATE OR DELETE ON settlement_instructions
    FOR EACH ROW
    EXECUTE FUNCTION guard_chain_indexer_write();

DROP TRIGGER IF EXISTS orders_chain_indexer_guard ON orders;
CREATE TRIGGER orders_chain_indexer_guard
    BEFORE INSERT OR UPDATE OR DELETE ON orders
    FOR EACH ROW
    EXECUTE FUNCTION guard_chain_indexer_write();
