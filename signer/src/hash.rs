use sha2::{Digest, Sha256};
use solana_sdk::pubkey::Pubkey;
use subtle::ConstantTimeEq;
use uuid::Uuid;

/// SHA-256(settlement_id || mint || source || destination || amount_raw || nonce_account)。
/// UUID 16 字节，pubkey 32 字节，amount_raw 为 8 字节小端。
pub fn signed_payload_hash(
    settlement_id: Uuid,
    mint: &Pubkey,
    source: &Pubkey,
    destination: &Pubkey,
    amount_raw: u64,
    nonce_account: &Pubkey,
) -> [u8; 32] {
    let mut hasher = Sha256::new();
    hasher.update(settlement_id.as_bytes());
    hasher.update(mint.as_ref());
    hasher.update(source.as_ref());
    hasher.update(destination.as_ref());
    hasher.update(amount_raw.to_le_bytes());
    hasher.update(nonce_account.as_ref());
    hasher.finalize().into()
}

pub fn hash_eq(left: &[u8], right: &[u8]) -> bool {
    left.len() == right.len() && bool::from(left.ct_eq(right))
}

pub fn parse_hash_hex(value: &str) -> Option<[u8; 32]> {
    let bytes = hex::decode(value.trim()).ok()?;
    bytes.try_into().ok()
}
