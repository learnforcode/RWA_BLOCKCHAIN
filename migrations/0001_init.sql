-- Shared schema for trade-api and later settlement services.
-- trade-api inserts settlement_instructions as PERSISTED and does not update them.
-- payload_hash = SHA-256(settlement_id || mint || source || destination || amount_raw), without nonce.
-- signed_payload_hash is written by settlement-worker after a nonce is bound.

CREATE TABLE assets (
    id            UUID PRIMARY KEY,
    mint          TEXT NOT NULL UNIQUE,
    decimals      INT NOT NULL CHECK (decimals >= 0 AND decimals <= 18),
    token_program TEXT NOT NULL,
    tradable      BOOLEAN NOT NULL
);

CREATE TABLE asset_accounts (
    account_id    UUID NOT NULL,
    asset_id      UUID NOT NULL REFERENCES assets (id),
    owner_pubkey  TEXT NOT NULL,
    token_account TEXT NOT NULL,
    PRIMARY KEY (account_id, asset_id)
);

CREATE TABLE orders (
    id               UUID PRIMARY KEY,
    client_order_id  TEXT NOT NULL UNIQUE CHECK (char_length(client_order_id) > 0),
    account_id       UUID NOT NULL,
    asset_id         UUID NOT NULL REFERENCES assets (id),
    side             TEXT NOT NULL CHECK (side IN ('BUY', 'SELL')),
    quantity         NUMERIC(38, 18) NOT NULL CHECK (quantity > 0),
    filled_quantity  NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (filled_quantity >= 0),
    price            NUMERIC(38, 18) CHECK (price IS NULL OR price > 0),
    status           TEXT NOT NULL CHECK (status IN (
        'ACCEPTED', 'WORKING', 'PARTIALLY_FILLED', 'FILLED', 'CANCELED', 'REJECTED'
    )),
    version          BIGINT NOT NULL DEFAULT 0 CHECK (version >= 0),
    created_at       TIMESTAMPTZ NOT NULL,
    updated_at       TIMESTAMPTZ NOT NULL,
    CHECK (filled_quantity <= quantity)
);

CREATE TABLE executions (
    id                 UUID PRIMARY KEY,
    order_id           UUID NOT NULL REFERENCES orders (id),
    asset_id           UUID NOT NULL REFERENCES assets (id),
    quantity           NUMERIC(38, 18) NOT NULL CHECK (quantity > 0),
    price              NUMERIC(38, 18) NOT NULL CHECK (price > 0),
    buyer_account_id   UUID NOT NULL,
    seller_account_id  UUID NOT NULL,
    status             TEXT NOT NULL CHECK (status IN (
        'PENDING_SETTLEMENT', 'SETTLING', 'SETTLED', 'SETTLEMENT_FAILED', 'RECONCILE_REQUIRED'
    )),
    version            BIGINT NOT NULL DEFAULT 0 CHECK (version >= 0),
    created_at         TIMESTAMPTZ NOT NULL,
    updated_at         TIMESTAMPTZ NOT NULL
);

CREATE INDEX executions_order_id_idx ON executions (order_id);

CREATE TABLE settlement_instructions (
    id                    UUID PRIMARY KEY,
    execution_id          UUID NOT NULL UNIQUE REFERENCES executions (id),
    asset_id              UUID NOT NULL REFERENCES assets (id),
    mint                  TEXT NOT NULL,
    source_token_account  TEXT NOT NULL,
    dest_token_account    TEXT NOT NULL,
    amount_raw            NUMERIC(38, 0) NOT NULL CHECK (amount_raw > 0),
    status                TEXT NOT NULL CHECK (status IN (
        'PERSISTED', 'SIGNED', 'BROADCAST', 'CONFIRMING', 'FINALIZED', 'FAILED', 'RECONCILE'
    )),
    nonce_account         TEXT,
    signature             TEXT UNIQUE,
    payload_hash          BYTEA NOT NULL,
    signed_payload_hash   BYTEA,
    attempt_count         INT NOT NULL DEFAULT 0,
    lease_until           TIMESTAMPTZ,
    lease_owner           TEXT,
    last_error            TEXT,
    finalized_slot        BIGINT,
    version               BIGINT NOT NULL DEFAULT 0 CHECK (version >= 0),
    created_at            TIMESTAMPTZ NOT NULL,
    updated_at            TIMESTAMPTZ NOT NULL
);

CREATE INDEX settlement_instructions_status_created_idx
    ON settlement_instructions (status, created_at);

COMMENT ON COLUMN settlement_instructions.payload_hash IS
    'SHA-256(id || mint || source || destination || amount_raw). Computed by trade-api. Nonce is excluded.';

COMMENT ON COLUMN settlement_instructions.signed_payload_hash IS
    'SHA-256 including nonce_account. Written by settlement-worker and checked by signer.';

CREATE TABLE chain_tx_attempts (
    id              BIGSERIAL PRIMARY KEY,
    settlement_id   UUID NOT NULL REFERENCES settlement_instructions (id),
    signature       TEXT,
    nonce_account   TEXT,
    status          TEXT NOT NULL,
    slot            BIGINT,
    rpc_error       TEXT,
    created_at      TIMESTAMPTZ NOT NULL
);

CREATE TABLE outbox (
    id             BIGSERIAL PRIMARY KEY,
    aggregate_type TEXT NOT NULL,
    aggregate_id   UUID NOT NULL,
    event_type     TEXT NOT NULL,
    payload        JSONB NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL,
    published_at   TIMESTAMPTZ
);

CREATE UNIQUE INDEX outbox_once
    ON outbox (aggregate_type, aggregate_id, event_type);

CREATE INDEX outbox_unpublished_idx
    ON outbox (id)
    WHERE published_at IS NULL;

CREATE TABLE nonce_accounts (
    address       TEXT PRIMARY KEY,
    authority     TEXT NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('FREE', 'LEASED')),
    settlement_id UUID,
    leased_until  TIMESTAMPTZ
);

CREATE TABLE indexer_checkpoint (
    stream     TEXT PRIMARY KEY,
    slot       BIGINT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE chain_events (
    chain         TEXT NOT NULL,
    signature     TEXT NOT NULL,
    event_index   INT NOT NULL,
    slot          BIGINT NOT NULL,
    settlement_id UUID,
    kind          TEXT NOT NULL,
    payload       JSONB NOT NULL,
    PRIMARY KEY (chain, signature, event_index)
);

CREATE TABLE reconciliation_breaks (
    id             UUID PRIMARY KEY,
    settlement_id  UUID NOT NULL,
    break_type     TEXT NOT NULL,
    detail         JSONB NOT NULL,
    status         TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL,
    resolved_at    TIMESTAMPTZ
);

-- Sessions with app.service = trade-api may insert the initial rows only.
CREATE OR REPLACE FUNCTION guard_trade_api_write()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF current_setting('app.service', true) IS DISTINCT FROM 'trade-api' THEN
        RETURN NEW;
    END IF;

    IF TG_TABLE_NAME = 'executions' THEN
        IF TG_OP = 'UPDATE' THEN
            RAISE EXCEPTION 'trade-api cannot update executions'
                USING ERRCODE = '42501';
        END IF;
        IF NEW.status IS DISTINCT FROM 'PENDING_SETTLEMENT' THEN
            RAISE EXCEPTION 'trade-api can only insert PENDING_SETTLEMENT executions'
                USING ERRCODE = '42501';
        END IF;
    ELSIF TG_TABLE_NAME = 'settlement_instructions' THEN
        IF TG_OP = 'UPDATE' THEN
            RAISE EXCEPTION 'trade-api cannot update settlement_instructions'
                USING ERRCODE = '42501';
        END IF;
        IF NEW.status IS DISTINCT FROM 'PERSISTED'
           OR NEW.signature IS NOT NULL
           OR NEW.finalized_slot IS NOT NULL
           OR NEW.signed_payload_hash IS NOT NULL THEN
            RAISE EXCEPTION 'trade-api can only insert PERSISTED settlements'
                USING ERRCODE = '42501';
        END IF;
    END IF;

    RETURN NEW;
END;
$$;

CREATE TRIGGER executions_trade_api_guard
    BEFORE INSERT OR UPDATE ON executions
    FOR EACH ROW
    EXECUTE FUNCTION guard_trade_api_write();

CREATE TRIGGER settlement_instructions_trade_api_guard
    BEFORE INSERT OR UPDATE ON settlement_instructions
    FOR EACH ROW
    EXECUTE FUNCTION guard_trade_api_write();

-- When the trade_api role exists, take away terminal settlement columns.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'trade_api') THEN
        REVOKE UPDATE ON executions FROM trade_api;
        REVOKE UPDATE (signature, status, finalized_slot, signed_payload_hash)
            ON settlement_instructions FROM trade_api;
    END IF;
END
$$;
