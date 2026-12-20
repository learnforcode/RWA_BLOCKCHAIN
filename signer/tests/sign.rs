mod common;

use common::{encode_tx, settle_ix, unsigned_tx, Fixture, Mutate, SETTLE_PROGRAM_ID};
use signer::{
    hash::signed_payload_hash,
    service::SignRequest,
    validate::TOKEN_PROGRAM_ID,
    SignError,
};
use solana_instruction::{AccountMeta, Instruction};
use solana_sdk::{
    signer::{keypair::Keypair, Signer},
    transaction::VersionedTransaction,
};
use uuid::Uuid;

fn request(fx: &Fixture, tx: &VersionedTransaction, hash: [u8; 32]) -> SignRequest {
    SignRequest {
        settlement_id: fx.settlement_id.to_string(),
        signed_payload_hash: hex::encode(hash),
        unsigned_tx: encode_tx(tx),
    }
}

#[test]
fn valid_three_instruction_tx_returns_stable_signature() {
    let fx = Fixture::new();
    let service = fx.service();
    let tx = fx.three_ix_unsigned();
    let req = request(&fx, &tx, fx.payload_hash());
    let first = service.sign(req).expect("first sign");
    let second = service
        .sign(request(&fx, &tx, fx.payload_hash()))
        .expect("second sign");
    assert_eq!(first.signature, second.signature);
    assert_eq!(first.signed_tx, second.signed_tx);
    assert!(!first.signature.is_empty());
}

#[test]
fn mutated_amount_mint_destination_or_nonce_is_hash_mismatch() {
    let fx = Fixture::new();
    let alt_nonce = Keypair::new_from_array([13u8; 32]).pubkey();
    let mut nonces = std::collections::HashSet::new();
    nonces.insert(fx.nonce);
    nonces.insert(alt_nonce);
    let service = signer::service::SignerService::new(
        fx.authority.insecure_clone(),
        None,
        SETTLE_PROGRAM_ID,
        nonces,
        std::collections::HashSet::new(),
    );
    let original = fx.payload_hash();

    // 两指令交易避开 ATA 一致性检查，确保失败原因落在摘要上。
    let cases = [
        fx.build_unsigned(false, Some(Mutate::Amount(1))),
        fx.build_unsigned(
            false,
            Some(Mutate::Mint(Keypair::new_from_array([11u8; 32]).pubkey())),
        ),
        fx.build_unsigned(
            false,
            Some(Mutate::Destination(
                Keypair::new_from_array([12u8; 32]).pubkey(),
            )),
        ),
        fx.build_unsigned(false, Some(Mutate::Nonce(alt_nonce))),
    ];
    for tx in cases {
        let err = service.sign(request(&fx, &tx, original)).unwrap_err();
        assert_eq!(err, SignError::HashMismatch);
    }
}

#[test]
fn extra_spl_transfer_is_program_not_allowed() {
    let fx = Fixture::new();
    let service = fx.service();
    let payer = fx.authority.pubkey();
    let nonce_ix = solana_system_interface::instruction::advance_nonce_account(&fx.nonce, &payer);
    let ata = common::create_ata_ix(payer, fx.destination, fx.dest_owner, fx.mint);
    let settle = settle_ix(
        payer,
        payer,
        fx.source,
        fx.destination,
        fx.mint,
        common::settlement_pda(&fx.settlement_id),
        fx.settlement_id,
        fx.amount_raw,
    );
    let transfer = Instruction {
        program_id: TOKEN_PROGRAM_ID,
        accounts: vec![
            AccountMeta::new(fx.source, false),
            AccountMeta::new(fx.destination, false),
            AccountMeta::new_readonly(payer, true),
        ],
        data: vec![3, 1, 0, 0, 0, 0, 0, 0, 0],
    };
    let tx = unsigned_tx(payer, &[nonce_ix, ata, transfer, settle]);
    let err = service
        .sign(request(&fx, &tx, fx.payload_hash()))
        .unwrap_err();
    assert_eq!(err, SignError::ProgramNotAllowed);
}

#[test]
fn pda_seed_mismatch_is_rejected() {
    let fx = Fixture::new();
    let service = fx.service();
    let tx = fx.build_unsigned(
        true,
        Some(Mutate::Pda(Keypair::new_from_array([21u8; 32]).pubkey())),
    );
    let err = service
        .sign(request(&fx, &tx, fx.payload_hash()))
        .unwrap_err();
    assert_eq!(err, SignError::AccountMismatch);
}

#[test]
fn already_signed_tx_is_rejected() {
    let fx = Fixture::new();
    let service = fx.service();
    let unsigned = fx.three_ix_unsigned();
    let signed =
        VersionedTransaction::try_new(unsigned.message, &[&fx.authority]).expect("local sign");
    let err = service
        .sign(request(&fx, &signed, fx.payload_hash()))
        .unwrap_err();
    assert_eq!(err, SignError::AlreadySigned);
}

#[test]
fn two_instruction_tx_without_ata_is_accepted() {
    let fx = Fixture::new();
    let service = fx.service();
    let tx = fx.build_unsigned(false, None);
    service
        .sign(request(&fx, &tx, fx.payload_hash()))
        .expect("nonce + settle");
}

#[test]
fn request_settlement_id_must_match_instruction() {
    let fx = Fixture::new();
    let service = fx.service();
    let other = Uuid::parse_str("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee").unwrap();
    let tx = fx.build_unsigned(true, Some(Mutate::SettlementId(other)));
    let hash = signed_payload_hash(
        other,
        &fx.mint,
        &fx.source,
        &fx.destination,
        fx.amount_raw,
        &fx.nonce,
    );
    let err = service.sign(request(&fx, &tx, hash)).unwrap_err();
    assert_eq!(err, SignError::AccountMismatch);
}

#[test]
fn garbage_bytes_are_bad_transaction() {
    let fx = Fixture::new();
    let service = fx.service();
    let err = service
        .sign(SignRequest {
            settlement_id: fx.settlement_id.to_string(),
            signed_payload_hash: hex::encode(fx.payload_hash()),
            unsigned_tx: "%%%".into(),
        })
        .unwrap_err();
    assert_eq!(err, SignError::BadTransaction);
}
