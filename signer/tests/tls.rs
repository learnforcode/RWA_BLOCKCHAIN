mod common;

use common::{encode_tx, generate_certs, mtls_client, spawn_tls_server, Fixture};
use serde_json::json;

#[tokio::test]
async fn mtls_sign_succeeds_with_worker_certificate() {
    let fx = Fixture::new();
    let certs = generate_certs();
    let dir = tempfile_dir();
    let addr = spawn_tls_server(fx.service(), &certs, dir.path()).await;
    let client = mtls_client(&certs, &certs.client_cert_pem, &certs.client_key_pem);
    let tx = fx.three_ix_unsigned();
    let resp = client
        .post(format!("https://localhost:{}/v1/sign", addr.port()))
        .json(&json!({
            "settlement_id": fx.settlement_id.to_string(),
            "signed_payload_hash": hex::encode(fx.payload_hash()),
            "unsigned_tx": encode_tx(&tx),
        }))
        .send()
        .await
        .expect("mtls request");
    assert_eq!(resp.status(), 200);
    let body: serde_json::Value = resp.json().await.unwrap();
    assert!(body["signature"].as_str().unwrap().len() > 20);
    assert!(body["signed_tx"].as_str().unwrap().len() > 20);
}

#[tokio::test]
async fn wrong_client_certificate_cannot_establish_tls() {
    let fx = Fixture::new();
    let certs = generate_certs();
    let dir = tempfile_dir();
    let addr = spawn_tls_server(fx.service(), &certs, dir.path()).await;
    let client = mtls_client(
        &certs,
        &certs.wrong_client_cert_pem,
        &certs.wrong_client_key_pem,
    );
    let err = client
        .get(format!("https://localhost:{}/ready", addr.port()))
        .send()
        .await
        .expect_err("wrong client cert must fail");
    assert!(err.is_connect() || err.is_request() || err.is_timeout() || err.to_string().contains("certificate") || err.to_string().contains("tls") || err.to_string().contains("handshake") || err.to_string().contains("error"));
}

#[tokio::test]
async fn missing_client_certificate_cannot_establish_tls() {
    let fx = Fixture::new();
    let certs = generate_certs();
    let dir = tempfile_dir();
    let addr = spawn_tls_server(fx.service(), &certs, dir.path()).await;
    let client = reqwest::Client::builder()
        .use_rustls_tls()
        .tls_built_in_root_certs(false)
        .add_root_certificate(reqwest::Certificate::from_pem(certs.ca_pem.as_bytes()).unwrap())
        .build()
        .unwrap();
    let result = client
        .get(format!("https://localhost:{}/ready", addr.port()))
        .send()
        .await;
    assert!(result.is_err());
}

fn tempfile_dir() -> TempDir {
    TempDir::new()
}

struct TempDir {
    path: std::path::PathBuf,
}

impl TempDir {
    fn new() -> Self {
        let path = std::env::temp_dir().join(format!(
            "signer-test-{}",
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        std::fs::create_dir_all(&path).unwrap();
        Self { path }
    }

    fn path(&self) -> &std::path::Path {
        &self.path
    }
}

impl Drop for TempDir {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.path);
    }
}
