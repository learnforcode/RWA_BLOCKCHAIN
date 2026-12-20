use std::collections::HashSet;

use base64::{engine::general_purpose::STANDARD, Engine};
use serde::{Deserialize, Serialize};
use solana_sdk::{
    signature::Signature,
    signer::{keypair::Keypair, Signer},
    transaction::VersionedTransaction,
};
use uuid::Uuid;

use crate::{
    error::SignError,
    hash::parse_hash_hex,
    validate::{decode_unsigned_tx, validate_transaction, Policy},
};

#[derive(Debug, Deserialize)]
pub struct SignRequest {
    pub settlement_id: String,
    pub signed_payload_hash: String,
    pub unsigned_tx: String,
}

#[derive(Debug, Serialize)]
pub struct SignResponse {
    pub signature: String,
    pub signed_tx: String,
}

pub struct SignerService {
    authority: Keypair,
    fee_payer: Option<Keypair>,
    policy: Policy,
}

impl SignerService {
    pub fn new(
        authority: Keypair,
        fee_payer: Option<Keypair>,
        settle_program_id: solana_sdk::pubkey::Pubkey,
        nonce_accounts: HashSet<solana_sdk::pubkey::Pubkey>,
        mut fee_payers: HashSet<solana_sdk::pubkey::Pubkey>,
    ) -> Self {
        let mut held_keys = HashSet::new();
        held_keys.insert(authority.pubkey());
        if let Some(kp) = fee_payer.as_ref() {
            held_keys.insert(kp.pubkey());
            fee_payers.insert(kp.pubkey());
        }
        Self {
            policy: Policy {
                settle_program_id,
                authority: authority.pubkey(),
                nonce_accounts,
                fee_payers,
                held_keys,
            },
            authority,
            fee_payer,
        }
    }

    pub fn authority_pubkey(&self) -> solana_sdk::pubkey::Pubkey {
        self.authority.pubkey()
    }

    pub fn fee_payer_pubkey(&self) -> Option<solana_sdk::pubkey::Pubkey> {
        self.fee_payer.as_ref().map(Signer::pubkey)
    }

    pub fn sign(&self, req: SignRequest) -> Result<SignResponse, SignError> {
        let settlement_id =
            Uuid::parse_str(req.settlement_id.trim()).map_err(|_| SignError::BadTransaction)?;
        let expected_hash = parse_hash_hex(&req.signed_payload_hash).ok_or(SignError::HashMismatch)?;
        let mut unsigned_bytes = STANDARD
            .decode(req.unsigned_tx.trim())
            .map_err(|_| SignError::BadTransaction)?;
        let tx = decode_unsigned_tx(&unsigned_bytes)?;
        let parsed = match validate_transaction(&tx, settlement_id, &expected_hash, &self.policy) {
            Ok(parsed) => parsed,
            Err(err) => {
                unsigned_bytes.fill(0);
                return Err(err);
            }
        };

        tracing::info!(
            settlement_id = %parsed.settlement_id,
            instruction_count = tx.message.instructions().len(),
            "signing settlement transaction"
        );

        let signed = self.sign_validated(tx)?;
        unsigned_bytes.fill(0);

        let signature = signed
            .signatures
            .first()
            .copied()
            .unwrap_or(Signature::default());
        let signed_bytes = bincode::serialize(&signed).map_err(|_| SignError::BadTransaction)?;
        Ok(SignResponse {
            signature: signature.to_string(),
            signed_tx: STANDARD.encode(signed_bytes),
        })
    }

    fn sign_validated(&self, tx: VersionedTransaction) -> Result<VersionedTransaction, SignError> {
        match self.fee_payer.as_ref() {
            Some(fee_payer) if fee_payer.pubkey() != self.authority.pubkey() => {
                VersionedTransaction::try_new(tx.message, &[&self.authority, fee_payer])
                    .map_err(|_| SignError::AccountMismatch)
            }
            _ => VersionedTransaction::try_new(tx.message, &[&self.authority])
                .map_err(|_| SignError::AccountMismatch),
        }
    }
}
