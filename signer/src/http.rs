use std::sync::Arc;

use axum::{
    extract::{rejection::JsonRejection, State},
    http::StatusCode,
    response::{IntoResponse, Response},
    routing::{get, post},
    Json, Router,
};

use crate::{
    error::SignError,
    service::{SignRequest, SignerService},
};

#[derive(Clone)]
pub struct AppState {
    pub service: Arc<SignerService>,
}

pub fn router(state: AppState) -> Router {
    Router::new()
        .route("/ready", get(ready))
        .route("/v1/sign", post(sign))
        .with_state(state)
}

async fn ready(State(state): State<AppState>) -> impl IntoResponse {
    let mut body = serde_json::json!({
        "ready": true,
        "authority": state.service.authority_pubkey().to_string(),
    });
    if let Some(fee_payer) = state.service.fee_payer_pubkey() {
        body["fee_payer"] = serde_json::Value::String(fee_payer.to_string());
    }
    Json(body)
}

async fn sign(
    State(state): State<AppState>,
    payload: Result<Json<SignRequest>, JsonRejection>,
) -> Response {
    let Json(req) = match payload {
        Ok(req) => req,
        Err(_) => return reject(SignError::BadTransaction),
    };
    match state.service.sign(req) {
        Ok(resp) => (StatusCode::OK, Json(resp)).into_response(),
        Err(err) => reject(err),
    }
}

fn reject(err: SignError) -> Response {
    tracing::info!(code = err.code(), "rejected settlement transaction");
    (StatusCode::BAD_REQUEST, err.code()).into_response()
}
