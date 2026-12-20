pub mod constants;
pub mod error;
pub mod instructions;
pub mod state;

use anchor_lang::prelude::*;

// Anchor 1.2 的程序宏会在 crate 根查找 `Settle` 和它生成的客户端账户模块。
// 这些类型定义在子模块里，必须再导出到根上，否则编译报 unresolved import。
pub use constants::*;
pub use instructions::*;
pub use state::*;

declare_id!("6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX");

#[program]
pub mod settle_program {
    use super::*;

    /// 把 `amount_raw` 从源代币账户转到目标账户，并在同一笔交易里创建结算 PDA。
    ///
    /// `discriminator = &[]` 去掉 Anchor 默认的 8 字节指令号。
    /// 链上收到的字节就是 Borsh 编码的 `SettleArgs`，方便链下按文档直接组交易。
    #[instruction(discriminator = &[])]
    pub fn settle(ctx: Context<Settle>, args: SettleArgs) -> Result<()> {
        handler(ctx, args)
    }
}
