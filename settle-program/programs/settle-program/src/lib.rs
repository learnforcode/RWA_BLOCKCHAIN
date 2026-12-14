pub mod constants;
pub mod error;
pub mod instructions;
pub mod state;

use anchor_lang::prelude::*;

pub use constants::*;
pub use instructions::*;
pub use state::*;

declare_id!("6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX");

#[program]
pub mod settle_program {
    use super::*;

    /// Transfer `amount_raw` from source to destination and create the settlement PDA.
    /// Instruction bytes are Borsh `SettleArgs` with no extra discriminator.
    #[instruction(discriminator = &[])]
    pub fn settle(ctx: Context<Settle>, args: SettleArgs) -> Result<()> {
        handler(ctx, args)
    }
}
