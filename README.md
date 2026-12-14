# RWA 交易与链上结算

把股票等传统金融资产做成链上代币，在链下完成订单和成交，在 Solana 上完成所有权交割。链下成交只表示业务上已执行；结算完成以链上交易达到 `finalized` 为准。

同一笔成交对应一条结算指令。链上程序 `settle` 用 `["settlement", settlement_id]` 创建 PDA，同一个结算编号只能成功划转一次。

## 程序

| 程序 | 作用 | 技术 | 状态 |
| --- | --- | --- | --- |
| `settle-program` | 按结算编号划转 SPL Token / Token-2022，并写入防重 PDA | Rust | 已有代码 |
| `trade-api` | 订单、成交落库，生成待结算指令 | Go、PostgreSQL | 已有代码 |
| `signer` | 校验结算交易并签名，不广播、不访问数据库 | Rust | 未开始 |
| `settlement-worker` | 构建、广播、确认并回写结算状态 | Go | 未开始 |
| `chain-indexer` | 把已最终确认的链上事件写入索引 | Go | 未开始 |
| `reconciler` | 链上链下对账，冻结有冲突的资产 | Go | 未开始 |

开发顺序：`settle` → `trade-api`（可与 `settle` 并行）→ `signer` → `settlement-worker` → `chain-indexer` → `reconciler`。撮合引擎不在这六个程序里，作为上游进程把成交交给 `trade-api`。

设计说明在 `docs/`：

- `docs/产品文档.md`
- `docs/技术实现文档.md`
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

在 `trade-api` 目录启动。必填环境变量是 `DATABASE_URL` 和 `INTERNAL_TOKEN`。启动时会执行仓库根目录的 `migrations/`。`POST /internal/executions` 需要请求头 `Authorization: Bearer $INTERNAL_TOKEN`。

```bash
cd trade-api
export DATABASE_URL=postgres://localhost/rwa
export INTERNAL_TOKEN=dev-token
go run ./cmd/trade-api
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
