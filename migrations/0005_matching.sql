-- Two-sided matches. match_id is the idempotency key.
-- One match writes one execution, one settlement instruction, and one outbox event.
-- buy_order_id / sell_order_id let both orders list the same fill.
-- settlement-worker still updates executions by settlement_instructions.execution_id.

ALTER TABLE assets
    ADD COLUMN IF NOT EXISTS name TEXT;

ALTER TABLE executions
    ADD COLUMN IF NOT EXISTS match_id UUID UNIQUE,
    ADD COLUMN IF NOT EXISTS buy_order_id UUID REFERENCES orders (id),
    ADD COLUMN IF NOT EXISTS sell_order_id UUID REFERENCES orders (id);

CREATE INDEX IF NOT EXISTS executions_buy_order_id_idx
    ON executions (buy_order_id)
    WHERE buy_order_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS executions_sell_order_id_idx
    ON executions (sell_order_id)
    WHERE sell_order_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS orders_open_idx
    ON orders (asset_id, created_at, id)
    WHERE status IN ('ACCEPTED', 'WORKING', 'PARTIALLY_FILLED');

CREATE INDEX IF NOT EXISTS orders_account_created_idx
    ON orders (account_id, created_at DESC, id DESC);
