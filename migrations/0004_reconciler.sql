-- reconciler records breaks, writes audit rows, and freezes assets.
-- settlement-worker skips PERSISTED claims for a frozen asset_id.

CREATE TABLE IF NOT EXISTS asset_settlement_freezes (
    asset_id    UUID PRIMARY KEY,
    reason      TEXT NOT NULL,
    break_id    UUID NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS reconciliation_actions (
    id             BIGSERIAL PRIMARY KEY,
    break_id       UUID NOT NULL,
    settlement_id  UUID,
    actor          TEXT NOT NULL,
    action         TEXT NOT NULL,
    before_status  TEXT,
    after_status   TEXT,
    created_at     TIMESTAMPTZ NOT NULL
);

ALTER TABLE reconciliation_breaks
    DROP CONSTRAINT IF EXISTS reconciliation_breaks_status_check;
ALTER TABLE reconciliation_breaks
    ADD CONSTRAINT reconciliation_breaks_status_check
    CHECK (status IN ('OPEN', 'RESOLVED'));

CREATE UNIQUE INDEX IF NOT EXISTS reconciliation_breaks_open_once
    ON reconciliation_breaks (settlement_id, break_type)
    WHERE status = 'OPEN';

CREATE INDEX IF NOT EXISTS reconciliation_breaks_status_idx
    ON reconciliation_breaks (status, break_type);

CREATE INDEX IF NOT EXISTS reconciliation_actions_break_id_idx
    ON reconciliation_actions (break_id);

CREATE INDEX IF NOT EXISTS settlement_instructions_asset_status_idx
    ON settlement_instructions (asset_id, status);
