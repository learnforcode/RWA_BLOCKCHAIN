<p align="right"><a href="#zh">中文</a> · <a href="#en">English</a></p>

<a id="zh"></a>

# RWA 交易与链上结算

把股票等传统金融资产做成链上代币，在链下完成订单和成交，在 Solana 上完成所有权交割。链下成交只表示业务上已执行；结算完成以链上交易达到 `finalized` 为准。

同一笔成交对应一条结算指令。链上程序 `settle` 用 `["settlement", settlement_id]` 创建 PDA，同一个结算编号只能成功划转一次。

## 程序

| 程序 | 作用 | 技术 | 状态 |
| --- | --- | --- | --- |
| `settle-program` | 按结算编号划转 SPL Token / Token-2022，并写入防重 PDA | Rust | 已有代码 |
| `trade-api` | 订单、成交落库，生成待结算指令 | Go、PostgreSQL | 已有代码 |
| `signer` | 校验结算交易并签名，不广播、不访问数据库 | Rust | 已有代码 |
| `settlement-worker` | 构建、广播、确认并回写结算状态 | Go | 已有代码 |
| `chain-indexer` | 把已最终确认的链上事件写入索引 | Go | 已有代码 |
| `reconciler` | 链上链下对账，冻结有冲突的资产 | Go | 已有代码 |
| `matching-engine` | 限价订单簿，把双边撮合提交给 `trade-api` | Go | 已有代码 |
| `web` | 下单、撤单、盘口、订单与结算状态 | TypeScript、React | 已有代码 |

开发顺序：`settle` → `trade-api`（可与 `settle` 并行）→ `signer` → `settlement-worker` → `chain-indexer` → `reconciler` → `trade-api` 撮合接口 → `matching-engine` → `web`。一笔撮合必须只生成一条结算指令。界面把已成交和已交割分开显示。

设计说明在 `docs/`：

- `docs/产品文档.md`
- `docs/技术实现文档.md`
- `docs/撮合与前端规划.md`
- `docs/programs/` 下各程序的实现约束

## 环境准备

本机是 Apple Silicon macOS。先装 Rust 和 Solana CLI。当前只编译和测试 `settle-program` 时，还不需要 Go 和 PostgreSQL。

### Rust

安装 [rustup](https://rustup.rs/)，使用 stable 工具链。`settle-program` 的 `edition` 是 2021，链上 crate 锁定为 Solana 2.3。

```bash
rustup default stable
rustc --version
cargo --version
```

### Solana CLI

安装与程序版本接近的 [Anza Solana CLI](https://docs.anza.xyz/cli/install)（2.3 或更新的 2.x）。本地校验器、空投和后续部署都用它。

```bash
sh -c "$(curl -sSfL https://release.anza.xyz/v2.3.13/install)"
solana --version
solana config set --url localhost
```

把安装脚本提示的 bin 目录加入 `PATH` 后再执行 `solana --version`。

### 编译依赖：pkg-config 和 OpenSSL

`cargo test` 会编译 `solana-program-test`，其中的 `openssl-sys` 要找到本机 OpenSSL。macOS 自带的 LibreSSL 不够用。

```bash
brew install pkgconf openssl@3
export OPENSSL_DIR="$(brew --prefix openssl@3)"
export PKG_CONFIG_PATH="$OPENSSL_DIR/lib/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"
```

这两行 `export` 建议写入 shell 配置。未设置时，构建会报 `Could not find openssl via pkg-config`。

### 后续服务才会用到

| 工具 | 用途 |
| --- | --- |
| Go 1.26+ | `trade-api`。其余 Go 服务仍按 1.22 及以上预留 |
| PostgreSQL 16+ | 订单、成交、结算指令、outbox、索引 |
| 双向 TLS 证书 | `settlement-worker` 调用 `signer` |

## 启动 trade-api

在 `trade-api` 目录启动。必填环境变量是 `DATABASE_URL` 和 `INTERNAL_TOKEN`。启动时会执行仓库根目录的 `migrations/`。`POST /internal/executions`、`POST /internal/matches`、`GET /internal/orders/open` 和 `POST /internal/orders/{id}/working` 需要请求头 `Authorization: Bearer $INTERNAL_TOKEN`。一笔撮合只生成一条结算指令。

```bash
cd trade-api
export DATABASE_URL=postgres://localhost/rwa
export INTERNAL_TOKEN=dev-token
go run ./cmd/trade-api
```

## 启动 signer

在 `signer` 目录启动。进程只监听内网 mTLS 端口，不连接数据库，也不访问 Solana RPC。热密钥从 `AUTHORITY_KEYPAIR_PATH` 或 `AUTHORITY_KEYPAIR_FD` 载入内存。`POST /v1/sign` 校验 nonce、可选 ATA 创建和 `settle` 指令后签名。

```bash
cd signer
export LISTEN_ADDR=127.0.0.1:8443
export SETTLE_PROGRAM_ID=6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX
export NONCE_ACCOUNTS=<nonce-account-pubkey>
export AUTHORITY_KEYPAIR_PATH=$HOME/.config/solana/id.json
export TLS_CERT_PATH=./certs/server.pem
export TLS_KEY_PATH=./certs/server.key
export TLS_CLIENT_CA_PATH=./certs/ca.pem
export TLS_CLIENT_SAN=settlement-worker
cargo run
```

## 启动 settlement-worker

在 `settlement-worker` 目录启动。进程领取 `PERSISTED` 指令，经 mTLS 调用 signer，先落签名再广播，等到 `finalized` 后把指令和成交写入终态。本进程不持有私钥。`SOLANA_RPC_URLS` 至少两个端点。`POST /internal/settlements/{id}/retry` 需要 `Authorization: Bearer $INTERNAL_TOKEN`。

```bash
cd settlement-worker
export DATABASE_URL=postgres://localhost/rwa
export INTERNAL_TOKEN=dev-token
export SOLANA_RPC_URLS=http://127.0.0.1:8899,http://127.0.0.1:8899
export AUTHORITY_PUBKEY=<authority-pubkey>
export NONCE_ACCOUNTS=<nonce-account-pubkey>
export SIGNER_URL=https://127.0.0.1:8443
export TLS_CERT_PATH=./certs/client.pem
export TLS_KEY_PATH=./certs/client.key
export TLS_CA_PATH=./certs/ca.pem
go run ./cmd/settlement-worker
```

## 启动 chain-indexer

在 `chain-indexer` 目录启动。进程从 `indexer_checkpoint` 追到当前 `finalized` 槽，再订阅新槽。只解析 `SETTLEMENT_PROGRAM_ID` 的日志，写入 `chain_events`。它不改成交和结算指令状态。检查点不存在时必须设置 `START_SLOT`，禁止从当前链头沉默开始。`SOLANA_RPC_URLS` 至少两个端点。

```bash
cd chain-indexer
export DATABASE_URL=postgres://localhost/rwa
export SOLANA_RPC_URLS=http://127.0.0.1:8899,http://127.0.0.1:8899
export SOLANA_WS_URL=ws://127.0.0.1:8900
export SETTLEMENT_PROGRAM_ID=6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX
export START_SLOT=0
go run ./cmd/chain-indexer
```

## 启动 reconciler

在 `reconciler` 目录启动。进程默认每 60 秒扫描一次：超过 5 分钟仍未完成的指令、过去 24 小时的 `FINALIZED` 抽查，以及索引里有、指令表没有的结算 ID。它只读链，不构建、不签名、不广播。`POST /internal/reconcile/{settlement_id}/resolve` 需要 `Authorization: Bearer $INTERNAL_TOKEN`。资产出现 `DB_FINAL_CHAIN_MISSING` 或 `AMOUNT_MISMATCH` 后，worker 不再领取该资产新的 `PERSISTED` 指令。

```bash
cd reconciler
export DATABASE_URL=postgres://localhost/rwa
export INTERNAL_TOKEN=dev-token
export SOLANA_RPC_URLS=http://127.0.0.1:8899,http://127.0.0.1:8899
export SETTLEMENT_PROGRAM_ID=6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX
go run ./cmd/reconciler
```

## 启动 matching-engine

在 `matching-engine` 目录启动。必填环境变量是 `TRADE_API_URL` 和 `INTERNAL_TOKEN`。进程不连接数据库，也不访问 Solana。启动时用 `GET /internal/orders/open` 恢复订单簿，恢复完成前 `/ready` 返回未就绪。盘口和最近成交走 `GET /market/assets/{asset_id}/book` 与 `/trades`，响应不含账户编号。本地撮合在 `trade-api` 接受 `POST /internal/matches` 之前不会记为成交。

```bash
cd matching-engine
export TRADE_API_URL=http://127.0.0.1:8080
export INTERNAL_TOKEN=dev-token
go run ./cmd/matching-engine
```

单元测试不依赖 `trade-api` 和校验器：

```bash
cd matching-engine
go test ./...
```

## 启动 web

先启动 `trade-api` 和 `matching-engine`。开发服务器把 `/v1` 代理到 `127.0.0.1:8080`，把 `/market` 代理到 `127.0.0.1:8084`。浏览器用已配置的业务 `account_id` 登录，不保存内部令牌，也不签署交割交易。已成交和已交割分开显示；结算状态不是 `FINALIZED` 时显示交割处理中。

```bash
cd web
npm install
npm run dev
```

```bash
cd web
npm test
```

单元测试不依赖校验器。存储测试在设置了 `DATABASE_URL` 时才会跑：

```bash
cd reconciler
go test ./...
```

单元测试不依赖校验器。存储测试在设置了 `DATABASE_URL` 时才会跑：

```bash
cd chain-indexer
go test ./...
```

单元测试不依赖校验器：

```bash
cd settlement-worker
go test ./...
```

测试使用夹具密钥和本地证书，不需要校验器：

```bash
cd signer
cargo test
```

## 运行结算程序测试

```bash
cd settle-program
cargo test
```

测试在进程内的 `solana-program-test` 里运行，不需要先启动校验器。

要在本地链上手动部署时，另开一个终端：

```bash
solana-test-validator
```

校验器数据写在仓库下的 `test-ledger/`，该目录已忽略，不要提交。

---

<a id="en"></a>

<p align="right"><a href="#zh">中文</a> · <a href="#en">English</a></p>

# RWA trading and on-chain settlement

Tokenize traditional financial assets such as equities, run orders and executions off chain, and settle ownership on Solana. An off-chain fill means the trade has executed. Settlement is complete only when the on-chain transaction reaches `finalized`.

Each fill maps to one settlement instruction. The on-chain program `settle` creates a PDA with seeds `["settlement", settlement_id]`. A settlement id can transfer tokens successfully only once.

## Programs

| Program | Role | Stack | Status |
| --- | --- | --- | --- |
| `settle-program` | Transfer SPL Token / Token-2022 for a settlement id and write the replay-protection PDA | Rust | Implemented |
| `trade-api` | Persist orders and fills, and create pending settlement instructions | Go, PostgreSQL | Implemented |
| `signer` | Validate and sign settlement transactions. It does not broadcast or use the database | Rust | Implemented |
| `settlement-worker` | Build, broadcast, confirm, and write back settlement status | Go | Implemented |
| `chain-indexer` | Index settlement events from finalized slots | Go | Implemented |
| `reconciler` | Compare on-chain and off-chain state, and freeze assets that conflict | Go | Implemented |
| `matching-engine` | Keep the limit order book and submit two-sided matches to `trade-api` | Go | Implemented |
| `web` | Place and cancel orders, show the book, and show order and settlement status | TypeScript, React | Implemented |

Build order: `settle` → `trade-api` (can proceed in parallel with `settle`) → `signer` → `settlement-worker` → `chain-indexer` → `reconciler` → matching API on `trade-api` → `matching-engine` → `web`. One match must create only one settlement instruction. The UI shows a fill and a completed settlement as separate states.

Design notes live under `docs/`:

- `docs/产品文档.md`
- `docs/技术实现文档.md`
- `docs/撮合与前端规划.md`
- Per-program constraints in `docs/programs/`

## Setup

The documented host is an Apple Silicon Mac. Install Rust and the Solana CLI first. Go and PostgreSQL are not required to build and test `settle-program` alone.

### Rust

Install [rustup](https://rustup.rs/) and use the stable toolchain. `settle-program` uses Rust edition 2021, and the on-chain crates are pinned to Solana 2.3.

```bash
rustup default stable
rustc --version
cargo --version
```

### Solana CLI

Install the [Anza Solana CLI](https://docs.anza.xyz/cli/install) close to the program version (2.3 or a newer 2.x). Use it for the local validator, airdrops, and later deploys.

```bash
sh -c "$(curl -sSfL https://release.anza.xyz/v2.3.13/install)"
solana --version
solana config set --url localhost
```

Add the bin directory printed by the installer to `PATH` before running `solana --version`.

### Build dependencies: pkg-config and OpenSSL

`cargo test` builds `solana-program-test`, and `openssl-sys` needs a local OpenSSL. The LibreSSL shipped with macOS is not sufficient.

```bash
brew install pkgconf openssl@3
export OPENSSL_DIR="$(brew --prefix openssl@3)"
export PKG_CONFIG_PATH="$OPENSSL_DIR/lib/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"
```

Put the two `export` lines in your shell profile. Without them, the build fails with `Could not find openssl via pkg-config`.

### Needed only for later services

| Tool | Use |
| --- | --- |
| Go 1.26+ | `trade-api`. The other Go services are still planned for Go 1.22 or newer |
| PostgreSQL 16+ | Orders, fills, settlement instructions, outbox, and the index |
| Mutual TLS certificates | `settlement-worker` calling `signer` |

## Run trade-api

Start it from the `trade-api` directory. `DATABASE_URL` and `INTERNAL_TOKEN` are required. Startup applies the SQL files in the repository `migrations/` directory. `POST /internal/executions`, `POST /internal/matches`, `GET /internal/orders/open`, and `POST /internal/orders/{id}/working` require the header `Authorization: Bearer $INTERNAL_TOKEN`. One match creates only one settlement instruction.

```bash
cd trade-api
export DATABASE_URL=postgres://localhost/rwa
export INTERNAL_TOKEN=dev-token
go run ./cmd/trade-api
```

## Run signer

Start it from the `signer` directory. The process listens only on an internal mTLS port. It does not connect to the database or Solana RPC. The hot key is loaded into memory from `AUTHORITY_KEYPAIR_PATH` or `AUTHORITY_KEYPAIR_FD`. `POST /v1/sign` checks the nonce instruction, the optional ATA create, and the `settle` instruction before signing.

```bash
cd signer
export LISTEN_ADDR=127.0.0.1:8443
export SETTLE_PROGRAM_ID=6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX
export NONCE_ACCOUNTS=<nonce-account-pubkey>
export AUTHORITY_KEYPAIR_PATH=$HOME/.config/solana/id.json
export TLS_CERT_PATH=./certs/server.pem
export TLS_KEY_PATH=./certs/server.key
export TLS_CLIENT_CA_PATH=./certs/ca.pem
export TLS_CLIENT_SAN=settlement-worker
cargo run
```

## Run settlement-worker

Start it from the `settlement-worker` directory. The process claims `PERSISTED` instructions, calls signer over mTLS, stores the signature before broadcast, and writes the terminal state only after `finalized`. This process does not hold the settlement key. `SOLANA_RPC_URLS` needs at least two endpoints. `POST /internal/settlements/{id}/retry` requires `Authorization: Bearer $INTERNAL_TOKEN`.

```bash
cd settlement-worker
export DATABASE_URL=postgres://localhost/rwa
export INTERNAL_TOKEN=dev-token
export SOLANA_RPC_URLS=http://127.0.0.1:8899,http://127.0.0.1:8899
export AUTHORITY_PUBKEY=<authority-pubkey>
export NONCE_ACCOUNTS=<nonce-account-pubkey>
export SIGNER_URL=https://127.0.0.1:8443
export TLS_CERT_PATH=./certs/client.pem
export TLS_KEY_PATH=./certs/client.key
export TLS_CA_PATH=./certs/ca.pem
go run ./cmd/settlement-worker
```

## Run chain-indexer

Start it from the `chain-indexer` directory. The process catches up from `indexer_checkpoint` to the current `finalized` slot, then subscribes to new slots. It parses only `SETTLEMENT_PROGRAM_ID` logs and writes `chain_events`. It does not change fill or settlement-instruction status. `START_SLOT` is required when the checkpoint row does not exist; the process never starts silently from the current chain head. `SOLANA_RPC_URLS` needs at least two endpoints.

```bash
cd chain-indexer
export DATABASE_URL=postgres://localhost/rwa
export SOLANA_RPC_URLS=http://127.0.0.1:8899,http://127.0.0.1:8899
export SOLANA_WS_URL=ws://127.0.0.1:8900
export SETTLEMENT_PROGRAM_ID=6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX
export START_SLOT=0
go run ./cmd/chain-indexer
```

## Run reconciler

Start it from the `reconciler` directory. By default the process scans every 60 seconds: instructions still open after 5 minutes, `FINALIZED` rows from the last 24 hours, and indexed settlement ids that have no instruction row. It only reads the chain. It does not build, sign, or broadcast. `POST /internal/reconcile/{settlement_id}/resolve` requires `Authorization: Bearer $INTERNAL_TOKEN`. After `DB_FINAL_CHAIN_MISSING` or `AMOUNT_MISMATCH`, the worker stops claiming new `PERSISTED` instructions for that asset.

```bash
cd reconciler
export DATABASE_URL=postgres://localhost/rwa
export INTERNAL_TOKEN=dev-token
export SOLANA_RPC_URLS=http://127.0.0.1:8899,http://127.0.0.1:8899
export SETTLEMENT_PROGRAM_ID=6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX
go run ./cmd/reconciler
```

## Run matching-engine

Start it from the `matching-engine` directory. `TRADE_API_URL` and `INTERNAL_TOKEN` are required. The process does not connect to the database or Solana. On startup it rebuilds the books from `GET /internal/orders/open`, and `/ready` stays unready until that finishes. The book and recent trades are `GET /market/assets/{asset_id}/book` and `/trades`. Those responses omit account ids. A local match is not treated as a fill until `trade-api` accepts `POST /internal/matches`.

```bash
cd matching-engine
export TRADE_API_URL=http://127.0.0.1:8080
export INTERNAL_TOKEN=dev-token
go run ./cmd/matching-engine
```

Unit tests do not need `trade-api` or a validator:

```bash
cd matching-engine
go test ./...
```

## Run web

Start `trade-api` and `matching-engine` first. The dev server proxies `/v1` to `127.0.0.1:8080` and `/market` to `127.0.0.1:8084`. The browser signs in with a configured business `account_id`. It does not store the internal token or sign settlement transactions. A fill and a completed settlement are shown as separate states. Until settlement is `FINALIZED`, the screen shows settlement in progress.

```bash
cd web
npm install
npm run dev
```

```bash
cd web
npm test
```

Unit tests do not need a validator. Store tests run only when `DATABASE_URL` is set:

```bash
cd reconciler
go test ./...
```

Unit tests do not need a validator. Store tests run only when `DATABASE_URL` is set:

```bash
cd chain-indexer
go test ./...
```

Unit tests do not need a validator:

```bash
cd settlement-worker
go test ./...
```

Tests use fixture keys and local certificates. A validator is not required:

```bash
cd signer
cargo test
```

## Test the settlement program

```bash
cd settle-program
cargo test
```

Tests run inside `solana-program-test`. A validator does not need to be running.

To deploy against a local chain, start the validator in another terminal:

```bash
solana-test-validator
```

Validator data is written to `test-ledger/` at the repository root. That directory is gitignored and should not be committed.
