use std::{collections::HashSet, env, net::SocketAddr, str::FromStr};

use solana_sdk::pubkey::Pubkey;

use crate::keys::{load_keypair_fd, load_keypair_file};
use solana_sdk::signer::{keypair::Keypair, Signer};

#[derive(Debug, Clone)]
pub struct TlsConfig {
    pub cert_path: String,
    pub key_path: String,
    pub client_ca_path: String,
    pub client_san: Option<String>,
}

pub struct Config {
    pub listen: SocketAddr,
    pub settle_program_id: Pubkey,
    pub nonce_accounts: HashSet<Pubkey>,
    pub fee_payers: HashSet<Pubkey>,
    pub authority: Keypair,
    pub fee_payer: Option<Keypair>,
    pub tls: TlsConfig,
}

impl Config {
    pub fn from_env() -> Result<Self, String> {
        let listen = env_or("LISTEN_ADDR", "127.0.0.1:8443")
            .parse()
            .map_err(|err| format!("LISTEN_ADDR: {err}"))?;
        let settle_program_id = parse_pubkey(&required("SETTLE_PROGRAM_ID")?)?;
        let nonce_accounts = parse_pubkey_set(&required("NONCE_ACCOUNTS")?)?;
        if nonce_accounts.is_empty() {
            return Err("NONCE_ACCOUNTS must contain at least one account".into());
        }
        let authority = load_authority()?;
        let fee_payer = load_optional_fee_payer()?;
        let mut fee_payers = parse_pubkey_set(&env_or("FEE_PAYER_ALLOWLIST", ""))?;
        if let Some(kp) = fee_payer.as_ref() {
            fee_payers.insert(kp.pubkey());
        }
        Ok(Self {
            listen,
            settle_program_id,
            nonce_accounts,
            fee_payers,
            authority,
            fee_payer,
            tls: TlsConfig {
                cert_path: required("TLS_CERT_PATH")?,
                key_path: required("TLS_KEY_PATH")?,
                client_ca_path: required("TLS_CLIENT_CA_PATH")?,
                client_san: optional("TLS_CLIENT_SAN"),
            },
        })
    }
}

fn load_authority() -> Result<Keypair, String> {
    if let Some(fd) = optional("AUTHORITY_KEYPAIR_FD") {
        let fd: i32 = fd.parse().map_err(|err| format!("AUTHORITY_KEYPAIR_FD: {err}"))?;
        return load_keypair_fd(fd).map_err(|err| format!("AUTHORITY_KEYPAIR_FD: {err}"));
    }
    let path = required("AUTHORITY_KEYPAIR_PATH")?;
    load_keypair_file(path).map_err(|err| format!("AUTHORITY_KEYPAIR_PATH: {err}"))
}

fn load_optional_fee_payer() -> Result<Option<Keypair>, String> {
    if let Some(fd) = optional("FEE_PAYER_KEYPAIR_FD") {
        let fd: i32 = fd.parse().map_err(|err| format!("FEE_PAYER_KEYPAIR_FD: {err}"))?;
        return load_keypair_fd(fd)
            .map(Some)
            .map_err(|err| format!("FEE_PAYER_KEYPAIR_FD: {err}"));
    }
    match optional("FEE_PAYER_KEYPAIR_PATH") {
        Some(path) => load_keypair_file(path)
            .map(Some)
            .map_err(|err| format!("FEE_PAYER_KEYPAIR_PATH: {err}")),
        None => Ok(None),
    }
}

fn parse_pubkey(value: &str) -> Result<Pubkey, String> {
    Pubkey::from_str(value.trim()).map_err(|_| format!("invalid pubkey: {value}"))
}

fn parse_pubkey_set(value: &str) -> Result<HashSet<Pubkey>, String> {
    let mut out = HashSet::new();
    for part in value.split(',') {
        let part = part.trim();
        if part.is_empty() {
            continue;
        }
        out.insert(parse_pubkey(part)?);
    }
    Ok(out)
}

fn required(key: &str) -> Result<String, String> {
    optional(key).ok_or_else(|| format!("{key} is required"))
}

fn optional(key: &str) -> Option<String> {
    env::var(key)
        .ok()
        .map(|v| v.trim().to_string())
        .filter(|v| !v.is_empty())
}

fn env_or(key: &str, fallback: &str) -> String {
    optional(key).unwrap_or_else(|| fallback.to_string())
}
