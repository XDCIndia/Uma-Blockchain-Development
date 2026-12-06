# EIP-8141 Audit Report

## Audit summary

**Repository state inspected**
- Branch: `feat/eip8141-frame-transactions`
- HEAD: `2d30685b4` (`upstream/main`)
- Modified tracked files: `core/types/transaction.go`, `transaction_marshalling.go`, `transaction_signing.go`, `core/vm/contracts.go`, `params/config.go`, `config_forks.go`, `protocol_params.go`, config backfill files/tests, and two test files.
- Untracked EIP-8141 files: `core/types/tx_frame.go`, `core/types/tx_frame_test.go`, `core/vm/contracts_p256.go`, `core/vm/contracts_p256_test.go`, `crypto/p256.go`, plus `EIP-8141-IMPLEMENTATION-PLAN.md` and unrelated junk/backup files. No files were modified during this audit.

**What was inspected**
- Official EIP-8141 draft: payload/constraints, signatures, expiry frames, behavior, gas accounting, receipts, APPROVE, introspection, mempool, networking.
- `core/types/tx_frame.go` and its tests.
- Transaction encoding/signing/JSON paths.
- Fork config and precompile registration.
- `core/state_transition.go`, txpool validation/legacypool admission, receipt encoding.
- VM opcode/jump-table definitions.
- P256 precompile and crypto implementation.

**Headline:** only the type/crypto/config layer has landed. The frame execution engine, opcodes, receipts, txpool/miner, RPC and networking support are absent.

---

## Confirmed issues, prioritized

### P0 — A frame transaction cannot execute correctly

1. **No frame execution loop exists.**
   - There is no `core/frame_transition.go` and no `FrameTx` handling in `core/state_transition.go` or `core/state_processor.go`.
   - `FrameTx.to()` returns `nil` (`core/types/tx_frame.go:207`), so normal execution treats every frame tx as contract creation:
     - `core/state_transition.go:402` sets `contractCreation = msg.To == nil`
     - `core/state_transition.go:454-455` calls `evm.Create(...)`
   - `FrameTx.data()` returns `nil` and `value()` returns the sum of all frame values (`core/types/tx_frame.go:203-205`), so even the top-level call semantics are wrong.
   - No VERIFY/SENDER/DEFAULT modes, caller (`ENTRY_POINT` / `tx.sender`), approval context, payer, atomic batches, frame access charging, or value-transfer handling.

2. **All EIP-8141 opcodes are missing.**
   - No `APPROVE` `0xaa`.
   - No `TXPARAM` `0xb0`, `FRAMEDATALOAD` `0xb1`, `FRAMEDATACOPY` `0xb2`, `FRAMEPARAM` `0xb3`, `SIGPARAM` `0xb4`, `SIGDATACOPY` `0xb5`.
   - `core/vm/opcodes.go` defines the `0xa0` range only as `LOG0..LOG4` around lines 185-200 and jumps to `0xe0`/`0xf0`; `core/vm/jump_table.go:47-62` has no EIP-8141 instruction set. A repository-wide grep found no definitions for these opcodes.

3. **The validation helpers are dead code.**
   - `ValidateStatic()` and `ValidateSignatures()` exist at `core/types/tx_frame.go:574-582` and `587-702`, but grep shows they are called only from `core/types/tx_frame_test.go` (e.g. lines 136, 193, 279, 352).
   - Therefore, in production, none of the static constraints are enforced: frame count/mode/flags, value rules, atomic-batch rules, expiry-frame constraints, EIP-7825 cap, or signature validity.

4. **Txpool rejects frame transactions outright.**
   - `LegacyPool.ValidateTxBasics` accepts only `0x00`, `0x01`, `0x02`, `0x04` (`core/txpool/legacypool/legacypool.go:570-574`).
   - `core/txpool/validation.go:59-61` rejects any type not in that bitmap. Even if added, there is no EIP-8141 fork gate (`validation.go:67-74`), no frame structural validation, no validation-prefix simulation, no banned-opcode tracing, no expiry eviction, no payer reservation, and no `(sender, nonce)` replacement logic.
   - The generic path uses `tx.Data()` and `tx.To() == nil` for intrinsic gas (`validation.go:128-136`), which is wrong for frame transactions.

5. **Receipts are not implemented.**
   - `core/types/receipt.go:51-72` has only the legacy single `Status`, `CumulativeGasUsed`, `Bloom`, and `Logs` fields; there is no payer field or per-frame receipt list.
   - The consensus encoding is still `[postState/status, cumulativeGasUsed, bloom, logs]` (`receipt.go:85-91`).
   - `decodeTyped` accepts only types `0x01`, `0x02`, `0x04` (`receipt.go:217-225`). Type `0x06` and frame-receipt status `0x2` are unsupported.
   - No concatenation of per-frame logs for receipt/bloom purposes.

6. **RPC and networking receipt support is missing.**
   - Transaction JSON has frame fields (`core/types/transaction_marshalling.go:69-74`, `167-205`, `456-525`), but receipt RPC/network encoding is unchanged and carries no payer or frame receipts.
   - No protocol/networking changes were found under `eth/`, and no EIP-8141 receipt wrapper exists.
   - Tx gossip of empty-blob frame txs would only work if the pool accepted them, but the pool currently rejects them.

7. **Signer/fork activation is incorrectly coupled to Prague.**
   - `MakeSigner` selects `pragueSigner` only when `config.IsPrague(...)` (`core/types/transaction_signing.go:41-55`).
   - Frame sender support exists only inside `pragueSigner.Sender` (`transaction_signing.go:191-199`); London/EIP-155 signers return `ErrTxTypeNotSupported`.
   - `LatestSigner` also only checks `PragueBlock` (`transaction_signing.go:65-82`); txpool initialization uses `types.LatestSigner(chain.Config())` (`core/txpool/legacypool/legacypool.go:285`).
   - `CheckConfigForkOrder` does not include `EIP8141Block` (`params/config.go:509-556`), and the field is marked `xdcSpecific`/optional in generated backfill (`params/config_backfill_generated.go:253-259`, `398-401`). Thus `EIP8141Block` can be configured without Prague, producing a fork where type `0x06` cannot recover its sender.

### P1 — Correctness/completeness issues in the code that exists

8. **Expiry-verifier frames are only partially represented and never evaluated.**
   - Constants/runtime code are defined at `core/types/tx_frame.go:66-70`.
   - Static constraints and the at-most-one rule exist only in `ValidateStatic` (`tx_frame.go:628-638`) and helpers (`704-727`), which are not wired into production.
   - There is no timestamp check (`block.timestamp <= expiry`), no execution/optimized evaluation, and no deployment wiring for the canonical expiry verifier contract. `ExpiryVerifierRuntimeCode` and `ExpiryVerifierFrameCount` are unused outside this file.
   - Whether the canonical `0x8141...` contract exists in XDC genesis/state was not verified.

9. **`ValidateSignature` accepts invalid signer lengths when used directly.**
   - `ResolvedSigner` returns `tx.Sender` for any non-20-byte signer rather than reporting invalid (`core/types/tx_frame.go:484-491`).
   - `ValidateSignature` checks `!ok` only for non-ARBITRARY schemes (`tx_frame.go:515-519`), so a SECP256K1/P256 entry with a 1-byte or 19-byte signer can be treated as an implicit sender signature. The spec requires signer length to be exactly 0 or 20.
   - `ValidateStatic` does reject this (`tx_frame.go:608-611`), but the validation helper itself is incorrect and tests do not cover it.

10. **`gas()` underreports when the calldata floor binds.**
    - `FrameTx.gas()` returns `StandardGasLimit()` (`core/types/tx_frame.go:204`).
    - `StandardGasLimit()` is `intrinsic + execution limits + state limits` (`tx_frame.go:410-417`), while the spec’s `max_gas` is `max(standard_gas_limit, calldata_floor_gas + state_limits)` (`tx_frame.go:419-430`).
    - Txpool, RPC, and block-processing code use `tx.Gas()` for limits and cap checks (`core/txpool/validation.go:81-95`, `128-136`; `core/state_transition.go:326-327`), so transactions whose floor exceeds the standard limit can be under-reserved or wrongly compared against the block gas limit.
    - JSON marshalling also publishes `StandardGasLimit()` as `gas` (`core/types/transaction_marshalling.go` FrameTx case).

11. **JSON decoding can panic and can silently truncate fields.**
    - `MaxPriorityFeePerGas` is decoded with `uint256.MustFromBig` in the FrameTx branch (`core/types/transaction_marshalling.go:456-525`), which panics on a >256-bit value, unlike `MaxFee`, which uses checked `FromBig`.
    - `Mode` and `Flags` are converted from `hexutil.Uint64` to `uint8` without range checks (`transaction_marshalling.go` around lines 483-484), so out-of-range JSON can silently wrap before any static validation.

12. **No fork gate around decoding/execution of type `0x06`.**
    - `decodeTyped` recognizes `FrameTxType` unconditionally (`core/types/transaction.go:204-205`).
    - The execution path has no `rules.IsEIP8141` branch; only the precompile set is gated (`core/vm/contracts.go:186-190`, `210-215`). Pre-activation, a `0x06` transaction would still be decoded and, if it reached state transition, handled as contract creation rather than rejected as unsupported.
    - The new P256 precompile set also includes the full Osaka precompile set (`contracts.go:136-149`), so activating EIP-8141 earlier than Osaka implicitly activates Osaka precompiles.

13. **Transaction-level value semantics are wrong for the existing accessors.**
    - `TotalValue()` sums all frame values (`core/types/tx_frame.go:266-274`) and `value()` returns that sum (`tx_frame.go:205`).
    - The spec assigns value per frame and requires `value == 0` for non-SENDER frames. Treating the sum as one top-level transfer is not equivalent once execution is implemented.

14. **`effectiveGasPrice`/`gasPrice` do not match EIP-8141 fee semantics.**
    - `gasPrice()`/`gasFeeCap()` use `max_fee / max_gas` (`core/types/tx_frame.go:209-226`).
    - `effectiveGasPrice` returns `base_fee + max_priority_fee // max_gas` (`tx_frame.go:228-240`), which matches `GASPRICE` but not necessarily the actual per-gas settlement value used by receipts or RPC. The spec’s receipt has no transaction-level status/effective-gas-price field, so this needs a deliberate mapping.

### P2 — Missing tests / verification gaps

15. **No execution-level tests.**
    - `core/types/tx_frame_test.go` covers RLP, JSON, static validation, signature hashing/elision, SECP256K1, P256, gas formulas, and signer integration.
    - There are no tests for frame execution, APPROVE scope/revert paths, payer/nonce collection, VERIFY staticness, default code, expiry timestamp behavior, atomic batch rollback/skipped frames, TSTORE discard, receipt encoding/status `0x2`, txpool prefix rules, banned opcodes, RPC receipts, or networking.
    - No test covers the invalid-signer-length hole in `ValidateSignature`, the JSON overflow panic, or the `Gas()` vs `MaxGas()` discrepancy.

---

## Potential / design deviations to track

- **EIP-8037 state gas is intentionally disabled:** `limits.state` must be zero (`core/types/tx_frame.go:652-655`), pending EIP-8037. This is documented in the plan as deviation D-A, not an accidental omission.
- **Blob hashes are intentionally rejected:** `core/types/tx_frame.go:600-603`; deviation D-B.
- **EIP-3651 coinbase warming is absent** from the generic prepare path (`core/state_transition.go:445-448` warms sender/precompiles/access list, but no EIP-3651-specific handling for frame txs).
- **EIP-7708 transfer logs are absent.**
- **EIP-7778 pre-refund block accounting is absent.**
- **EIP-3607 exemption for frame senders is absent** in `core/state_transition.go:329-334`.
- **P256 implementation uses Go’s `crypto/ecdsa`/`elliptic.P256`** (`crypto/p256.go:37-51`) rather than a dedicated constant-time implementation. Correctness appears reasonable, but this is a new consensus precompile and should be reviewed/tested against RIP-7212 vectors.
- **Canonical expiry verifier deployment** was not found in the changed files; whether it is present in the XDC genesis/state was not verified.

## Could not verify

- I did not run `go test`, `make all`, `gofmt`, `goimports`, or any build, so compile/test status is unknown.
- I did not exhaustively inspect every `eth/`, `miner/`, or `internal/ethapi/` code path; the conclusion that they lack 0x06 handling is based on repository-wide grep and the modified-file set.
- I did not verify the canonical expiry verifier contract’s on-chain presence or any genesis allocation.
- I did not fully review generated config-backfill behavior or all fork-order special cases.
- The EIP-8141 text used was the current `ethereum/EIPs` master draft; it may change.
- Untracked junk/backup files were not inspected or altered.
