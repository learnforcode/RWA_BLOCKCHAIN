#![allow(dead_code)]

use std::{collections::HashSet, net::SocketAddr, sync::Arc, time::Duration};

use rcgen::{
    BasicConstraints, Certificate, CertificateParams, DnType, ExtendedKeyUsagePurpose, IsCa,
    KeyPair, KeyUsagePurpose,
};
use signer::{
    hash::signed_payload_hash,
    http::{router, AppState},
    service::SignerService,
    tls::load_server_config,
    validate::{
        ASSOCIATED_TOKEN_PROGRAM_ID, SETTLEMENT_SEED, TOKEN_PROGRAM_ID,
    },
};
use solana_instruction::{AccountMeta, Instruction};
use solana_message::{Message, VersionedMessage};
use solana_sdk::{
    hash::Hash,
    pubkey::Pubkey,
    signature::Signature,
    signer::{keypair::Keypair, Signer},
    transaction::VersionedTransaction,
};
use solana_system_interface::{instruction as system_instruction, program as system_program};
use uuid::Uuid;

pub const SETTLE_PROGRAM_ID: Pubkey =
    solana_sdk::pubkey!("6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX");

pub struct Fixture {
    pub authority: Keypair,
    pub nonce: Pubkey,
    pub mint: Pubkey,
    pub source: Pubkey,
    pub dest_owner: Pubkey,
    pub destination: Pubkey,
    pub settlement_id: Uuid,
    pub amount_raw: u64,
}

impl Fixture {
    pub fn new() -> Self {
        let authority = Keypair::new_from_array([7u8; 32]);
        let dest_owner = Keypair::new_from_array([9u8; 32]).pubkey();
        let mint = Keypair::new_from_array([3u8; 32]).pubkey();
        let destination = Pubkey::find_program_address(
            &[
                dest_owner.as_ref(),
                TOKEN_PROGRAM_ID.as_ref(),
                mint.as_ref(),
            ],
            &ASSOCIATED_TOKEN_PROGRAM_ID,
        )
        .0;
        Self {
            authority,
            nonce: Keypair::new_from_array([5u8; 32]).pubkey(),
            mint,
            source: Keypair::new_from_array([4u8; 32]).pubkey(),
            dest_owner,
            destination,
            settlement_id: Uuid::parse_str("2c0e8a7b-91d4-4f6a-bc31-7a5e0d9c4b18").unwrap(),
            amount_raw: 250_000,
        }
    }

    pub fn service(&self) -> SignerService {
        let mut nonces = HashSet::new();
        nonces.insert(self.nonce);
        SignerService::new(
            self.authority.insecure_clone(),
            None,
            SETTLE_PROGRAM_ID,
            nonces,
            HashSet::new(),
        )
    }

    pub fn payload_hash(&self) -> [u8; 32] {
        signed_payload_hash(
            self.settlement_id,
            &self.mint,
            &self.source,
            &self.destination,
            self.amount_raw,
            &self.nonce,
        )
    }

    pub fn three_ix_unsigned(&self) -> VersionedTransaction {
        self.build_unsigned(true, None)
    }

    pub fn build_unsigned(
        &self,
        with_ata: bool,
        mutate: Option<Mutate>,
    ) -> VersionedTransaction {
        let mut settlement_id = self.settlement_id;
        let mut amount = self.amount_raw;
        let mut mint = self.mint;
        let mut destination = self.destination;
        let mut nonce = self.nonce;
        let mut pda = settlement_pda(&settlement_id);
        if let Some(m) = mutate {
            match m {
                Mutate::Amount(v) => amount = v,
                Mutate::Mint(v) => mint = v,
                Mutate::Destination(v) => destination = v,
                Mutate::Nonce(v) => nonce = v,
                Mutate::Pda(v) => pda = v,
                Mutate::SettlementId(v) => {
                    settlement_id = v;
                    pda = settlement_pda(&v);
                }
            }
        }

        let payer = self.authority.pubkey();
        let mut ixs = vec![system_instruction::advance_nonce_account(
            &nonce,
            &payer,
        )];
        if with_ata {
            ixs.push(create_ata_ix(payer, destination, self.dest_owner, mint));
        }
        ixs.push(settle_ix(
            payer,
            payer,
            self.source,
            destination,
            mint,
            pda,
            settlement_id,
            amount,
        ));
        unsigned_tx(payer, &ixs)
    }
}

pub enum Mutate {
    Amount(u64),
    Mint(Pubkey),
    Destination(Pubkey),
    Nonce(Pubkey),
    Pda(Pubkey),
    SettlementId(Uuid),
}

pub fn settlement_pda(id: &Uuid) -> Pubkey {
    Pubkey::find_program_address(&[SETTLEMENT_SEED, id.as_bytes()], &SETTLE_PROGRAM_ID).0
}

pub fn unsigned_tx(payer: Pubkey, ixs: &[Instruction]) -> VersionedTransaction {
    let msg = Message::new_with_blockhash(ixs, Some(&payer), &Hash::new_from_array([8u8; 32]));
    VersionedTransaction {
        signatures: vec![Signature::default(); msg.header.num_required_signatures as usize],
        message: VersionedMessage::Legacy(msg),
    }
}

pub fn settle_ix(
    payer: Pubkey,
    authority: Pubkey,
    source: Pubkey,
    destination: Pubkey,
    mint: Pubkey,
    pda: Pubkey,
    settlement_id: Uuid,
    amount_raw: u64,
) -> Instruction {
    let mut data = Vec::with_capacity(24);
    data.extend_from_slice(settlement_id.as_bytes());
    data.extend_from_slice(&amount_raw.to_le_bytes());
    Instruction {
        program_id: SETTLE_PROGRAM_ID,
        accounts: vec![
            AccountMeta::new(payer, true),
            AccountMeta::new_readonly(authority, true),
            AccountMeta::new(source, false),
            AccountMeta::new(destination, false),
            AccountMeta::new_readonly(mint, false),
            AccountMeta::new(pda, false),
            AccountMeta::new_readonly(TOKEN_PROGRAM_ID, false),
            AccountMeta::new_readonly(system_program::ID, false),
        ],
        data,
    }
}

pub fn create_ata_ix(payer: Pubkey, ata: Pubkey, owner: Pubkey, mint: Pubkey) -> Instruction {
    Instruction {
        program_id: ASSOCIATED_TOKEN_PROGRAM_ID,
        accounts: vec![
            AccountMeta::new(payer, true),
            AccountMeta::new(ata, false),
            AccountMeta::new_readonly(owner, false),
            AccountMeta::new_readonly(mint, false),
            AccountMeta::new_readonly(system_program::ID, false),
            AccountMeta::new_readonly(TOKEN_PROGRAM_ID, false),
        ],
        data: vec![],
    }
}

pub fn encode_tx(tx: &VersionedTransaction) -> String {
    use base64::{engine::general_purpose::STANDARD, Engine};
    STANDARD.encode(bincode::serialize(tx).unwrap())
}

pub struct TestCerts {
    pub ca_pem: String,
    pub server_cert_pem: String,
    pub server_key_pem: String,
    pub client_cert_pem: String,
    pub client_key_pem: String,
    pub wrong_client_cert_pem: String,
    pub wrong_client_key_pem: String,
}

pub fn generate_certs() -> TestCerts {
    let ca_key = KeyPair::generate().unwrap();
    let mut ca_params = CertificateParams::new(Vec::<String>::new()).unwrap();
    ca_params.is_ca = IsCa::Ca(BasicConstraints::Unconstrained);
    ca_params
        .distinguished_name
        .push(DnType::CommonName, "signer-test-ca");
    ca_params.key_usages = vec![
        KeyUsagePurpose::KeyCertSign,
        KeyUsagePurpose::CrlSign,
        KeyUsagePurpose::DigitalSignature,
    ];
    let ca_cert = ca_params.self_signed(&ca_key).unwrap();

    let (server_cert_pem, server_key_pem) = issue_cert(&ca_cert, &ca_key, "localhost", true);
    let (client_cert_pem, client_key_pem) =
        issue_cert(&ca_cert, &ca_key, "settlement-worker", false);

    let other_ca_key = KeyPair::generate().unwrap();
    let mut other_ca_params = CertificateParams::new(Vec::<String>::new()).unwrap();
    other_ca_params.is_ca = IsCa::Ca(BasicConstraints::Unconstrained);
    other_ca_params
        .distinguished_name
        .push(DnType::CommonName, "other-ca");
    let other_ca_cert = other_ca_params.self_signed(&other_ca_key).unwrap();
    let (wrong_client_cert_pem, wrong_client_key_pem) =
        issue_cert(&other_ca_cert, &other_ca_key, "settlement-worker", false);

    TestCerts {
        ca_pem: ca_cert.pem(),
        server_cert_pem,
        server_key_pem,
        client_cert_pem,
        client_key_pem,
        wrong_client_cert_pem,
        wrong_client_key_pem,
    }
}

fn issue_cert(ca_cert: &Certificate, ca_key: &KeyPair, san: &str, server: bool) -> (String, String) {
    let key = KeyPair::generate().unwrap();
    let mut params = CertificateParams::new(vec![san.to_string()]).unwrap();
    params.distinguished_name.push(DnType::CommonName, san);
    params.extended_key_usages = vec![if server {
        ExtendedKeyUsagePurpose::ServerAuth
    } else {
        ExtendedKeyUsagePurpose::ClientAuth
    }];
    let cert = params.signed_by(&key, ca_cert, ca_key).unwrap();
    (cert.pem(), key.serialize_pem())
}

pub async fn spawn_tls_server(
    service: SignerService,
    certs: &TestCerts,
    dir: &std::path::Path,
) -> SocketAddr {
    let cert_path = dir.join("server.pem");
    let key_path = dir.join("server.key");
    let ca_path = dir.join("ca.pem");
    std::fs::write(&cert_path, &certs.server_cert_pem).unwrap();
    std::fs::write(&key_path, &certs.server_key_pem).unwrap();
    std::fs::write(&ca_path, &certs.ca_pem).unwrap();

    let tls = load_server_config(&signer::config::TlsConfig {
        cert_path: cert_path.to_string_lossy().into(),
        key_path: key_path.to_string_lossy().into(),
        client_ca_path: ca_path.to_string_lossy().into(),
        client_san: Some("settlement-worker".into()),
    })
    .unwrap();

    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    listener.set_nonblocking(true).unwrap();
    let addr = listener.local_addr().unwrap();
    let app = router(AppState {
        service: Arc::new(service),
    });
    tokio::spawn(async move {
        axum_server::from_tcp_rustls(
            listener,
            axum_server::tls_rustls::RustlsConfig::from_config(tls),
        )
        .expect("tls listener")
        .serve(app.into_make_service())
        .await
        .unwrap();
    });
    tokio::time::sleep(Duration::from_millis(50)).await;
    addr
}

pub fn mtls_client(certs: &TestCerts, client_cert: &str, client_key: &str) -> reqwest::Client {
    let mut identity_pem = client_cert.as_bytes().to_vec();
    identity_pem.extend_from_slice(client_key.as_bytes());
    reqwest::Client::builder()
        .use_rustls_tls()
        .tls_built_in_root_certs(false)
        .add_root_certificate(reqwest::Certificate::from_pem(certs.ca_pem.as_bytes()).unwrap())
        .identity(reqwest::Identity::from_pem(&identity_pem).unwrap())
        .build()
        .unwrap()
}
