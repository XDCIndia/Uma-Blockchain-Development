# EIP-8037 Porting Matrix: xdc-geth-exact → XDPoSChain

Legend:
- **Reuse**: YES = drop-in port, NO = must write from scratch, MODIFIED = port + adapt.
- **Risk**: LOW (config/constants only) / MEDIUM (isolated logic) / HIGH (cross-cutting, multiple call sites) / CRITICAL (consensus-critical, state transition / gas accounting).

---

## 1. `core/vm/gascosts.go`

- **(a) xdc-geth-exact**: 13 KB new file. Defines the 2-D gas model:
  - `type GasCosts struct { ExecutionGas uint64; StateGas uint64 }`
  - `type GasBudget struct { executionGas, stateGas uint64 }` with `NewGasBudget()`, `ExecutionGas()`, `StateGas()`, `AddExecution()`, `SubExecution()`, `AddState()`, `SubState()`, `Copy()`, `Set()`, arithmetic helpers, `Min()`, `Max()`.
  - Helpers to convert legacy `uint64` → `GasCosts` (execution-only).
- **(b) XDPoSChain**: file does NOT exist. All gas accounting uses bare `uint64`.
- **(c) Reuse**: **YES** (pure data types, no imports of geth-specific code beyond `math`).
- **(d) Adaptation**: change package import path if any; otherwise drop-in. Will be referenced by every other file in this list.
- **(e) Risk**: **CRITICAL** — every gas field on every call frame, op, and the GasPool depends on this type. A subtle bug here corrupts all gas accounting.

---

## 2. `core/vm/contract.go`

- **(a) xdc-geth-exact**: `Contract.Gas` is a `GasBudget` (2-D); `NewContract()` takes a `GasBudget`; adds `UseGas(GasCosts)`, `TryUseGas(GasCosts)`, `RefundGas(GasCosts)`, `GasUsed(GasCosts)`, plus helpers `GasUsedExecution()`, `GasUsedState()`. `Value()` returns `*uint256.Int`. Frame entry copies the full budget (not just uint64).
- **(b) XDPoSChain**: 6.9 KB; `Contract.Gas` is plain `uint64`; `NewContract(caller, object, value, gas uint64)`; `UseGas(uint64)`, `RefundGas(uint64)`; no state dimension; `Value()` returns `*big.Int`.
- **(c) Reuse**: **MODIFIED**.
- **(d) Adaptation**:
  - Switch `Gas` field type from `uint64` → `GasBudget`.
  - Update all methods to consume/return `GasCosts` (or keep `uint64` aliases that wrap in `GasCosts{ExecutionGas: x}` for legacy paths).
  - `Value()` — keep `*big.Int` for now (XDPoSChain still uses `*big.Int` for call value; xdc-geth-exact migrated to `uint256`).
  - Keep XDC-specific extensions: XDCX/lending hooks if any are present in this file.
- **(e) Risk**: **HIGH** — touched by every CALL/CREATE; gas semantics on every frame.

---

## 3. `core/vm/evm.go`

- **(a) xdc-geth-exact**: ~400 lines read; substantially restructured vs. upstream. Adds:
  - `EVM.StateDB` accessor for state-gas charging.
  - `evm.Context.CostPerStateByte` (EIP-8037 constant plumbed through from `params.CostPerStateByte` post-Amsterdam).
  - `create()`/`call()` accept a `GasBudget` (not uint64) and split execution vs. state on entry.
  - On depth-exceeded / insufficient-balance the entire budget is refunded (not just execution gas).
  - `CaptureEnd` / tracing hooks now pass `GasBudget` (with `EmitEnter(0, byte(typ), from, to, input, gas)` where `gas` is `tracing.Gas`).
- **(b) XDPoSChain**: 25 KB file — notably LARGER than the reference. Still contains classic geth EVM structure (call/create/Call contracts inline) plus XDC-specifics: XDCX hooks, tradingState integration, XDCZ, blacklist checks (`evm.ChainConfig().IsXDCX...`), `common.BigBalance` handling, etc.
- **(c) Reuse**: **MODIFIED**.
- **(d) Adaptation**:
  - Cannot drop-in. Must surgically update `Call()`, `call()`, `create()`, `Create()` signatures to thread `GasBudget`.
  - Add `CostPerStateByte` to `vm.Context` and populate from chain rules (`if rules.IsAmsterdam { ctx.CostPerStateByte = params.CostPerStateByte }`).
  - Preserve XDC additions: blacklist (`common.IsBlackListed`), tradingState, XDCX order-matching hooks, XDCZ.
  - Preserve the BigBalance (`> 2^256-1`) handling already on XDPoSChain.
  - Signatures in `Call()` need to handle both legacy `uint64` and `GasBudget` paths — likely a clean break post-Amsterdam using `rules.IsAmsterdam`.
- **(e) Risk**: **CRITICAL** — primary entry to EVM; consensus-critical refund / call semantics.

---

## 4. `core/vm/interpreter.go`

- **(a) xdc-geth-exact**: 12.4 KB; `Run()` accepts a `GasBudget` (not uint64). The main loop:
  - `cost := operation.gasCost(in.evm, contract, stack, mem, memorySize)` returns `(GasCosts, error)`.
  - `contract.Gas` operations all in 2-D.
  - Tracing via `EmitGasChange(from, to tracing.Gas, reason)` and opcode-level V2 hooks (`OpcodeHookV2`, `FaultHookV2`).
  - On `ErrOutOfGas` returns leftover as `GasBudget` (not uint64).
- **(b) XDPoSChain**: 11 KB; classic `Run(contract *Contract, input []byte, readonly bool) (ret []byte, err error)` where `contract.Gas` is uint64. Single-dimension opcode costs; V1 tracing only.
- **(c) Reuse**: **MODIFIED**.
- **(d) Adaptation**:
  - Change `cost` to `GasCosts`.
  - Replace `contract.UseGas(cost)` semantics to subtract execution + state dimensions separately.
  - Add the V2 trace hook paths guarded by `evm.chainRules.IsAmsterdam` (keep V1 path pre-fork for backward compatibility with existing tracers).
  - Preserve XDC-specific opcode additions: likely XDC-specific opcodes if any, plus order-match hooks.
- **(e) Risk**: **CRITICAL** — every opcode flow passes through here.

---

## 5. `core/vm/operations_acl.go`

- **(a) xdc-geth-exact**: 27.5 KB (vs. 17.5 KB on target). Adds:
  - Amsterdam access-list gas costs (`ColdAccountAccessAmsterdam`, `WarmAccountAccessAmsterdam`, `AccountWriteAmsterdam`, `CallValueTransferAmsterdam`, `ColdStorageAccessAmsterdam`, `WarmStorageAccessAmsterdam`, `StorageWriteAmsterdam`, `StorageClearRefundAmsterdam`, `CreateAccessAmsterdam`, `TxAccessListAddressGasAmsterdam`, `TxAccessListStorageKeyGasAmsterdam`).
  - Functions like `gasSLoadEIP2929`, `gasSStoreEIP2200`, `gasCallEIP2929` have Amsterdam branches returning `GasCosts` with separate Execution/State components (state dimension usually = `CostPerStateByte * <bytes>`).
- **(b) XDPoSChain**: 17.5 KB; standard EIP-2929 access lists with single `uint64` costs; NO Amsterdam branches.
- **(c) Reuse**: **MODIFIED**.
- **(d) Adaptation**:
  - Add Amsterdam switch inside each `gasXxxEIP2929` family function: `if evm.chainRules.IsAmsterdam { return GasCosts{ExecutionGas: WarmStorageAccessAmsterdam, StateGas: ...} }`.
  - Convert return type `uint64` → `GasCosts`.
  - Update callers (interpreter, jump table) accordingly.
  - Preserve XDC-specifics: XDC uses `params.TxAccessListAddressGas` etc.; make sure existing XDC deviations (e.g., 68-byte non-zero calldata cost — though that's intrinsic) remain.
- **(e) Risk**: **CRITICAL** — SSTORE/SLOAD/CALL costs are at the heart of state-gas charging.

---

## 6. `core/vm/gas_table.go`

- **(a) xdc-geth-exact**: 740 lines / 27.9 KB. All `gasXxx` functions return `(GasCosts, error)` instead of `(uint64, error)`. Functions split costs:
  - `gasSStoreEIP2200` (lines 100-164): returns Execution + State components.
  - `pureMemoryGascost` (lines 277-286): memory cost is execution-only.
  - `gasCreate`: adds account-creation state cost; checks `evm.readOnly → ErrWriteProtection`.
  - `gasCall` family: Amsterdam branches account for value-transfer surcharge (ACCOUNT_WRITE + stipend).
  - `gasSelfdestruct`: state-gas for account write.
  - `gasBalance`, `gasExtCodeSize`, `gasExtCodeHash`, `gasExtCodeCopy`, `gasExtCodeCopy` (2930 family) all Amsterdam-aware.
  - `gasExp`, `gasSha3`, `gasCodeCopy`, `gasCallDataCopy`, `gasReturnDataCopy`, `gasBlockhash`, `gasCreate2`, `gasStaticCall`, `gasDelegateCall` — all updated to return `GasCosts`.
- **(b) XDPoSChain**: 22.4 KB; classic single-dimension `uint64` returns. Has Osaka/Cancun/Prague branches but no Amsterdam.
- **(c) Reuse**: **MODIFIED**.
- **(d) Adaptation**:
  - Sweep every function: change signature return type, wrap existing constants in `GasCosts{ExecutionGas: ...}` for legacy path, add `if rules.IsAmsterdam` branches computing the State dimension.
  - Functions: `memoryGasCost`, `constGasFunc`, `gasCallDataCopy`, `gasReturnDataCopy`, `gasSStoreEIP2200`, `gasSStoreEIP2929`, `gasSStoreEIP3529`, `gasSLoadEIP2929`, `gasExtCodeSizeEIP2929`, `gasExtCodeCopyEIP2929`, `gasExtCodeHashEIP2929`, `gasBalanceEIP2929`, `gasCallEIP2929`, `gasCallCodeEIP2929`, `gasDelegateCallEIP2929`, `gasStaticCallEIP2929`, `gasSelfdestructEIP3529`, `gasCreateEIP3860`, `gasCreate2EIP3860`, `gasExp`, `gasCallDataLoad`, `gasSha3`, `gasBlockhash`, `gasCreate`, `gasCall`, `gasSelfdestruct`, etc.
- **(e) Risk**: **CRITICAL** — same as operations_acl; touches every opcode.

---

## 7. `core/state_transition.go`

- **(a) xdc-geth-exact**: 1,276 lines / 50.5 KB. The Amsterdam bible. Key additions:
  - `IntrinsicGas` uses `intrinsicBaseGasEIP2780(from, to, value)` when `rules.IsAmsterdam`. XDC-specific: forces `intrRules.IsIstanbul = false` (no EIP-2028) for XDC chains.
  - `initRuntimeGasBudget`: `evmGas = msg.GasLimit - intrinsicGas`; `gasLeft = min(params.MaxTxGas - intrinsicGas, evmGas)`; `st.gasRemaining = vm.NewGasBudget(gasLeft, evmGas-gasLeft)`.
  - `preCheck`: `if rules.IsAmsterdam { gp.CheckGasAmsterdam(min(msg.GasLimit, MaxTxGas), msg.GasLimit) } else { gp.CheckGasLegacy(msg.GasLimit) }`.
  - Under Amsterdam, tx gas limit may exceed `MaxTxGas` but intrinsic cost and `floorDataGas` may not (`ErrFloorDataGas`).
  - `haltTopFrame`: on frame failure, `RefundState(AccountCreationSize * CostPerStateByte)` (contract creation failure or call-to-empty revert); `DrainExecution()` when top frame halts with non-revert error (leftover execution gas is burned, state reservoir untouched).
  - `chargeCallRecipientEIP2780`: recipient surcharge logic.
  - `settleGas`: `gasLeft = ExecutionGas + StateGas`; `gasUsedBeforeRefund = msg.GasLimit - gasLeft`; `txExecutionGas = max(gasUsedBeforeRefund - txStateGas, floorDataGas)`; EIP-3529 refund (post-London `RefundQuotientEIP3529`); calls `gp.ChargeGasAmsterdam(txExecutionGas, txStateGas, gasUsed)` vs. legacy `gp.ChargeGasLegacy(gasLeft, gasUsed)`.
  - `applyAuthorizations` returns bool; `authTracking{written, authBaseCovered}`.
  - BigBalance handling preserved (`skip pre-check if balance > 2^256-1`).
- **(b) XDPoSChain**: 22.7 KB. Legacy single-dimension: `st.gas` is `uint64`; `gp.CheckGas` / `gp.AddGas` / `gp.SubGas`; `IntrinsicGas` returns `uint64`; refund logic pre-Amsterdam.
- **(c) Reuse**: **MODIFIED** (substantially).
- **(d) Adaptation**:
  - Replace `st.gas uint64` → `st.gasRemaining vm.GasBudget` (or keep both for legacy path).
  - Add Amsterdam branches for: `preCheck`, `buyGas`, `checkGasClauses`, `intrinsicGas`, `initRuntimeGasBudget` (new fn), `execute`, `refundGas`, `haltTopFrame` (new), `settleGas` (new).
  - Settle gas: post-Amsterdam, refund = `gasUsedBeforeRefund - txStateGas` floor at EIP-3529 quotient; receipt.GasUsed = `max(gasUsedBeforeRefund - refund - txStateGas, floorDataGas)`.
  - Preserve XDC-specific BigBalance logic and EIP-2028 disable.
  - Preserve XDC-specific: blacklist checks, XDCX/lending hooks in the transition, the `IsXDCZApplyTransaction` paths.
  - May need to break the function into Amsterdam vs. legacy branches rather than inline `if` for clarity.
- **(e) Risk**: **CRITICAL** — most consensus-critical file in the port.

---

## 8. `core/gaspool.go`

- **(a) xdc-geth-exact**: 160 lines / 5.7 KB. 2-D pool:
  ```go
  type GasPool struct {
      initial              uint64
      cumulativeExecution  uint64
      cumulativeState      uint64
  }
  ```
  Methods: `AddGas(uint64) *GasPool`, `CheckGasLegacy(amount uint64) error`, `CheckGasAmsterdam(executionReservation, stateReservation uint64) error`, `ChargeGasLegacy(returned, gasUsed uint64) error`, `ChargeGasAmsterdam(txExecution, txState, receiptGasUsed uint64) error`, `GasUsed() uint64` (= `max(cumulativeExecution, cumulativeState)` when either > 0), `Snapshot() *GasPool`, `Set(other *GasPool)`, `String()`.
- **(b) XDPoSChain**: 2.3 KB. Classic:
  ```go
  type GasPool struct { gas uint64 }
  ```
  Methods: `AddGas`, `SubGas`, `Gas`, `String`. No 2-D, no separate charge/check phases.
- **(c) Reuse**: **MODIFIED**.
- **(d) Adaptation**:
  - Replace `uint64` field with `{initial, cumulativeExecution, cumulativeState}`.
  - Keep `SubGas`/`Gas` for legacy code paths (or rename to `CheckGasLegacy` / `ChargeGasLegacy`).
  - Implement `GasUsed()` as `max(cumulativeExecution, cumulativeState)` — the block gas used post-Amsterdam is the maximum of the two dimensions.
  - Preserve `Snapshot()`/`Set()` patterns for state-revert.
- **(e) Risk**: **CRITICAL** — block gas limit enforcement.

---

## 9. `core/tracing/hooks.go`

- **(a) xdc-geth-exact**: 698 lines / 28 KB. Adds:
  - `type Gas struct { Execution uint64; State uint64 }` — 2-D gas for tracing.
  - V2 hooks: `EnterHookV2`, `ExitHookV2`, `OpcodeHookV2`, `FaultHookV2`, `GasChangeHookV2`. Old V1 hooks kept but only one is invoked (V2 takes precedence).
  - `HasGasHook()` helper.
  - New gas-change reasons used by state_transition: `GasChangeTxIntrinsicGas`, `GasChangeTxGasForwarded`, `GasChangeRefundAccountCreation`, `GasChangeCallFailedExecution`, `GasChangeTxRefunds`, `GasChangeTxDataFloor`, `GasChangeTxLeftOverReturned`.
- **(b) XDPoSChain**: 367 lines / 16.7 KB. V1 hooks only: `EnterHook`, `ExitHook`, `OpcodeHook`, `FaultHook`, `GasChangeHook`. Single `uint64` gas. Has `GasChangeTxInitialBalance`, `GasChangeTxIntrinsicGas`, `GasChangeTxRefunds`, `GasChangeTxLeftOverReturned`, but no `GasChangeTxGasForwarded`, no `GasChangeRefundAccountCreation`, no `GasChangeCallFailedExecution`, no `GasChangeTxDataFloor`.
- **(c) Reuse**: **MODIFIED**.
- **(d) Adaptation**:
  - Add `Gas` struct (Execution, State).
  - Add V2 hook types and V2 dispatch logic in `Hooks` struct.
  - Add new gas-change reason constants (with new enum values — check there's no collision with existing enum values).
  - Keep V1 hooks working for backward compatibility.
  - Update package path imports.
- **(e) Risk**: **MEDIUM** — tracing only, not consensus; but V2 dispatch must be correct or tracers get duplicate events.

---

## 10. `params/config.go`

- **(a) xdc-geth-exact**: 21 `IsAmsterdam` matches. Adds:
  - `AmsterdamTime *uint64` field on `ChainConfig`.
  - `func (c *ChainConfig) IsAmsterdam(num *big.Int, time uint64) bool { return c.IsLondon(num) && isTimestampForked(c.AmsterdamTime, time) }`.
  - `Rules` struct: `IsAmsterdam` field.
  - `Rules()` method sets `rules.IsAmsterdam = c.IsAmsterdam(num, time)`.
  - Config compatibility check, banner string, `forkFor()` switch entry, `forkTime()` switch entry.
  - Default mainnet config includes `AmsterdamTime: newUint64(1791294816)`.
- **(b) XDPoSChain**: 0 Amsterdam matches. Has Osaka support but no Amsterdam fork rule.
- **(c) Reuse**: **YES** (pattern is well-established; copy from IsOsaka/IsCancun pattern).
- **(d) Adaptation**:
  - Add `AmsterdamTime` field to `ChainConfig` (with JSON tag `amsterdamTime,omitempty`).
  - Add `IsAmsterdam()` method (gate on `IsLondon`).
  - Add `IsAmsterdam` to `Rules` struct and `Rules()` method.
  - Add to `CheckConfigForkOrder` (or XDC equivalent) — make sure it sits after `OsakaTime` (or wherever in the order).
  - Add to banner, `forkFor()`, `forkTime()`.
  - DO NOT add to mainnet chainconfig default with a timestamp — leave `nil` for XDPoSChain mainnet (the fork hasn't activated there); make it configurable.
- **(e) Risk**: **LOW** — declarative config. The risk is forgetting a switch (e.g., `forkFor`/`forkTime`) which would break `eth_config` RPC.

---

## 11. `params/protocol_params.go`

- **(a) xdc-geth-exact**: Amsterdam-specific constants (lines 119-133, 178-179, 236-242):
  - `TxValueCost2780 = 6000` (EIP-2780).
  - `ColdAccountAccessAmsterdam = 3000`, `WarmAccountAccessAmsterdam = 100`, `AccountWriteAmsterdam = 9000`, `CallValueTransferAmsterdam = 11300`, `ColdStorageAccessAmsterdam = 2100`, `WarmStorageAccessAmsterdam = 100`, `StorageWriteAmsterdam = 10000`, `StorageClearRefundAmsterdam = 11616`, `CreateAccessAmsterdam = 12000`, `TxAccessListAddressGasAmsterdam = 2900`, `TxAccessListStorageKeyGasAmsterdam = 2000`.
  - `MaxCodeSizeAmsterdam = 65536`, `MaxInitCodeSizeAmsterdam = 2 * 65536`.
  - `BALItemCost = 2000` (builder access list cost).
  - `AccountCreationSize = 120`, `StorageCreationSize = 64`, `AuthorizationCreationSize = 23`, `CostPerStateByte = 1530`, `SystemMaxSStoresPerCall = 16`.
- **(b) XDPoSChain**: Has `MaxTxGas = 1 << 24`, `XDCGenesisGasLimit = 42000000` (note: different from xdc-geth-exact's `XDCBlockGasLimit = 420_000_000` — XDPoSChain uses a different constant name), `TxGas = 21000`, `TxGasContractCreation = 53000`. Has `MaxCodeSizeOsaka = 32768`. No Amsterdam constants.
- **(c) Reuse**: **YES** (constants, drop-in).
- **(d) Adaptation**:
  - Add all Amsterdam constants verbatim.
  - Reconcile `XDCBlockGasLimit` vs `XDCGenesisGasLimit`: XDPoSChain uses `XDCGenesisGasLimit` for genesis and `params.XDCBlockGasLimit` is missing. The XDPoSChain miner reads `w.config.GasCeil` directly (since `IsDynamicGasLimit` was removed). For Amsterdam the gas limit plateau must be enforced — likely need to add `XDCBlockGasLimit` constant or use existing `params.XDCGenesisGasLimit`.
- **(e) Risk**: **LOW** — pure constants.

---

## 12. `core/state_processor.go`

- **(a) xdc-geth-exact**: 76 matches on Amsterdam. Adds:
  - `bal.NewConstructionBlockAccessList()` initialization when Amsterdam.
  - `ProcessBuilderDepositQueue` call (EIP-8282).
  - `systemCallGasBudget(evm)` helper returning `(gasLimit uint64, gasBudget vm.GasBudget)` — Amsterdam branch computes `stateBudget = SystemMaxSStoresPerCall * CostPerStateByte * StorageCreationSize`.
  - Receipt comment: "GasUsed = max(tx_gas_used - gas_refund, calldata_floor_gas_cost), unchanged in the Amsterdam fork."
  - `ApplyTransactionWithEVM(...)` signature changes to accept time.
- **(b) XDPoSChain**: 589 lines. XDC-specific: XDCx tradingState, XDCxlending, `InitSignerInTransactions` with `wg.Go`, `ProcessParentBlockHash` EIP-2935, `ValidateXDCXApplyTransaction`, `ValidateXDCZApplyTransaction`, XDC-specific balance fee handling. Receipt assembly does NOT include EIP-2780 recipient surcharge logic.
- **(c) Reuse**: **MODIFIED**.
- **(d) Adaptation**:
  - Add Amsterdam branches: `if config.IsAmsterdam(number, time) { blockAccessList = bal.NewConstructionBlockAccessList() }`.
  - Add `systemCallGasBudget` helper (EIP-4788 system calls get a 2-D budget).
  - Wire `usedGas` accounting to use `gp.GasUsed()` (which now returns max(execution, state) post-Amsterdam).
  - Preserve XDC-specifics: tradingState, lending, tokenFee, XDCX order validation.
  - May not need `ProcessBuilderDepositQueue` (XDC doesn't have native ETH staking) — can stub or skip.
  - `ApplyTransaction` must be updated to thread `time` for `IsAmsterdam` checks.
- **(e) Risk**: **MEDIUM** — isolated to entry points; no consensus math here beyond wiring.

---

## 13. `core/types/transaction.go`

- **(a) xdc-geth-exact**: 0 matches on Amsterdam / StateGas / GasBudget. The 2-D gas model does NOT add fields to `types.Transaction`. The state-gas accounting is purely internal to EVM execution. (The reference's transaction.go is mostly upstream + SetCodeTx + BAL support.)
- **(b) XDPoSChain**: 818 lines. Has SetCodeTxType, holiman/uint256 — already up-to-date for Osaka. No Amsterdam-specific tx fields (and none needed).
- **(c) Reuse**: **YES** (no changes needed on this file).
- **(d) Adaptation**: **None**. The transaction type does not change under EIP-8037.
- **(e) Risk**: **LOW** (no-op).

---

## 14. `miner/worker.go`

- **(a) xdc-geth-exact**: 24 matches. Adds:
  - Line 295-300: post-Amsterdam uses `genParams.targetGasLimit` (CL-provided) instead of `miner.config.GasCeil`.
  - Line 344-348: EIP-7843 slot number validation post-Amsterdam.
  - Line 631-633: `if IsOsaka && !IsAmsterdam { filter.GasLimitCap = params.MaxTxGas }` — note the GasLimitCap is set ONLY if Amsterdam is NOT active. Post-Amsterdam the cap logic changes (presumably because EIP-8037 allows tx gas limit > MaxTxGas).
- **(b) XDPoSChain**: 1,361 lines. XDPoS-specific: `txMatchGasLimit = 40000000`, `maxBlockSizeBufferZone`, `maxGasTip = 1000 * params.GWei`. Does NOT use `params.XDCBlockGasLimit` directly — instead uses `w.config.GasCeil` (which is the source of bug #952 — fixed in xdc-geth-exact by pinning the gas limit). Uses `IsDynamicGasLimit` to decide between `CalcGasLimit` and `GasCeil`. Has Osaka GasLimitCap logic (without the `!IsAmsterdam` clause).
- **(c) Reuse**: **MODIFIED**.
- **(d) Adaptation**:
  - Add `if chainConfig.IsAmsterdam(header.Number, header.Time) && genParams.targetGasLimit != nil { gasCeil = *genParams.targetGasLimit }` — but adapt for XDPoS: XDPoS doesn't have a CL, so the target gas limit should be `params.XDCBlockGasLimit` (or keep using `w.config.GasCeil` with the plateau enforced).
  - Update Osaka GasLimitCap logic to add `&& !chainConfig.IsAmsterdam(...)` clause.
  - Preserve XDC-specifics: txMatchGasLimit for XDCX/lending txs, XDPoS consensus integration.
  - Keep the #952 fix (do not regress): continue pinning gas limit to 420M regardless of `--miner.gaslimit`.
- **(e) Risk**: **MEDIUM** — consensus-relevant but only at block assembly time.

---

## Summary Table

| # | File | Reuse | Risk | Notes |
|---|------|-------|------|-------|
| 1 | `core/vm/gascosts.go` | YES (new file) | CRITICAL | Foundation of 2-D gas |
| 2 | `core/vm/contract.go` | MODIFIED | HIGH | Frame gas budget |
| 3 | `core/vm/evm.go` | MODIFIED | CRITICAL | Entry point, refund semantics |
| 4 | `core/vm/interpreter.go` | MODIFIED | CRITICAL | Opcode loop |
| 5 | `core/vm/operations_acl.go` | MODIFIED | CRITICAL | SSTORE/SLOAD/CALL costs |
| 6 | `core/vm/gas_table.go` | MODIFIED | CRITICAL | All gas cost fns |
| 7 | `core/state_transition.go` | MODIFIED | CRITICAL | Settlement, refunds, halting |
| 8 | `core/gaspool.go` | MODIFIED | CRITICAL | 2-D block pool |
| 9 | `core/tracing/hooks.go` | MODIFIED | MEDIUM | V2 trace hooks |
| 10 | `params/config.go` | YES (pattern) | LOW | IsAmsterdam fork rule |
| 11 | `params/protocol_params.go` | YES | LOW | Amsterdam constants |
| 12 | `core/state_processor.go` | MODIFIED | MEDIUM | Block processing wiring |
| 13 | `core/types/transaction.go` | YES (no-op) | LOW | No tx-type changes |
| 14 | `miner/worker.go` | MODIFIED | MEDIUM | Block assembly |

## Recommended Port Order

1. `params/config.go` — add `AmsterdamTime`, `IsAmsterdam`, `Rules.IsAmsterdam`.
2. `params/protocol_params.go` — add Amsterdam constants.
3. `core/vm/gascosts.go` — create new file.
4. `core/tracing/hooks.go` — add `Gas` struct, V2 hooks, new gas-change reasons.
5. `core/gaspool.go` — 2-D pool.
6. `core/vm/gas_table.go` — `GasCosts` return types, Amsterdam branches.
7. `core/vm/operations_acl.go` — Amsterdam access-list costs.
8. `core/vm/contract.go` — GasBudget field.
9. `core/vm/evm.go` — Amsterdam call/create paths, CostPerStateByte.
10. `core/vm/interpreter.go` — GasCosts in main loop.
11. `core/state_transition.go` — Amsterdam state transition (largest single change).
12. `core/state_processor.go` — wire systemCallGasBudget, time-threading.
13. `miner/worker.go` — GasLimitCap clause, target gas limit.

Build + test after each step.
