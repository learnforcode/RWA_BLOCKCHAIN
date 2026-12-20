/// 签名失败只返回机器可读代码，不回显交易字节。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum SignError {
    HashMismatch,
    ProgramNotAllowed,
    AccountMismatch,
    AlreadySigned,
    BadTransaction,
}

impl SignError {
    pub fn code(self) -> &'static str {
        match self {
            Self::HashMismatch => "HASH_MISMATCH",
            Self::ProgramNotAllowed => "PROGRAM_NOT_ALLOWED",
            Self::AccountMismatch => "ACCOUNT_MISMATCH",
            Self::AlreadySigned => "ALREADY_SIGNED",
            Self::BadTransaction => "BAD_TRANSACTION",
        }
    }
}

impl std::fmt::Display for SignError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(self.code())
    }
}

impl std::error::Error for SignError {}
