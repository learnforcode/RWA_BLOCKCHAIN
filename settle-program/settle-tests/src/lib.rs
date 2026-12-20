#[cfg(test)]
mod tests {
    use borsh::BorshSerialize;
    use litesvm::LiteSVM;
    use solana_address::{address, Address};
    use solana_clock::Clock;
    use solana_instruction::{AccountMeta, Instruction};
    use solana_keypair::Keypair;
    use solana_program_pack::Pack;
    use solana_signer::Signer;
    use solana_system_interface::{instruction as system_instruction, program as system_program};
    use solana_transaction::Transaction;
    use spl_token_interface::{self, state::Account as TokenAccountState};

    // 编译期嵌入 SBF 产物。先在 settle-program 目录执行 anchor build，这个文件才存在。
    const PROGRAM_SO: &[u8] = include_bytes!("../../target/deploy/settle_program.so");
    const PROGRAM_ID: Address = address!("6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX");
    const SUPPLY: u64 = 1_000_000;
    const AMOUNT: u64 = 250_000;
    const SETTLEMENT_LEN: usize = 128;
    const TOKEN_2022: Address = address!("TokenzQdBNbLqP5VEhdkAS6EPFLC1PHnBqCXEpPxuEb");

    #[derive(BorshSerialize)]
    struct SettleArgs {
        settlement_id: [u8; 16],
        amount_raw: u64,
    }

    struct Record {
        settlement_id: [u8; 16],
        mint: [u8; 32],
        source: [u8; 32],
        destination: [u8; 32],
        amount_raw: u64,
        slot: u64,
    }

    struct Env {
        svm: LiteSVM,
        payer: Keypair,
        authority: Keypair,
        mint: Address,
        source: Address,
        destination: Address,
        token_program: Address,
    }

    // spl_token_interface 只接受经典 Token 程序号。Token-2022 的指令字节相同，
    // 所以先按经典程序构造，再把 program_id 改成实际使用的代币程序。
    fn retarget(mut ix: Instruction, program: Address) -> Instruction {
        ix.program_id = program;
        ix
    }

    fn settlement_address(id: &[u8; 16]) -> Address {
        Address::derive_program_address(&[&b"settlement"[..], id], &PROGRAM_ID)
            .expect("settlement pda")
            .0
    }

    fn format_settlement_id(id: &[u8; 16]) -> String {
        format!(
            "{:02x}{:02x}{:02x}{:02x}-{:02x}{:02x}-{:02x}{:02x}-{:02x}{:02x}-{:02x}{:02x}{:02x}{:02x}{:02x}{:02x}",
            id[0], id[1], id[2], id[3], id[4], id[5], id[6], id[7], id[8], id[9], id[10], id[11],
            id[12], id[13], id[14], id[15]
        )
    }

    fn unpack_record(data: &[u8]) -> Record {
        assert_eq!(data.len(), SETTLEMENT_LEN);
        let mut settlement_id = [0u8; 16];
        let mut mint = [0u8; 32];
        let mut source = [0u8; 32];
        let mut destination = [0u8; 32];
        settlement_id.copy_from_slice(&data[0..16]);
        mint.copy_from_slice(&data[16..48]);
        source.copy_from_slice(&data[48..80]);
        destination.copy_from_slice(&data[80..112]);
        Record {
            settlement_id,
            mint,
            source,
            destination,
            amount_raw: u64::from_le_bytes(data[112..120].try_into().unwrap()),
            slot: u64::from_le_bytes(data[120..128].try_into().unwrap()),
        }
    }

    fn boot(token_program: Address) -> Env {
        let mut svm = LiteSVM::new();
        svm.add_program(PROGRAM_ID, PROGRAM_SO).unwrap();

        let payer = Keypair::new();
        let authority = Keypair::new();
        let mint = Keypair::new();
        let source = Keypair::new();
        let destination = Keypair::new();
        svm.airdrop(&payer.pubkey(), 2_000_000_000).unwrap();
        svm.airdrop(&authority.pubkey(), 2_000_000_000).unwrap();

        let mint_len = spl_token_interface::state::Mint::LEN as u64;
        let account_len = TokenAccountState::LEN as u64;
        let rent = |len: u64| svm.minimum_balance_for_rent_exemption(len as usize);
        let setup = Transaction::new_signed_with_payer(
            &[
                system_instruction::create_account(
                    &payer.pubkey(),
                    &mint.pubkey(),
                    rent(mint_len),
                    mint_len,
                    &token_program,
                ),
                retarget(
                    spl_token_interface::instruction::initialize_mint2(
                        &spl_token_interface::ID,
                        &mint.pubkey(),
                        &payer.pubkey(),
                        None,
                        6,
                    )
                    .unwrap(),
                    token_program,
                ),
                system_instruction::create_account(
                    &payer.pubkey(),
                    &source.pubkey(),
                    rent(account_len),
                    account_len,
                    &token_program,
                ),
                retarget(
                    spl_token_interface::instruction::initialize_account3(
                        &spl_token_interface::ID,
                        &source.pubkey(),
                        &mint.pubkey(),
                        &authority.pubkey(),
                    )
                    .unwrap(),
                    token_program,
                ),
                system_instruction::create_account(
                    &payer.pubkey(),
                    &destination.pubkey(),
                    rent(account_len),
                    account_len,
                    &token_program,
                ),
                retarget(
                    spl_token_interface::instruction::initialize_account3(
                        &spl_token_interface::ID,
                        &destination.pubkey(),
                        &mint.pubkey(),
                        &payer.pubkey(),
                    )
                    .unwrap(),
                    token_program,
                ),
                retarget(
                    spl_token_interface::instruction::mint_to(
                        &spl_token_interface::ID,
                        &mint.pubkey(),
                        &source.pubkey(),
                        &payer.pubkey(),
                        &[],
                        SUPPLY,
                    )
                    .unwrap(),
                    token_program,
                ),
            ],
            Some(&payer.pubkey()),
            &[&payer, &mint, &source, &destination],
            svm.latest_blockhash(),
        );
        svm.send_transaction(setup).expect("token setup");

        Env {
            svm,
            payer,
            authority,
            mint: mint.pubkey(),
            source: source.pubkey(),
            destination: destination.pubkey(),
            token_program,
        }
    }

    fn settle_ix(
        env: &Env,
        payer: &Address,
        authority: &Address,
        settlement_id: [u8; 16],
        amount_raw: u64,
    ) -> Instruction {
        Instruction {
            program_id: PROGRAM_ID,
            accounts: vec![
                AccountMeta::new(*payer, true),
                AccountMeta::new_readonly(*authority, true),
                AccountMeta::new(env.source, false),
                AccountMeta::new(env.destination, false),
                AccountMeta::new_readonly(env.mint, false),
                AccountMeta::new(settlement_address(&settlement_id), false),
                AccountMeta::new_readonly(env.token_program, false),
                AccountMeta::new_readonly(system_program::ID, false),
            ],
            // 与链上空鉴别符对应：data 只有 Borsh(SettleArgs)，前面不加 8 字节 sighash。
            data: borsh::to_vec(&SettleArgs {
                settlement_id,
                amount_raw,
            })
            .unwrap(),
        }
    }

    fn send(
        svm: &mut LiteSVM,
        ix: Instruction,
        fee_payer: &Keypair,
        signers: &[&Keypair],
    ) -> litesvm::types::TransactionResult {
        let tx = Transaction::new_signed_with_payer(
            &[ix],
            Some(&fee_payer.pubkey()),
            signers,
            svm.latest_blockhash(),
        );
        svm.send_transaction(tx)
    }

    fn logs(result: &litesvm::types::TransactionResult) -> String {
        match result {
            Ok(meta) => meta.logs.join("\n"),
            Err(failed) => failed.meta.logs.join("\n"),
        }
    }

    fn token_amount(env: &Env, address: &Address) -> u64 {
        let account = env.svm.get_account(address).unwrap();
        TokenAccountState::unpack(&account.data).unwrap().amount
    }

    fn assert_err(result: &litesvm::types::TransactionResult, name: &str) {
        assert!(result.is_err(), "expected {name}, logs:\n{}", logs(result));
        let text = logs(result);
        assert!(
            text.contains(&format!("result:err {name}")),
            "missing {name} in logs:\n{text}"
        );
    }

    #[test]
    // 首次结算：源账户减少、目标账户增加，PDA 的 128 字节和日志都与参数一致。
    fn spl_settle_moves_tokens_and_writes_pda() {
        let mut env = boot(spl_token_interface::ID);
        let settlement_id = *b"settlement-id-01";
        let ix = settle_ix(
            &env,
            &env.authority.pubkey(),
            &env.authority.pubkey(),
            settlement_id,
            AMOUNT,
        );
        let result = send(&mut env.svm, ix, &env.authority, &[&env.authority]);
        assert!(result.is_ok(), "{}", logs(&result));
        let text = logs(&result);
        let uuid = format_settlement_id(&settlement_id);
        assert!(
            text.contains(&format!(
                "settlement:{uuid} mint:{} amount:{AMOUNT} result:ok",
                env.mint
            )),
            "{text}"
        );

        assert_eq!(token_amount(&env, &env.source), SUPPLY - AMOUNT);
        assert_eq!(token_amount(&env, &env.destination), AMOUNT);

        let pda = settlement_address(&settlement_id);
        let account = env.svm.get_account(&pda).unwrap();
        assert_eq!(account.owner, PROGRAM_ID);
        let record = unpack_record(&account.data);
        assert_eq!(record.settlement_id, settlement_id);
        assert_eq!(record.mint, env.mint.to_bytes());
        assert_eq!(record.source, env.source.to_bytes());
        assert_eq!(record.destination, env.destination.to_bytes());
        assert_eq!(record.amount_raw, AMOUNT);
        let clock = env.svm.get_sysvar::<Clock>();
        assert_eq!(record.slot, clock.slot);
    }

    #[test]
    // 同一 settlement_id 再结算应失败，余额停在第一次的结果。
    fn second_settle_does_not_move_tokens_again() {
        let mut env = boot(spl_token_interface::ID);
        let settlement_id = *b"settlement-id-02";
        let ix = settle_ix(
            &env,
            &env.authority.pubkey(),
            &env.authority.pubkey(),
            settlement_id,
            AMOUNT,
        );
        let first = send(&mut env.svm, ix.clone(), &env.authority, &[&env.authority]);
        assert!(first.is_ok(), "{}", logs(&first));

        // 两笔交易内容相同。不换 blockhash 会被当成重复交易，程序不会执行。
        env.svm.expire_blockhash();
        let second = send(&mut env.svm, ix, &env.authority, &[&env.authority]);
        assert_err(&second, "AlreadySettled");
        assert_eq!(token_amount(&env, &env.source), SUPPLY - AMOUNT);
        assert_eq!(token_amount(&env, &env.destination), AMOUNT);
    }

    #[test]
    // mint 不符、PDA 种子不符、金额为 0、源和目标是同一账户：都失败，且不写 PDA。
    fn rejects_bad_inputs() {
        let mut env = boot(spl_token_interface::ID);
        let other_mint = Keypair::new();
        let mint_len = spl_token_interface::state::Mint::LEN as u64;
        let create_other = Transaction::new_signed_with_payer(
            &[
                system_instruction::create_account(
                    &env.payer.pubkey(),
                    &other_mint.pubkey(),
                    env.svm.minimum_balance_for_rent_exemption(mint_len as usize),
                    mint_len,
                    &spl_token_interface::ID,
                ),
                spl_token_interface::instruction::initialize_mint2(
                    &spl_token_interface::ID,
                    &other_mint.pubkey(),
                    &env.payer.pubkey(),
                    None,
                    6,
                )
                .unwrap(),
            ],
            Some(&env.payer.pubkey()),
            &[&env.payer, &other_mint],
            env.svm.latest_blockhash(),
        );
        env.svm.send_transaction(create_other).unwrap();

        let mut wrong_mint = settle_ix(
            &env,
            &env.authority.pubkey(),
            &env.authority.pubkey(),
            *b"settlement-id-03",
            AMOUNT,
        );
        wrong_mint.accounts[4].pubkey = other_mint.pubkey();
        let result = send(&mut env.svm, wrong_mint, &env.authority, &[&env.authority]);
        assert_err(&result, "MintMismatch");

        let mut wrong_pda = settle_ix(
            &env,
            &env.authority.pubkey(),
            &env.authority.pubkey(),
            *b"settlement-id-04",
            AMOUNT,
        );
        wrong_pda.accounts[5].pubkey = Keypair::new().pubkey();
        let result = send(&mut env.svm, wrong_pda, &env.authority, &[&env.authority]);
        assert_err(&result, "BadSeeds");

        let zero = settle_ix(
            &env,
            &env.authority.pubkey(),
            &env.authority.pubkey(),
            *b"settlement-id-05",
            0,
        );
        let result = send(&mut env.svm, zero, &env.authority, &[&env.authority]);
        assert_err(&result, "ZeroAmount");

        let mut same = settle_ix(
            &env,
            &env.authority.pubkey(),
            &env.authority.pubkey(),
            *b"settlement-id-06",
            AMOUNT,
        );
        same.accounts[3].pubkey = same.accounts[2].pubkey;
        let result = send(&mut env.svm, same, &env.authority, &[&env.authority]);
        assert_err(&result, "SameAccount");

        assert_eq!(token_amount(&env, &env.source), SUPPLY);
        assert_eq!(token_amount(&env, &env.destination), 0);
        for id in [
            *b"settlement-id-03",
            *b"settlement-id-04",
            *b"settlement-id-05",
            *b"settlement-id-06",
        ] {
            assert!(env.svm.get_account(&settlement_address(&id)).is_none());
        }
    }

    #[test]
    // Token-2022 走同一条指令，账户布局与 SPL Token 相同。
    fn token2022_settle_moves_tokens_and_writes_pda() {
        let mut env = boot(TOKEN_2022);
        let settlement_id = *b"settlement-id-22";
        let ix = settle_ix(
            &env,
            &env.authority.pubkey(),
            &env.authority.pubkey(),
            settlement_id,
            AMOUNT,
        );
        let result = send(&mut env.svm, ix, &env.authority, &[&env.authority]);
        assert!(result.is_ok(), "{}", logs(&result));
        assert_eq!(token_amount(&env, &env.source), SUPPLY - AMOUNT);
        assert_eq!(token_amount(&env, &env.destination), AMOUNT);
        let account = env
            .svm
            .get_account(&settlement_address(&settlement_id))
            .unwrap();
        let record = unpack_record(&account.data);
        assert_eq!(record.mint, env.mint.to_bytes());
        assert_eq!(record.amount_raw, AMOUNT);
        assert_eq!(record.source, env.source.to_bytes());
        assert_eq!(record.destination, env.destination.to_bytes());
    }

    #[test]
    // 余额不足，以及付款人付不起 PDA 租金：没有 PDA，代币余额保持原样。
    fn failure_before_pda_create_rolls_back() {
        let mut env = boot(spl_token_interface::ID);
        let too_much = *b"settlement-id-rb";
        let too_much_ix = settle_ix(
            &env,
            &env.authority.pubkey(),
            &env.authority.pubkey(),
            too_much,
            SUPPLY + 1,
        );
        let result = send(&mut env.svm, too_much_ix, &env.authority, &[&env.authority]);
        assert_err(&result, "TransferFailed");
        assert_eq!(token_amount(&env, &env.source), SUPPLY);
        assert_eq!(token_amount(&env, &env.destination), 0);
        assert!(env.svm.get_account(&settlement_address(&too_much)).is_none());

        let poor = Keypair::new();
        env.svm
            .airdrop(
                &poor.pubkey(),
                env.svm.minimum_balance_for_rent_exemption(0),
            )
            .unwrap();
        let rent_id = *b"settlement-id-r2";
        let rent_ix = settle_ix(&env, &poor.pubkey(), &env.authority.pubkey(), rent_id, AMOUNT);
        let result = send(
            &mut env.svm,
            rent_ix,
            &env.authority,
            &[&env.authority, &poor],
        );
        assert_err(&result, "CreateAccountFailed");
        assert_eq!(token_amount(&env, &env.source), SUPPLY);
        assert_eq!(token_amount(&env, &env.destination), 0);
        assert!(env.svm.get_account(&settlement_address(&rent_id)).is_none());
    }
}
