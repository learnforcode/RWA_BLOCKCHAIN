use anchor_lang::prelude::*;
use anchor_spl::token_interface::{self, Mint, TokenAccount, TokenInterface, TransferChecked};

use crate::{
    constants::SETTLEMENT_SEED,
    error::ErrorCode,
    state::{self, Settlement},
};

/// 指令参数。字段顺序就是线上的 Borsh 布局：先 16 字节结算号，再小端 u64 金额。
#[derive(AnchorSerialize, AnchorDeserialize, Clone, Debug)]
pub struct SettleArgs {
    pub settlement_id: [u8; 16],
    pub amount_raw: u64,
}

/// 账户顺序固定，和文档一致，链下不能调换：
/// 0 付租金的付款人，1 代币权限，2 源账户，3 目标账户，
/// 4 mint，5 结算 PDA，6 代币程序，7 系统程序。
#[derive(Accounts)]
pub struct Settle<'info> {
    /// 支付新建 PDA 的租金。可以和 authority 是同一个签名者。
    #[account(mut)]
    pub payer: Signer<'info>,
    /// 源代币账户的 owner 或 delegate，必须签名。
    pub authority: Signer<'info>,
    /// 不标 `mut`：两个都标 `mut` 时，Anchor 会在进入业务逻辑前
    /// 拒绝同一地址，到不了后面的 `SameAccount`。
    /// 交易本身仍把它们标成可写，代币程序认的是这个标志。
    pub source: InterfaceAccount<'info, TokenAccount>,
    pub destination: InterfaceAccount<'info, TokenAccount>,
    pub mint: InterfaceAccount<'info, Mint>,
    /// CHECK: 不使用 Anchor 的 `init`。`init` 会在转账之前建账户，还会写入账户鉴别符。
    /// 这里要先转账、再建账户，失败时整笔交易回滚。种子是 ["settlement", settlement_id]，
    /// 账户必须还不存在。
    #[account(mut)]
    pub settlement: UncheckedAccount<'info>,
    /// SPL Token 或 Token-2022，而且必须是该 mint 的 owner。
    pub token_program: Interface<'info, TokenInterface>,
    pub system_program: Program<'info, System>,
}

/// 先校验，再转账，最后建 PDA。任一步返回错误，前面的转账也会被回滚。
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
    // 失败的跨程序调用不会回到这里，后面的 msg! 不会执行。
    // 余额不够或目标账户会溢出时，要在调用代币程序之前打出 TransferFailed。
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
    // 系统程序建账户失败同样不会返回。租金不够或 PDA 上已有 lamports 时提前失败，
    // 已发生的转账随本指令回滚。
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
