use anchor_lang::prelude::*;

/// PDA 种子的第一段。完整种子是 `["settlement", settlement_id]`。
#[constant]
pub const SETTLEMENT_SEED: &[u8] = b"settlement";
