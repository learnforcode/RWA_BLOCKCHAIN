use anchor_lang::prelude::*;
use anchor_spl::token_interface::{self, Mint, TokenAccount, TokenInterface, TransferChecked};

use crate::{
    constants::SETTLEMENT_SEED,
    error::ErrorCode,
    state::{self, Settlement},
};

/// Instruction payload after Anchor's empty discriminator. Borsh layout is
/// `settlement_id` then `amount_raw`.
#[derive(AnchorSerialize, AnchorDeserialize, Clone, Debug)]
pub struct SettleArgs {
    pub settlement_id: [u8; 16],
    pub amount_raw: u64,
}

#[derive(Accounts)]
pub struct Settle<'info> {
    #[account(mut)]
    pub payer: Signer<'info>,
    pub authority: Signer<'info>,
    /// Not marked `mut`: Anchor rejects two `mut` accounts that share a pubkey
    /// before this instruction can return `SameAccount`. The transaction still
    /// marks both writable, which is what the token program checks.
    pub source: InterfaceAccount<'info, TokenAccount>,
    pub destination: InterfaceAccount<'info, TokenAccount>,
    pub mint: InterfaceAccount<'info, Mint>,
    /// CHECK: Created in this instruction, after the token transfer.
    /// Seeds are ["settlement", settlement_id]. The account must not already exist.
    #[account(mut)]
    pub settlement: UncheckedAccount<'info>,
    pub token_program: Interface<'info, TokenInterface>,
    pub system_program: Program<'info, System>,
}

pub fn handler(ctx: Context<Settle>, args: SettleArgs) -> Result<()> {
    let mint = ctx.accounts.mint.key();
    let settlement_id = args.settlement_id;
    let amount_raw = args.amount_raw;

    if ctx.accounts.mint.to_account_info().owner != ctx.accounts.token_program.key {
        return reject(&settlement_id, &mint, amount_raw, ErrorCode::BadTokenProgram);
    }

    let (expected, bump) = Pubkey::find_program_address(
        &[SETTLEMENT_SEED, settlement_id.as_ref()],
        ctx.program_id,
    );
    if ctx.accounts.settlement.key() != expected {
        return reject(&settlement_id, &mint, amount_raw, ErrorCode::BadSeeds);
    }
    if !ctx.accounts.settlement.data_is_empty() {
        return reject(&settlement_id, &mint, amount_raw, ErrorCode::AlreadySettled);
    }

    if ctx.accounts.source.key() == ctx.accounts.destination.key() {
        return reject(&settlement_id, &mint, amount_raw, ErrorCode::SameAccount);
    }
    if ctx.accounts.source.mint != mint || ctx.accounts.destination.mint != mint {
        return reject(&settlement_id, &mint, amount_raw, ErrorCode::MintMismatch);
    }
    if amount_raw == 0 {
        return reject(&settlement_id, &mint, amount_raw, ErrorCode::ZeroAmount);
    }
    // A failed CPI aborts this program without returning, so balance failures
    // have to be reported before the token program is invoked.
    if ctx.accounts.source.amount < amount_raw
        || ctx
            .accounts
            .destination
            .amount
            .checked_add(amount_raw)
            .is_none()
    {
        msg!(
            "settlement:{} mint:{} amount:{} result:err TransferFailed",
            state::format_settlement_id(&settlement_id),
            mint,
            amount_raw
        );
        return Err(ProgramError::InsufficientFunds.into());
    }

    let transfer = token_interface::transfer_checked(
        CpiContext::new(
            ctx.accounts.token_program.key(),
            TransferChecked {
                from: ctx.accounts.source.to_account_info(),
                mint: ctx.accounts.mint.to_account_info(),
                to: ctx.accounts.destination.to_account_info(),
                authority: ctx.accounts.authority.to_account_info(),
            },
        ),
        amount_raw,
        ctx.accounts.mint.decimals,
    );
    if let Err(err) = transfer {
        msg!(
            "settlement:{} mint:{} amount:{} result:err TransferFailed",
            state::format_settlement_id(&settlement_id),
            mint,
            amount_raw
        );
        return Err(err);
    }

    let rent = Rent::get()?.minimum_balance(Settlement::LEN);
    // Same as the transfer: a failed system CPI does not return here.
    if ctx.accounts.payer.lamports() < rent || ctx.accounts.settlement.lamports() != 0 {
        msg!(
            "settlement:{} mint:{} amount:{} result:err CreateAccountFailed",
            state::format_settlement_id(&settlement_id),
            mint,
            amount_raw
        );
        return Err(ProgramError::InsufficientFunds.into());
    }
    let bump_seed = [bump];
    let signer_seeds: &[&[u8]] = &[SETTLEMENT_SEED, settlement_id.as_ref(), &bump_seed];
    let create = anchor_lang::system_program::create_account(
        CpiContext::new_with_signer(
            ctx.accounts.system_program.key(),
            anchor_lang::system_program::CreateAccount {
                from: ctx.accounts.payer.to_account_info(),
                to: ctx.accounts.settlement.to_account_info(),
            },
            &[signer_seeds],
        ),
        rent,
        Settlement::LEN as u64,
        ctx.program_id,
    );
    if let Err(err) = create {
        msg!(
            "settlement:{} mint:{} amount:{} result:err CreateAccountFailed",
            state::format_settlement_id(&settlement_id),
            mint,
            amount_raw
        );
        return Err(err);
    }

    let record = Settlement {
        settlement_id,
        mint,
        source: ctx.accounts.source.key(),
        destination: ctx.accounts.destination.key(),
        amount_raw,
        slot: Clock::get()?.slot,
    };
    {
        let mut data = ctx.accounts.settlement.try_borrow_mut_data()?;
        record.pack_into(&mut data)?;
    }

    msg!(
        "settlement:{} mint:{} amount:{} result:ok",
        state::format_settlement_id(&settlement_id),
        mint,
        amount_raw
    );
    Ok(())
}

fn reject(settlement_id: &[u8; 16], mint: &Pubkey, amount_raw: u64, error: ErrorCode) -> Result<()> {
    msg!(
        "settlement:{} mint:{} amount:{} result:err {}",
        state::format_settlement_id(settlement_id),
        mint,
        amount_raw,
        error_name(error)
    );
    Err(error.into())
}

fn error_name(error: ErrorCode) -> &'static str {
    match error {
        ErrorCode::AlreadySettled => "AlreadySettled",
        ErrorCode::MintMismatch => "MintMismatch",
        ErrorCode::SameAccount => "SameAccount",
        ErrorCode::BadTokenProgram => "BadTokenProgram",
        ErrorCode::BadSeeds => "BadSeeds",
        ErrorCode::ZeroAmount => "ZeroAmount",
    }
}
