use anchor_lang::prelude::*;

/// 业务错误。`#[msg]` 的文字要和日志里的 `result:err <名字>` 一致。
/// Anchor 从 6000 起按枚举顺序编号，测试只核对日志里的名字。
#[error_code]
pub enum ErrorCode {
    #[msg("AlreadySettled")]
    AlreadySettled,
    #[msg("MintMismatch")]
    MintMismatch,
    #[msg("SameAccount")]
    SameAccount,
    #[msg("BadTokenProgram")]
    BadTokenProgram,
    #[msg("BadSeeds")]
    BadSeeds,
    #[msg("ZeroAmount")]
    ZeroAmount,
}
