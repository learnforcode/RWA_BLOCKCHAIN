use std::sync::Arc;

use signer::{
    config::Config,
    http::{router, AppState},
    keys::disable_core_dumps,
    service::SignerService,
    tls::load_server_config,
};

#[tokio::main]
async fn main() {
    disable_core_dumps();
    tracing_subscriber::fmt()
        .json()
        .with_env_filter(
            tracing_subscriber::EnvFilter::try_from_default_env()
                .unwrap_or_else(|_| tracing_subscriber::EnvFilter::new("info")),
        )
        .init();

    if let Err(err) = run().await {
        tracing::error!(error = %err, "signer stopped");
        std::process::exit(1);
    }
}

async fn run() -> Result<(), String> {
    let cfg = Config::from_env()?;
    tracing::info!(
        authority = %solana_sdk::signer::Signer::pubkey(&cfg.authority),
        listen = %cfg.listen,
        "signer loaded authority key"
    );

    let tls = load_server_config(&cfg.tls)?;
    let service = Arc::new(SignerService::new(
        cfg.authority,
        cfg.fee_payer,
        cfg.settle_program_id,
        cfg.nonce_accounts,
        cfg.fee_payers,
    ));
    let app = router(AppState { service });
    axum_server::bind_rustls(cfg.listen, axum_server::tls_rustls::RustlsConfig::from_config(tls))
        .serve(app.into_make_service())
        .await
        .map_err(|err| err.to_string())
}
