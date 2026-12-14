use anchor_lang::prelude::*;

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
