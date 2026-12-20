-- settlement-worker recovery: a row that already has a signature must rebroadcast
-- the original bytes. Rebuilding would require a second signature.
ALTER TABLE settlement_instructions
    ADD COLUMN IF NOT EXISTS signed_tx BYTEA,
    ADD COLUMN IF NOT EXISTS nonce_blockhash TEXT;

COMMENT ON COLUMN settlement_instructions.signed_tx IS
    'Bincode-serialized signed transaction returned by signer. Rebroadcast uses these bytes.';

COMMENT ON COLUMN settlement_instructions.nonce_blockhash IS
    'Durable nonce value captured at sign time. Confirmation compares it with the live nonce.';
