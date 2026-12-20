use std::collections::HashSet;

use solana_sdk::{
    pubkey::Pubkey,
    signature::Signature,
    transaction::VersionedTransaction,
};
use solana_message::VersionedMessage;
use solana_system_interface::{instruction::SystemInstruction, program as system_program};
use uuid::Uuid;

use crate::{
    error::SignError,
    hash::{hash_eq, signed_payload_hash},
};

pub const SETTLEMENT_SEED: &[u8] = b"settlement";
pub const TOKEN_PROGRAM_ID: Pubkey =
    solana_sdk::pubkey!("TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA");
pub const TOKEN_2022_PROGRAM_ID: Pubkey =
    solana_sdk::pubkey!("TokenzQdBNbLqP5VEhdkAS6EPFLC1PHnBqCXEpPxuEb");
pub const ASSOCIATED_TOKEN_PROGRAM_ID: Pubkey =
    solana_sdk::pubkey!("ATokenGPvbdGVxr1b2hvZbsiqW5xWH25efTNsLJA8knL");
pub const RECENT_BLOCKHASHES_SYSVAR: Pubkey =
    solana_sdk::pubkey!("SysvarRecentB1ockHashes11111111111111111111");

#[derive(Clone)]
pub struct Policy {
    pub settle_program_id: Pubkey,
    pub authority: Pubkey,
    pub nonce_accounts: HashSet<Pubkey>,
    pub fee_payers: HashSet<Pubkey>,
    pub held_keys: HashSet<Pubkey>,
}

#[derive(Debug, Clone)]
pub struct ParsedSettle {
    pub settlement_id: Uuid,
    pub amount_raw: u64,
    pub payer: Pubkey,
    pub authority: Pubkey,
    pub source: Pubkey,
    pub destination: Pubkey,
    pub mint: Pubkey,
    pub nonce_account: Pubkey,
}

pub fn decode_unsigned_tx(bytes: &[u8]) -> Result<VersionedTransaction, SignError> {
    let tx: VersionedTransaction = bincode::deserialize(bytes).map_err(|_| SignError::BadTransaction)?;
    if tx.signatures.is_empty() {
        return Err(SignError::BadTransaction);
    }
    if tx.signatures.iter().any(|sig| *sig != Signature::default()) {
        return Err(SignError::AlreadySigned);
    }
    Ok(tx)
}

pub fn validate_transaction(
    tx: &VersionedTransaction,
    request_id: Uuid,
    expected_hash: &[u8; 32],
    policy: &Policy,
) -> Result<ParsedSettle, SignError> {
    reject_unresolved_lookups(&tx.message)?;
    let keys = static_keys(&tx.message)?;
    let header = message_header(&tx.message)?;
    if keys.is_empty() || tx.signatures.len() != header.num_required_signatures as usize {
        return Err(SignError::BadTransaction);
    }

    let instructions = tx.message.instructions();
    if instructions.len() < 2 || instructions.len() > 3 {
        return Err(SignError::ProgramNotAllowed);
    }

    let nonce_account = parse_nonce_instruction(&instructions[0], keys, policy)?;
    let settle_ix = if instructions.len() == 3 {
        parse_ata_instruction(&instructions[1], keys)?;
        &instructions[2]
    } else {
        &instructions[1]
    };
    if program_id(settle_ix, keys)? != policy.settle_program_id {
        return Err(SignError::ProgramNotAllowed);
    }
    if instructions
        .iter()
        .filter(|ix| program_id(ix, keys).ok() == Some(policy.settle_program_id))
        .count()
        != 1
    {
        return Err(SignError::ProgramNotAllowed);
    }

    let parsed = parse_settle_instruction(settle_ix, keys, request_id, nonce_account, policy)?;
    if instructions.len() == 3 {
        check_ata_matches_settle(&instructions[1], keys, &parsed)?;
    }
    check_signers(keys, header.num_required_signatures as usize, &parsed, policy)?;

    let actual = signed_payload_hash(
        parsed.settlement_id,
        &parsed.mint,
        &parsed.source,
        &parsed.destination,
        parsed.amount_raw,
        &parsed.nonce_account,
    );
    if !hash_eq(&actual, expected_hash) {
        return Err(SignError::HashMismatch);
    }
    Ok(parsed)
}

fn reject_unresolved_lookups(message: &VersionedMessage) -> Result<(), SignError> {
    match message {
        VersionedMessage::V0(msg) if !msg.address_table_lookups.is_empty() => {
            Err(SignError::BadTransaction)
        }
        _ => Ok(()),
    }
}

fn static_keys(message: &VersionedMessage) -> Result<&[Pubkey], SignError> {
    match message {
        VersionedMessage::Legacy(msg) => Ok(&msg.account_keys),
        VersionedMessage::V0(msg) => Ok(&msg.account_keys),
        VersionedMessage::V1(msg) => Ok(&msg.account_keys),
    }
}

fn message_header(message: &VersionedMessage) -> Result<solana_message::MessageHeader, SignError> {
    match message {
        VersionedMessage::Legacy(msg) => Ok(msg.header),
        VersionedMessage::V0(msg) => Ok(msg.header),
        VersionedMessage::V1(msg) => Ok(msg.header),
    }
}

fn program_id<'a>(
    ix: &'a solana_message::compiled_instruction::CompiledInstruction,
    keys: &'a [Pubkey],
) -> Result<Pubkey, SignError> {
    keys.get(ix.program_id_index as usize)
        .copied()
        .ok_or(SignError::BadTransaction)
}

fn ix_accounts(
    ix: &solana_message::compiled_instruction::CompiledInstruction,
    keys: &[Pubkey],
) -> Result<Vec<Pubkey>, SignError> {
    ix.accounts
        .iter()
        .map(|idx| {
            keys.get(*idx as usize)
                .copied()
                .ok_or(SignError::BadTransaction)
        })
        .collect()
}

fn parse_nonce_instruction(
    ix: &solana_message::compiled_instruction::CompiledInstruction,
    keys: &[Pubkey],
    policy: &Policy,
) -> Result<Pubkey, SignError> {
    if program_id(ix, keys)? != system_program::ID {
        return Err(SignError::ProgramNotAllowed);
    }
    let decoded: SystemInstruction =
        bincode::deserialize(&ix.data).map_err(|_| SignError::ProgramNotAllowed)?;
    if decoded != SystemInstruction::AdvanceNonceAccount {
        return Err(SignError::ProgramNotAllowed);
    }
    let accounts = ix_accounts(ix, keys)?;
    if accounts.len() < 3 {
        return Err(SignError::AccountMismatch);
    }
    if accounts[1] != RECENT_BLOCKHASHES_SYSVAR {
        return Err(SignError::AccountMismatch);
    }
    if !policy.nonce_accounts.contains(&accounts[0]) {
        return Err(SignError::AccountMismatch);
    }
    if !policy.held_keys.contains(&accounts[2]) {
        return Err(SignError::AccountMismatch);
    }
    Ok(accounts[0])
}

fn parse_ata_instruction(
    ix: &solana_message::compiled_instruction::CompiledInstruction,
    keys: &[Pubkey],
) -> Result<(), SignError> {
    if program_id(ix, keys)? != ASSOCIATED_TOKEN_PROGRAM_ID {
        return Err(SignError::ProgramNotAllowed);
    }
    // Create 的 data 为空或 [0]，CreateIdempotent 为 [1]。
    match ix.data.as_slice() {
        [] | [0] | [1] => Ok(()),
        _ => Err(SignError::ProgramNotAllowed),
    }
}

fn check_ata_matches_settle(
    ix: &solana_message::compiled_instruction::CompiledInstruction,
    keys: &[Pubkey],
    settle: &ParsedSettle,
) -> Result<(), SignError> {
    let accounts = ix_accounts(ix, keys)?;
    if accounts.len() < 6 {
        return Err(SignError::AccountMismatch);
    }
    let ata = accounts[1];
    let owner = accounts[2];
    let mint = accounts[3];
    let token_program = accounts[5];
    if mint != settle.mint || ata != settle.destination {
        return Err(SignError::AccountMismatch);
    }
    if token_program != TOKEN_PROGRAM_ID && token_program != TOKEN_2022_PROGRAM_ID {
        return Err(SignError::AccountMismatch);
    }
    let (derived, _) = Pubkey::find_program_address(
        &[owner.as_ref(), token_program.as_ref(), mint.as_ref()],
        &ASSOCIATED_TOKEN_PROGRAM_ID,
    );
    if derived != settle.destination {
        return Err(SignError::AccountMismatch);
    }
    Ok(())
}

fn parse_settle_instruction(
    ix: &solana_message::compiled_instruction::CompiledInstruction,
    keys: &[Pubkey],
    request_id: Uuid,
    nonce_account: Pubkey,
    policy: &Policy,
) -> Result<ParsedSettle, SignError> {
    let accounts = ix_accounts(ix, keys)?;
    if accounts.len() < 8 || ix.data.len() != 24 {
        return Err(SignError::AccountMismatch);
    }
    let mut settlement_bytes = [0u8; 16];
    settlement_bytes.copy_from_slice(&ix.data[..16]);
    let settlement_id = Uuid::from_bytes(settlement_bytes);
    if settlement_id != request_id {
        return Err(SignError::AccountMismatch);
    }
    let amount_raw = u64::from_le_bytes(ix.data[16..24].try_into().unwrap());
    if amount_raw == 0 {
        return Err(SignError::AccountMismatch);
    }

    let payer = accounts[0];
    let authority = accounts[1];
    let source = accounts[2];
    let destination = accounts[3];
    let mint = accounts[4];
    let pda = accounts[5];
    let token_program = accounts[6];
    let system = accounts[7];

    if authority != policy.authority {
        return Err(SignError::AccountMismatch);
    }
    if source == destination {
        return Err(SignError::AccountMismatch);
    }
    if token_program != TOKEN_PROGRAM_ID && token_program != TOKEN_2022_PROGRAM_ID {
        return Err(SignError::AccountMismatch);
    }
    if system != system_program::ID {
        return Err(SignError::AccountMismatch);
    }
    let (expected_pda, _) = Pubkey::find_program_address(
        &[SETTLEMENT_SEED, settlement_id.as_bytes()],
        &policy.settle_program_id,
    );
    if pda != expected_pda {
        return Err(SignError::AccountMismatch);
    }

    Ok(ParsedSettle {
        settlement_id,
        amount_raw,
        payer,
        authority,
        source,
        destination,
        mint,
        nonce_account,
    })
}

fn check_signers(
    keys: &[Pubkey],
    required: usize,
    parsed: &ParsedSettle,
    policy: &Policy,
) -> Result<(), SignError> {
    if required == 0 || required > keys.len() {
        return Err(SignError::BadTransaction);
    }
    let fee_payer = keys[0];
    if parsed.payer != fee_payer {
        return Err(SignError::AccountMismatch);
    }
    if fee_payer != policy.authority && !policy.fee_payers.contains(&fee_payer) {
        return Err(SignError::AccountMismatch);
    }
    if fee_payer != policy.authority && !policy.held_keys.contains(&fee_payer) {
        return Err(SignError::AccountMismatch);
    }

    let mut saw_authority = false;
    for key in keys.iter().take(required) {
        if !policy.held_keys.contains(key) {
            return Err(SignError::AccountMismatch);
        }
        if *key == policy.authority {
            saw_authority = true;
        }
    }
    if !saw_authority {
        return Err(SignError::AccountMismatch);
    }
    Ok(())
}
