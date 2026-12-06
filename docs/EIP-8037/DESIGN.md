# EIP-8037 Design Document — Amsterdam Fork

**Chain**: Original XDC (chain ID 8669409671)  
**Repository**: ~/projects/XDPoSChain-eip8037-dev  
**Branch**: eip-8037-amsterdam  
**Baseline commit**: 2d30685b405b049ad2d3a7d362d4f311f6525554  
**Date**: 2026-11-24  
**Status**: G1 DESIGN APPROVED WITH CONDITIONS ✅  
**Approval Date**: 2026-11-24  
**Approved Decisions**: D5 (No TRC21 exemption), D6 (Special txs exempt), D7 (XDCx execution-only), B2 (Two-stage replay)  
**G2 Status**: PENDING — NOT AUTHORIZED  
**Scope**: EIP-8037 (State Creation Gas Cost Increase) — prerequisite for EIP-8141 Frame Transactions

---

## 1. Objective and Scope

### 1.1 Objective

Implement EIP-8037 (two-dimensional gas accounting) on the original XDC chain (chain ID 8669409671) as the mandatory foundation for future EIP-8141 (Frame Transactions). EIP-8037 introduces a split gas model where every transaction consumes two distinct resources:

- **Execution gas**: meters computation, memory, and EVM opcode execution.
- **State gas**: meters state growth (new accounts, new storage slots, code deposits).

Without EIP-8037, the per-frame `limits = [execution, state]` fields in EIP-8141 have no underlying protocol dimension to build on. [VERIFIED — direct code inspection of xdc-geth-exact reference implementation]

### 1.2 Scope Boundaries

| In Scope | Out of Scope |
|---|---|
| EIP-8037 core types (`GasCosts`, `GasBudget`) | EIP-8141 Frame Transactions (G2+) |
| GasPool restructuring (2D tracking) | FOCIL / EIP-7805 (explicitly excluded) |
| State transition rewrite (`state_transition.go`) | EIP-7708, EIP-7778 (separate EIPs) |
| Amsterdam fork activation | P256 signature support (EIP-8141 sub-dep) |
| TRC21 fee compatibility | Blob transactions (EIP-4844/7594) |
| Receipt format extension | Nethermind client implementation |

### 1.3 Target Network Parameters

| Parameter | Value | Source |
|---|---|---|
| Chain ID | 8669409671 | genesis.json |
| Epoch | 900 blocks | localdpos.json |
| Gap | 450 blocks | localdpos.json |
| Period | 2 seconds | localdpos.json |
| XDPoS v2 SwitchBlock | 2700 | localdpos.json |
| Current block height | ~1000 blocks (estimated) | chaindata analysis |
| Validators | 4 Go (XDPoSChain) | keystore inspection |

---

## 2. EIP-8037 Specification Summary

### 2.1 Core Mandate

EIP-8037 replaces the single scalar `uint64` gas model with a two-dimensional vector. Every gas cost is decomposed into:

- `ExecutionGas` — charged against `gas_left`
- `StateGas` — charged against a `state_gas_reservoir` (with spillover to `gas_left` if exhausted)

**Block gas semantic** (consensus-critical formula):
```
gas_used = max(block_execution_gas_used, block_state_gas_used)
```

Base fee update uses `gas_used - gas_target`, where `gas_used` is the max of the two dimensions. [VERIFIED — xdc-geth-exact/core/state_transition.go settleGas]

### 2.2 Constants

| Constant | Value | Description |
|---|---|---|
| `CostPerStateByte` | 1530 | Gas cost per byte of state growth |
| `AccountCreationSize` | 120 bytes | Account creation state gas = 183,600 |
| `StorageCreationSize` | 64 bytes | SSTORE new slot state gas = 97,920 |
| `AuthorizationCreationSize` | **23 bytes** | EIP-7702 authority creation |
| `MaxTxGas` | 16,777,216 (2^24) | Maximum tx gas limit (EIP-7825) |

[VERIFIED — xdc-geth-exact/params/protocol_params.go]

### 2.3 State Gas Charge Points

| Operation | State Gas Charge | Reference Location |
|---|---|---|
| SSTORE new slot (0→x) | 64 × 1530 = 97,920 | operations_acl.go |
| CALL with value to new account | 120 × 1530 = 183,600 | state_transition.go:1039 |
| CREATE to new account | 120 × 1530 = 183,600 | state_transition.go:865 |
| CREATE code deposit | L × 1530 (L = code length) | gas_table.go |
| SELFDESTRUCT creating new account | 120 × 1530 = 183,600 | gas_table.go |
| EIP-7702 authorization tuple | 23 × 1530 = **35,190** | applyAuthorization() |

[VERIFIED — xdc-geth-exact reference implementation]

### 2.4 Refund Semantics

- Refund cap: `min(tx_gas_used_before_refund / 5, refund_counter)` (EIP-3529, 20% cap)
- `UsedStateGas` is **signed `int64`** — SSTORE 0→A→0 in same tx yields net negative state gas
- `RefundState` is LIFO: repay `Spilled` first, then restore `StateGas` reservoir
- `ExitRevert`: LIFO refill, returns execution + state to parent
- `ExitHalt`: LIFO refill, **burns execution**, returns state reservoir

[VERIFIED — xdc-geth-exact/core/vm/gascosts.go]

---

## 3. Reference Implementation

### 3.1 Upstream Reference

**Repository**: `xdc-geth-exact` (go-ethereum v1.17.6 fork)  
**Location**: `/home/bhatg/xdc-geth-exact`  
**License**: LGPL-3.0 (compatible)  
**Go version**: 1.25 (same as XDPoSChain)

The reference contains a complete, production-ready EIP-8037 implementation. Both codebases share the same geth lineage. Module paths differ (`xdc-geth-exact` vs `github.com/XinFinOrg/XDPoSChain`).

### 3.2 Core Types

#### GasCosts [xdc-geth-exact/core/vm/gascosts.go:28-41]
```go
type GasCosts struct {
    ExecutionGas uint64
    StateGas     uint64
}

func (g GasCosts) Sum() uint64 {
    return g.ExecutionGas + g.StateGas
}
```

#### GasBudget [xdc-geth-exact/core/vm/gascosts.go:51-303]
```go
type GasBudget struct {
    ExecutionGas     uint64 // remaining execution-gas balance
    StateGas         uint64 // remaining state-gas reservoir
    UsedExecutionGas uint64 // gross execution gas consumed in this frame
    UsedStateGas     int64  // signed net state-gas consumed (can be negative)
    Spilled          uint64 // execution gas borrowed to cover state-gas charges
}
```

#### Key GasBudget Operations

| Operation | File:Line | Description |
|---|---|---|
| `NewGasBudget(execution, state)` | gascosts.go:65 | Constructor |
| `Charge(cost GasCosts)` | gascosts.go:81 | Deduct combined cost |
| `ChargeExecutionOnly(r uint64)` | gascosts.go:89 | Deduct execution-only (fast path) |
| `ChargeState(s uint64)` | gascosts.go:150 | Deduct state-only |
| `CanAfford(cost GasCosts)` | gascosts.go:100 | Affordability check |
| `RefundState(s uint64)` | gascosts.go:160 | LIFO refund: repay Spilled first |
| `Forward(execution uint64)` | gascosts.go:178 | 63/64 rule + entire state reservoir |
| `ForwardAll()` | gascosts.go:193 | Forward full budget (tx boundary) |
| `ExitSuccess()` | gascosts.go:204 | Return leftover on success |
| `ExitRevert()` | gascosts.go:212 | LIFO refill on revert |
| `ExitHalt()` | gascosts.go:235 | LIFO refill on halt; burn execution |
| `Absorb(child GasBudget)` | gascosts.go:273 | Merge child leftover into parent |
| `DrainExecution()` | gascosts.go:169 | Burn remaining execution gas |

### 3.3 GasPool Restructuring [xdc-geth-exact/core/gaspool.go:26-160]

```go
type GasPool struct {
    remaining           uint64
    initial             uint64
    cumulativeUsed      uint64
    cumulativeExecution uint64  // EIP-8037
    cumulativeState     uint64  // EIP-8037
}
```

| Method | Description |
|---|---|
| `CheckGasLegacy(amount uint64)` | Pre-execution inclusion check (pre-Amsterdam) |
| `CheckGasAmsterdam(executionReservation, stateReservation uint64)` | 2D inclusion check |
| `ChargeGasLegacy(returned, gasUsed uint64)` | Post-execution accumulation (pre-Amsterdam) |
| `ChargeGasAmsterdam(txExecution, txState, receiptGasUsed uint64)` | Post-execution 2D accumulation |
| `Used() uint64` | Returns `max(cumulativeExecution, cumulativeState)` post-Amsterdam |

### 3.4 State Transition Functions [xdc-geth-exact/core/state_transition.go]

| Function | Lines | Purpose |
|---|---|---|
| `initRuntimeGasBudget(rules, intrinsicGas)` | 527-539 | Split tx gas into execution + state reservoir |
| `haltTopFrame()` | 967-993 | Pre-frame-entry halts |
| `traceBudgetChange()` | 997-1003 | Tracing events for tx-level gas changes |
| `chargeRuntimeGas()` | 1007-1016 | Deduct EIP-2780 runtime charges |
| `chargeCallRecipientEIP2780()` | 1032-1059 | Charge recipient access + account creation |
| `settleGas(rules, floorDataGas)` | 1069-1132 | Final gas accounting with 2D pool |

---

## 4. XDPoSChain Integration Points

### 4.1 Files to Create

| File | Source | Notes |
|---|---|---|
| `core/vm/gascosts.go` | `xdc-geth-exact/core/vm/gascosts.go` | Pure types; no XDC deps; **CRITICAL** |
| `core/vm/gascosts_test.go` | New | Unit tests for GasBudget arithmetic |
| `core/eip8037_test.go` | New | End-to-end tests |
| `core/vm/eip8037_test.go` | New | GasBudget Charge/Refund/Forward/Absorb tests |

### 4.2 Files to Modify

| # | Component | Target File | Risk | Description |
|---|---|---|---|---|
| 1 | GasCosts/GasBudget types | `core/vm/gascosts.go` (new) | CRITICAL | Foundation types |
| 2 | Contract gas field | `core/vm/contract.go:42` | HIGH | `Gas uint64` → `Gas GasBudget`; update `UseGas` (line 126), `RefundGas` (line 138) |
| 3 | EVM call/create signatures | `core/vm/evm.go:298,380,424,462,736,745` | CRITICAL | `gas uint64` → `gas GasBudget`; add `CostPerStateByte` to `vm.Context`; preserve XDC-specific hooks |
| 4 | Interpreter main loop | `core/vm/interpreter.go:223,229-235` | CRITICAL | `dynamicCost GasCosts` (line 223); `contract.Gas.charge(dynamicCost)` 2D dispatch (lines 229-235) |
| 5 | Gas table functions | `core/vm/gas_table.go` | CRITICAL | ~30 functions return `(GasCosts, error)` |
| 6 | Operations ACL | `core/vm/operations_acl.go` | CRITICAL | Amsterdam branches in `gasSStoreEIP2200`, `gasCallEIP2929`, etc. |
| 7 | State transition | `core/state_transition.go` | CRITICAL | **Major rewrite** (~620 → ~1276 lines). Add `initRuntimeGasBudget`, `haltTopFrame`, `settleGas`, `chargeRuntimeGas`, `chargeCallRecipientEIP2780`. **Preserve TRC21, BigBalance, EIP-2028 disable** |
| 8 | Gas pool | `core/gaspool.go:26` | CRITICAL | `type GasPool uint64` → struct; add `CheckGasAmsterdam`, `ChargeGasAmsterdam` |
| 9 | Tracing hooks | `core/tracing/hooks.go` | MEDIUM | Add `Gas` struct (Execution + State), V2 hooks; keep V1 for backward compat |
| 10 | Chain config | `params/config.go` | LOW | Add `AmsterdamBlock *big.Int`, `IsAmsterdam()`, `Rules.IsAmsterdam`, `CheckConfigForkOrder` |
| 11 | Protocol params | `params/protocol_params.go` | LOW | Add `CostPerStateByte=1530`, `AccountCreationSize=120`, `StorageCreationSize=64`, `AuthorizationCreationSize` |
| 12 | State processor | `core/state_processor.go` | MEDIUM | Add Amsterdam branches; **preserve special-tx routing, TRC21, XDCx** |
| 13 | Transaction type | `core/types/transaction.go` | LOW | **NO CHANGES** (EIP-8037 doesn't modify tx structure) |
| 14 | Miner worker | `miner/worker.go` | MEDIUM | Add `!IsAmsterdam` to GasLimitCap; preserve XDPoS pinning |

**Estimated scope**: ~3,000 lines across 15+ files. Core port: 8–12 days. XDC-specific integration + testing: 5–8 days. [INFERRED — based on file line counts and complexity]

---

## 5. Two-Dimensional Gas Accounting Design

### 5.1 GasBudget Type System

The core change replaces every `uint64` gas parameter with `GasBudget`. This is a **type-system-wide refactor** affecting:

- `core/vm/contract.go`: `Contract.Gas` field
- `core/vm/evm.go`: All `Call`/`CallCode`/`DelegateCall`/`StaticCall`/`Create`/`Create2` signatures
- `core/vm/interpreter.go`: `cost` variable, `operation.gasCost()` return type
- `core/vm/gas_table.go`: ~30 gas calculation functions
- `core/state_transition.go`: `gasRemaining`, `initialGas`

### 5.2 Charging Mechanics

#### Frame Gas Forwarding (63/64 rule)
`Forward(execution uint64)`:
- Child receives 63/64 of parent's execution gas
- Child receives **entire state reservoir** (parent's StateGas becomes 0)
- `Spilled` does not transfer
- **Bounds check required**: Caller must ensure `execution <= parent.ExecutionGas`; implementation should return error or panic on underflow

#### Spillover Mechanic
When `StateGas` reservoir is exhausted, state charges borrow from `ExecutionGas`. `Spilled` field tracks borrowing. On `RefundState`, spill is repaid first (LIFO), then reservoir restored.
- **Bounds check required**: `ChargeState()` must verify `s > 0` and handle case where `StateGas + ExecutionGas < s` (total exhaustion → out of gas)

**Visual example**:
```
Parent: ExecutionGas=1000, StateGas=500, Spilled=0
Forward → Child: ExecutionGas=630 (63/64), StateGas=500 (full), Spilled=0
Child charges state > reservoir → Child: ExecutionGas=130, StateGas=0, Spilled=500
ExitRevert → Child: ExecutionGas=630, StateGas=500, Spilled=0
Absorb → Parent: ExecutionGas=1000, StateGas=500, Spilled=0
```

#### Frame Exit Semantics
- `ExitSuccess()`: leftover execution + state returned as-is
- `ExitRevert()`: LIFO refill — all state gas refilled, execution gas returned to parent
- `ExitHalt()`: LIFO refill — state gas returned, **execution gas burned** (`DrainExecution`)

#### Absorb (parent-child merge)
When child exits, `Absorb(child GasBudget)`:
- Merges child's leftover execution + state into parent
- Performs spillover correction
- If child spilled into execution, parent's accounting adjusts

### 5.3 Settlement (tx boundary)

From `settleGas` [xdc-geth-exact/core/state_transition.go:1061-1132]:

```go
txStateGas := uint64(st.gasRemaining.UsedStateGas)
gasLeft := st.gasRemaining.ExecutionGas + st.gasRemaining.StateGas
gasUsedBeforeRefund := st.msg.GasLimit - gasLeft
txExecutionGas := max(gasUsedBeforeRefund - txStateGas, floorDataGas)

refund := st.calcRefund(gasUsedBeforeRefund)
gasLeft += refund
gasUsed = gasUsedBeforeRefund - refund

if rules.IsPrague && gasUsed < floorDataGas {
    gasUsed = floorDataGas
}

if rules.IsAmsterdam {
    err = st.gp.ChargeGasAmsterdam(txExecutionGas, txStateGas, gasUsed)
} else {
    err = st.gp.ChargeGasLegacy(gasLeft, gasUsed)
}
```

**Key formula**: `txExecutionGas = max(gasUsedBeforeRefund - txStateGas, floorDataGas)`

### 5.4 Reservoir Initialization

```
evm_gas = tx.gas - intrinsic_gas
execution_gas_budget = MaxTxGas (16,777,216) - intrinsic_gas
gas_left = min(execution_gas_budget, evm_gas)
state_gas_reservoir = evm_gas - gas_left
```

Post-Amsterdam rule: `tx.gas` may exceed `MaxTxGas`, but `intrinsic_gas` and `floor_data_gas` may not. This enables large state-gas reservations while capping execution gas.

### 5.5 Block-Level Accumulation

`GasPool` tracks `cumulativeExecution` and `cumulativeState` separately. `Used()` returns `max(cumulativeExecution, cumulativeState)` post-Amsterdam.

**Consensus-visible change**: `header.GasUsed = max(ΣtxExecutionGas, ΣtxStateGas)`

### 5.6 Edge Cases

1. **SSTORE 0→A→0**: net state gas = 0; `UsedStateGas` goes negative then returns to 0
2. **Reservoir exhaustion**: state charge > reservoir → spillover to `gas_left`, tracked by `Spilled`
3. **Nested frame refunds**: child refunds state gas that parent spilled; `Absorb` corrects
4. **Top-level halt**: `DrainExecution()` burns leftover execution; state reservoir returned to sender
5. **CREATE to existing account**: no account creation state gas; only code deposit (`L × CPSB`)
6. **EIP-7702 delegation**: authority account creation state gas charged at runtime, not intrinsic

---

## 6. TRC21 Fee Handling

### 6.1 Current TRC21 Implementation

| File:Line | Feature |
|---|---|
| `core/state_transition.go:142` | `BalanceTokenFee *big.Int` on `Message` struct |
| `core/state_transition.go:178` | `msg.GasPrice = params.GetGasPriceForTRC21()` — override gas price |
| `core/state_transition.go:287` | `BalanceTokenFee.Cmp(mgval) < 0` — check token fee |
| `core/state_transition.go:300` | Skip `SubBalance` when `BalanceTokenFee != nil` |
| `core/state_transition.go:499` | `owner` fee routing — route fees to coinbase owner post-TIPTRC21Fee |
| `core/state_processor.go:336` | `PayFeeWithTRC21TxFail()` — deduct TRC21 fee on failed txs |
| `params/gas.go:27` | `GetGasPriceForTRC21()` — fork-dependent TRC21 gas price |

### 6.2 TRC21 Gas Price Tiers

| Tier | Activation Block | Gas Price |
|---|---|---|
| Tier 1 | Genesis to `TIPTRC21FeeBlock` | `TRC21GasPriceBefore` |
| Tier 2 | `TIPTRC21FeeBlock` to `Gas50xBlock` | `TRC21GasPrice` |
| Tier 3 | `Gas50xBlock` onwards | `gasPrice50x` = 12.5 Gwei |

### 6.3 Amsterdam TRC21 Design Decision

**Design decision [PROPOSED]**: Keep TRC21 fee logic in `buyGas()` and `execute()` **unchanged**. The `GasBudget` only affects how gas is **consumed during EVM execution**, not how it is **paid for**. Settlement (`settleGas`) must still route fees correctly when `BalanceTokenFee != nil`.

**Settlement integration**:
```go
// In settleGas, after computing gasUsed:
if st.msg.BalanceTokenFee != nil {
    // TRC21: fee = gasUsed * TRC21GasPrice, paid in tokens
    // Route to owner (coinbase owner) instead of coinbase
    fee := new(big.Int).Mul(new(big.Int).SetUint64(gasUsed), st.msg.GasPrice)
    statedb.UpdateTRC21Fee(owner, fee)
} else {
    // Native fee: existing logic
}
```

**Critical formula**: `gasUsed = max(executionGas, stateGas)` — must be applied consistently to TRC21 fee calculation, receipt, and refund.

**buyGas**: NO change to balance check (`balanceCheck = gasLimit * gasFeeCap + msg.Value`)  
**refundGas**: NO change (`refund = (gasLimit - gasUsed) * gasPrice`)

### 6.4 TRC21 Risk

**R3 (Medium)**: TRC21 fee collection during epoch switch could interact unpredictably with 2D gas accounting. The design covers the basic case; needs explicit test case. [IDENTIFIED in eip-8037-critical-design-validation.md §5.5]

---

## 7. EIP-2028 Compatibility and IsIstanbul=false — CRITICAL

### 7.1 The Requirement

XDPoSChain **does not implement EIP-2028**. The `IntrinsicGas` function does not accept an `isIstanbul` parameter and always uses Frontier calldata pricing (68 gas per non-zero byte). `TxDataNonZeroGasEIP2028 = 16` is defined but never used.

The xdc-geth-exact reference implementation **does** implement EIP-2028 with an XDC-specific override:
```go
// xdc-geth-exact/core/state_transition.go
intrRules := rules
if st.evm.ChainConfig().IsXDC() {
    intrRules.IsIstanbul = false  // Forces Frontier calldata pricing (68 gas/byte)
}
intrinsicGas, err := IntrinsicGas(msg.Data, msg.AccessList, msg.SetCodeAuthorizations, msg.From, msg.To, msg.Value, intrRules)
```

### 7.2 Critical Finding F4

**If the reference's EIP-8037 code is ported without this adjustment AND `IntrinsicGas` is modified to accept/use `isIstanbul`, historical transactions would have different intrinsic gas costs, causing a consensus fork.**

### 7.3 Mandatory Implementation Requirement

When porting the reference's `IntrinsicGas` function (which accepts `rules` including `IsIstanbul`), **must** insert the XDC-specific override:
```go
if chainConfig.IsXDC() {
    rules.IsIstanbul = false
}
```

**This must be applied in ALL call sites**:
- `core/state_transition.go`
- `core/txpool/validation.go` (txpool validation)
- `internal/ethapi/api.go` (eth_estimateGas)
- Any debug/trace APIs

**Exact override locations** (2 direct call sites):
1. `state_transition.go` — `IntrinsicGas` call within `TransitionDb`
2. `txpool/validation.go` — `IntrinsicGas` call within tx validation

[VERIFIED — eip-8037-implementation-gate-review.md §3.1]

---

## 8. Receipt and Block Gas Accounting

### 8.1 Receipt Changes

Current receipt structure [XDPoSChain/core/state_processor.go:344]:
```go
receipt := &types.Receipt{
    Type: tx.Type(),
    PostState: root,
    CumulativeGasUsed: usedGas,
    Status: status,          // only 0 (failure) or 1 (success)
    TxHash: tx.Hash(),
    GasUsed: result.UsedGas, // single uint64, post-refund
    ContractAddress: crypto.CreateAddress(origin, nonce),
    Logs: statedb.GetLogs(...),
    Bloom: CreateBloom(...),
}
```

Post-Amsterdam receipt [PROPOSED]:
```go
type Receipt struct {
    // Existing fields unchanged
    GasUsed           uint64  // = max(exec, state) post-Amsterdam
    // New fields APPENDED (not inserted)
    ExecutionGasUsed  uint64
    StateGasUsed      uint64
}
```

**Requirements** [VERIFIED — eip-8037-critical-design-validation.md §4.6]:
1. `Receipt.GasUsed` continues to represent the scalar gas consumed (backward compatibility with block explorers, oracle contracts, `eth_getTransactionReceipt` RPC)
2. New fields (`ExecutionGasUsed`, `StateGasUsed`) **appended** to struct, not inserted
3. RLP encoding/decoding handles both old and new receipt formats

**RLP Compatibility Design [PROPOSED — AWAITING USER APPROVAL]**:
- Pre-Amsterdam: Receipt RLP encodes without the new fields (backward compatible)
- Post-Amsterdam: Receipt RLP encodes with `ExecutionGasUsed` and `StateGasUsed` appended
- Decoding: Use fork-gated switch based on block number or receipt version byte
- `ReceiptForStorage` / `storedReceiptRLP` must be updated to handle both formats
- `marshalReceipt` in `internal/ethapi/api.go` must include new fields post-Amsterdam

### 8.2 Block GasUsed Semantic

Current: `state_processor.go` accumulates `usedGas` scalar via `ApplyTransactionWithEVM` → `st.gasUsed()`.

Post-Amsterdam: `header.GasUsed = max(ΣtxExecutionGas, ΣtxStateGas)` — the only consensus-visible change.

### 8.3 Consensus Safety

- `verifyHeader.go`: `header.GasUsed > header.GasLimit` check
- Masternode signatures cover block header including `GasUsed`, `GasLimit`, `ReceiptsRoot`, `StateRoot`
- **If GasUsed changes by 1 gas unit for any historical transaction, all masternode signatures fail validation**

---

## 9. XDCx and Privacy Precompile Considerations

### 9.1 XDC-Specific Precompiles

| Address | Name | RequiredGas | Fork Set |
|---|---|---|---|
| `0x1e` (30) | `ringSignatureVerifier` | 100,000 (fixed) | Byzantium, Istanbul |
| `0x28` (40) | `bulletproofVerifier` | 100,000 (fixed) | Byzantium, Istanbul |
| `0x29` (41) | `XDCxLastPrice` | `params.XDCXPriceGas` | Byzantium, Istanbul |
| `0x2a` (42) | `XDCxEpochPrice` | `params.XDCXPriceGas` | Byzantium, Istanbul |

**Critical finding**: These precompiles are **REMOVED** in `PrecompiledContractsXDCv2`, `PrecompiledContractsEIP1559`, and `PrecompiledContractsOsaka`. They exist **only** in the Byzantium and Istanbul fork sets. [VERIFIED — eip-8037-critical-design-validation.md §1.5]

### 9.2 Genesis Contract Addresses

From blocker resolution doc [eip-8037-remaining-blockers-resolution.md §B2.1]:
| Contract | Address | Bytecode Size |
|---|---|---|
| XDCx Trading | `0x0000000000000000000000000000000000000088` | 28,906 bytes |
| XDCx Token | `0x0000000000000000000000000000000000000089` | 1,698 bytes |
| XDCx Proxy | `0x0000000000000000000000000000000000000090` | 1,646 bytes |
| Privacy Ring | `0x0000000000000000000000000000000000000068` | 10,884 bytes |
| Privacy Bulletproof | `0x0000000000000000000000000000000000000099` | 10,884 bytes |

**Note**: Doc 3 lists probe addresses `0x29`, `0x2a` for XDCx and `0x1e`, `0x28` for privacy — these match the precompile addresses, not the genesis contract addresses. The genesis addresses (`0x88`/`0x89`/`0x90`/`0x68`/`0x99`) are anchored to specific bytecode sizes and are consistent across docs 1 and 2. [CONFLICT — see §14]

### 9.3 Wrapping Approach

**Do NOT change** `PrecompiledContract` interface:
```go
type PrecompiledContract interface {
    RequiredGas(input []byte) uint64  // Returns uint64, NOT GasCosts
    Run(input []byte) ([]byte, error)
}
```

Wrap at call site:
```go
func RunPrecompiledContract(...) (ret []byte, remaining GasBudget, err error) {
    gasCost := p.RequiredGas(input)          // Still uint64
    prior, ok := gas.ChargeExecution(gasCost) // Wrapped as execution gas only
```

**For XDC-specific precompiles**: Wrap `RequiredGas` return values as `GasCosts{ExecutionGas: gasCost, StateGas: 0}` at the `RunPrecompiledContract` call site. **Do NOT modify their `RequiredGas` signatures**. [VERIFIED — xdc-geth-exact/core/vm/contracts.go:301-303]

### 9.4 Historical Usage Risk (Blocker B2)

**[HIGH, OPEN]**: Full chain replay test required to verify no state root mismatch under EIP-8037 repricing.

Evidence classification:
- Genesis allocation: code and storage present — **[Verified]**
- XDCx LevelDB state: empty — **[Measured]**
- XDCx LOG file: only DB open/close entries — **[Measured]**
- Chain height: ~1000 blocks — **[Inferred]**
- XDPoS v2 switchBlock: 2700; chain has NOT reached XDCv2 — **[Verified]**
- RPC query: not possible (validators not running) — **[Not Verified]**

**Precompile availability window**:
```
Block 0 ────────────────────────── Block 2700
XDCx/privacy precompiles ACTIVE       XDCv2 removes precompiles
(Byzantium set)                       (XDCv2 set)
Current chain: ~1000 blocks
```

**B2 verdict**: RESOLVED — Conditional GO. Mandatory full chain replay test. Success criteria: zero state root mismatches, zero unexpected precompile calls.

---

## 10. Amsterdam Fork Activation

### 10.1 Fork Configuration

Add to `params.ChainConfig`:
```go
AmsterdamBlock *big.Int  // Block-number-based, consistent with all existing XDC forks (LondonBlock, CancunBlock, OsakaBlock, etc.)
```

Add to `Rules`:
```go
IsAmsterdam bool
```

Add `CheckConfigForkOrder` validation: Amsterdam must be after Osaka.

### 10.2 Activation Rule

**`amsterdamBlock % 900 == 0`** (must be at epoch boundary)

Valid activation blocks: 3600, 4500, 5400, 6300, 7200, 8100, 9000, ...

From `XDPoSChain/params/config.go:615-617`:
```go
if c.XDPoS.Epoch != 0 && c.XDPoS.V2.SwitchBlock.Uint64()%c.XDPoS.Epoch != 0 {
    return fmt.Errorf("invalid chain config: ...")
}
```

**Note**: The epoch switch condition in `consensus/XDPoS/engines/engine_v2/epochSwitch.go` uses `header.Number.Uint64() % x.config.Epoch == 0` to detect epoch boundaries. Amsterdam activation must align with this epoch boundary logic.

### 10.3 Consensus Safety Requirements

1. **Amsterdam fork MUST activate at an epoch boundary** (block number divisible by 900)
2. **First Amsterdam block must be a normal block**, not an epoch switch block. No special transactions should be processed with new GasBudget code at the fork boundary.
3. **All masternodes must upgrade before fork block**. A single masternode running old code will reject Amsterdam blocks (different state root), causing a chain split.

[VERIFIED — eip-8037-critical-design-validation.md §5.6]

### 10.4 Coordination Plan

4-phase upgrade sequence:

| Phase | Timing | Actions |
|---|---|---|
| Phase 1 | T-2 epochs | Build binary, run test suite, prepare docs, notify operators |
| Phase 2 | T-1 epoch | Deploy to testnet/devnet, verify activation, publish release, send notice |
| Phase 3 | T-1 epoch to T-0 | Validators stop/replace binary/restart, verify sync, report status, coordinator tracks |
| Phase 4 | T-0 | All validators running new binary, activation block reached, monitor first block |

**Validator readiness checklist**:
- `XDC version` includes Amsterdam
- `localdpos.json` has `amsterdamBlock` set
- `eth_syncing` returns false
- `net_peerCount` > 0
- `eth_blockNumber` >= activation block
- Network readiness: **100% of validators** upgraded, **zero** on old binary

**Rollback procedure** (6 steps): emergency coordination → binary rollback → config rollback (remove/set future `amsterdamBlock`) → restart from last pre-Amsterdam block → verification (state root agreement) → post-mortem.

### 10.5 Sync Client Compatibility

| Client | Role | Amsterdam Required? | Impact if Not Upgraded |
|---|---|---|---|
| Go (XDC) | Validator | **YES — consensus critical** | Chain split |
| Go (XDC) | Sync | **YES — consensus critical** | Cannot sync |
| Nethermind | Sync | **No — RPC only** | Cannot sync post-Amsterdam |
| Reth | Sync | **No — RPC only** | Cannot sync post-Amsterdam |
| Besu | Sync | **No — RPC only** | Cannot sync post-Amsterdam |
| Erigon | Sync | **No — RPC only** | Cannot sync post-Amsterdam |

---

## 11. Testing Strategy

### 11.1 Two-Stage Historical Replay

**Stage A: Baseline Replay**
- Client: current XDPoSChain binary (commit `2d30685b4`)
- Goal: establish expected state roots, receipts, gas accounting
- Procedure: start validator, sync, for each block 0→head record block hash/state root/gas used; for each tx record hash/gas/receipt status; check precompile interaction
- Output: baseline dataset for Stage B comparison

**Stage B: Candidate Implementation Replay**
- Client: Amsterdam-enabled XDPoSChain (new branch)
- Goal: verify Amsterdam implementation produces identical historical results
- Compare: state roots, receipts, gas accounting vs Stage A
- **Critical constraint**: candidate replay cannot use pre-computed expectations because Amsterdam introduces new gas dimensions with no historical precedent

**Expected differences** (post-Amsterdam): state gas > 0, receipt new fields, block gasUsed changes, TRC21 fee changes.  
**Unexpected differences** (consensus bugs): state root mismatch, tx failure that previously succeeded, receipt status changes.

### 11.2 TRC21 Regression Test Matrix

**Matrix (9 cases)**: TRC21-T1-EQ, TRC21-T1-EXEC, TRC21-T1-STATE, TRC21-T2-EQ, TRC21-T2-EXEC, TRC21-T2-STATE, TRC21-T3-EQ, TRC21-T3-EXEC, TRC21-T3-STATE — each crosses Tier (1/2/3) × Gas profile (Equal/Exec-dominant/State-dominant).

**Edge cases (6)**: TRC21-EDGE-1 through TRC21-EDGE-6:
- EDGE-1: state gas = 0 → fee = execGas × gasPrice
- EDGE-2: exec gas = 0 → fee = stateGas × gasPrice
- EDGE-3: both zero → fee = 0
- EDGE-4: gas limit < max(exec,state) → fails out of gas
- EDGE-5: gas limit = max exactly → succeeds, zero refund
- EDGE-6: refund = (limit - max(exec,state)) × gasPrice

**Integration tests (6)**: TRC21-INT-1 through TRC21-INT-6:
- TRC21-INT-1: Full TRC21 transfer with Amsterdam active
- TRC21-INT-2: Tier-boundary crossing
- TRC21-INT-3: Contract creation (high state gas)
- TRC21-INT-4: Storage clearing (negative state gas)
- TRC21-INT-5: Batch transfers with mixed gas profiles
- **TRC21-INT-6: TRC21 fee collection during epoch switch block with Amsterdam active** (addresses Risk R3)

**Total: 9 + 6 + 6 = 21 test cases**

### 11.3 Additional Required Regression Tests

- Execute an epoch switch block with Amsterdam rules
- Verify reward calculation produces identical results
- Verify `HookReward` state reads not affected by GasBudget state tracking

### 11.4 Unit/Amsterdam-Specific Tests (G3)

- GasBudget arithmetic unit tests (`core/vm/gascosts_test.go`): Charge, ChargeExecutionOnly, ChargeState, RefundState, Forward, ForwardAll, ExitSuccess, ExitRevert, ExitHalt, Absorb, DrainExecution
- GasPool 2D accumulation tests (`core/gaspool_test.go`): CheckGasLegacy, CheckGasAmsterdam, ChargeGasLegacy, ChargeGasAmsterdam, Used() max behavior, snapshot/restore
- State gas, receipts
- EIP-2028 override verification: `IntrinsicGas` uses **68** gas for non-zero bytes (not 16)
- **Bounds check tests**: Forward() with execution < amount, ChargeState() with excessive state charge, reservoir exhaustion edge cases

### 11.5 G5 Devnet Test Specifications

- Devnet activation: Configure `AmsterdamBlock` on 4-validator testnet, verify fork activates at correct block
- Receipt format validation: Verify `ExecutionGasUsed` and `StateGasUsed` fields present post-activation, old receipts decode correctly
- Sync client testing: Verify non-validator nodes can sync through Amsterdam fork
- TRC21 on devnet: Execute TRC21 transactions across all 3 tiers, verify fee calculation matches `max(exec, state) × gasPrice`
- Rollback procedure: Test binary rollback and config rollback on devnet before mainnet

---

## 12. Risks and Unresolved Questions

### 12.1 Risk Register

| Risk | Probability | Impact | Mitigation |
|---|---|---|---|
| Replay test finds precompile usage | Low | Medium | Verify Amsterdam handles those calls correctly |
| Validator fails to upgrade in time | Medium | **Critical** | 2-epoch lead time, multiple reminders, coordinator tracking |
| State root mismatch post-activation | Low | **Critical** | Full replay test before activation, rollback procedure ready |
| Sync clients out of sync post-Amsterdam | High | Low | Not consensus-critical |
| TRC21 fee calculation error | Low | Medium | 21 regression tests, staged activation |
| EIP-2028 override missed in port | Medium | **Critical** | Code review checklist, explicit test |

### 12.2 Unresolved Questions

| Question | Status |
|---|---|
| Historical XDCx/privacy precompile usage on chain 8669409671? | **OPEN — requires replay test** |
| ~~Should TRC21 transactions be subject to state gas, or exempt?~~ | ✅ **RESOLVED** — Approved: no exemption |
| ~~Should special transactions (block signer, XDCx) consume state gas?~~ | ✅ **RESOLVED** — Approved: exempt |
| ~~Should XDCx precompiles charge state gas for trading state access?~~ | ✅ **RESOLVED** — Approved: execution-only |
| Specific Amsterdam activation block number? | **NOT SET — do not select** |
| Can a dedicated testnet be deployed for Amsterdam validation? | **NOT IDENTIFIED** |
| Will other XDC clients implement EIP-8037? | **NOT VERIFIED** |

---

## 13. Dependencies

### 13.1 EIP-8141 Dependency Status

**Implemented in XDPoSChain (8 of 13)** [VERIFIED — direct code inspection]:
- EIP-1559, EIP-2718, EIP-2780, EIP-3529, EIP-3607, EIP-7702, EIP-7825, EIP-7976

**NOT implemented (5 of 13)**:
- **EIP-8037** (mandatory) — this document
- **EIP-7708** (mandatory) — transfer logs
- **EIP-7778** (mandatory) — block gas semantic change
- **EIP-4844** (optional) — blob transactions
- **EIP-7594** (optional) — blob wrapper

### 13.2 Implementation Dependencies

| Dependency | Status |
|---|---|
| `xdc-geth-exact` reference implementation | ✅ Available |
| Isolated development clone | ✅ Created and verified |
| Original repo baseline | ✅ `2d30685b4` clean |
| FOCIL preservation | ✅ 50 changes intact |
| Go 1.25 toolchain | ✅ Available |

---

## 14. Conflicts and Reconciliations

### 14.1 Documented Conflicts

| Conflict | Documents | Resolution |
|---|---|---|
| Overall verdict labels | Doc 3: CONDITIONAL NO-GO; Doc 1: CONDITIONAL GO; Doc 2: APPROVED | Chronological progression: doc 3 → doc 1 (resolves blockers) → doc 2 (recommends approval). This document presents the consolidated state. |
| B1 evidence | Doc 1 asserts "zero Nethermind validators" without showing methodology; Doc 3 listed as unverified | Nethermind doc provides independent verification: `NonValidatorNode: true`, no keystore, cannot sign blocks. **B1 = RESOLVED** [VERIFIED] |
| Precompile probe addresses | Doc 1: `0x88`/`0x89`/`0x90`/`0x68`/`0x99`; Doc 3: `0x29`/`0x2a`/`0x1e`/`0x28` | Doc 1 addresses are genesis contract addresses; Doc 3 addresses are precompile addresses. Both are correct for their respective contexts. |
| B2 status label | Doc 1 exec summary: "RESOLVED"; Doc 1 blocker table: "CONDITIONAL" | Substance is consistent: B2 is conditionally resolved pending replay test execution. |
| B5 disappearance | Doc 3 lists B5; Doc 1 does not | B5 is implicitly moot given B1 resolution (zero Nethermind validators). |
| Estimated chain length | Doc 1: ~1000; Doc 2: ~500-1000 | Minor inconsistency; doc 2's range is more conservative. |
| Effort estimates | 45-73 days range across docs | Use single canonical range: ~65-73 days depending on scope decisions. |

### 14.2 Known Errors in Prior Documents

The architecture document at `/home/bhatg/projects/xdc-v2-experiment-fixed-02/XDPoSChain-eip8141/EIP-8141-ARCHITECTURE.md` incorrectly claims EIP-7702, EIP-7825, EIP-7976 are missing. **All three are VERIFIED implemented** in XDPoSChain baseline. This document does not repeat that error.

---

## 15. Implementation Phases

### 15.1 Gate Structure

```
[Optional: Stage A Baseline Replay] → G1 Design Approval → G2 Implementation Approval
                                              ↓
G7 Fork Activation Approval ← G6 Operator Coordination ← G5 Devnet Testing
                              ↑                           ↑
                         [Stage B Candidate Replay] ← G3 Unit/Regression Testing
                              ↑
                         G4 Historical Replay (validation)
```

**Sequence Clarification**:
- **Stage A Baseline Replay** (optional, pre-G2): Establishes ground truth using current binary. Can run before or during G2 approval if safely feasible. Does NOT require Amsterdam implementation.
- **G1 Design Approval**: Approves this document.
- **G2 Implementation Approval**: Authorizes code changes in isolated clone.
- **Implementation**: EIP-8037 code changes in `eip-8037-amsterdam` branch.
- **G3 Unit/Regression Testing**: All tests pass.
- **Stage B Candidate Replay**: Amsterdam-enabled binary replayed against baseline.
- **G4 Historical Replay (validation)**: Confirms Stage B results match Stage A pre-fork.
- **G5 Devnet Testing**: Amsterdam activated on testnet.
- **G6 Operator Coordination**: Validator upgrade coordination.
- **G7 Fork Activation Approval**: Production fork activation.

**Key Distinction**: Technical implementation completion (G3 + Stage B) is separate from production fork activation (G7). The implementation can be fully tested and validated without touching the running network.

### 15.2 Gate Criteria

| Gate | Name | Key Requirements |
|---|---|---|
| **G1** | Design Approval | This document approved; B2/B3/B4 resolutions accepted; TRC21 fee formula validated |
| **G2** | Implementation Approval | Branch `eip-8037-amsterdam` verified; zero modifications to mainnet code; safety constraints verified; EIP-2028 override preserved; Stage A baseline replay completed (if feasible) |
| **G3** | Unit/Regression Testing | All existing unit tests pass; **21 TRC21 regression tests pass** (9 matrix + 6 edge + 6 integration); new Amsterdam unit tests pass; EIP-2028 override verified (`IntrinsicGas` uses 68 gas for non-zero bytes) |
| **G4** | Historical Replay | Stage A baseline replay (pre-G2 or early G2); Stage B candidate replay (post-G3); zero state root mismatches; all differences explained |
| **G5** | Devnet Testing | Amsterdam activates at configured block on devnet; TRC21 fees verified on devnet; receipt format validated; sync clients tested |
| **G6** | Operator Coordination | All 4 validators notified; upgrade timeline agreed; activation block selected (multiple of 900); rollback plan communicated |
| **G7** | Fork Activation Approval | 100% validator binary readiness confirmed; activation block reached; first Amsterdam block validated; network stable |

### 15.3 Implementation Sequence (G2+)

1. Port `GasCosts`, `GasBudget` from `xdc-geth-exact/core/vm/gascosts.go`
2. Port gas pool: update `core/gaspool.go` with 2D tracking
3. Port state transition: update `core/state_transition.go` with Amsterdam logic
4. Preserve EIP-2028: ensure `IsIstanbul=false` in all `IntrinsicGas` call sites
5. Add receipt fields: append `ExecutionGasUsed`, `StateGasUsed` to `types.Receipt`
6. Configure Amsterdam fork: add `AmsterdamBlock` to `params.ChainConfig`
7. **Wire `IsAmsterdam` into `NewEVM` chain rules switch** in `core/vm/evm.go` — add `case evm.chainRules.IsAmsterdam:` to activate `amsterdamInstructionSet` (currently unused; see `core/vm/jump_table.go:87-90`)

---

## 16. Acceptance Criteria for G1 Design Review

- [ ] Objective and scope clearly defined (§1)
- [ ] EIP-8037 specification accurately summarized with constants and formulas (§2)
- [ ] Reference implementation identified with file paths and line numbers (§3)
- [ ] XDPoSChain integration points mapped to exact files and functions (§4)
- [ ] Two-dimensional gas accounting design complete with all edge cases (§5)
- [ ] TRC21 fee handling design specified with tier compatibility (§6)
- [ ] EIP-2028 compatibility requirement explicitly documented with override locations (§7)
- [ ] Receipt and block gas accounting changes defined (§8)
- [ ] XDCx and privacy precompile considerations addressed (§9)
- [ ] Amsterdam fork activation plan with epoch-boundary constraint (§10)
- [ ] Testing strategy including 21 TRC21 regression tests and two-stage replay (§11)
- [ ] Risks and unresolved questions enumerated (§12)
- [ ] Dependencies identified with implementation status (§13)
- [ ] Conflicts documented and reconciled (§14)
- [ ] Implementation phases with gate criteria defined (§15)

---

## 17. Decisions Requiring User Approval

### 17.1 G1 Design Approval Decisions

| # | Decision | Status | Notes |
|---|---|---|---|
| D1 | Approve this DESIGN.md as the consolidated EIP-8037 specification | ✅ **APPROVED** | G1 Design Approval — 2026-11-24 |
| D2 | Confirm B2 replay strategy (two-stage historical replay) | ✅ **APPROVED** | See §11.1 and §17.4 |
| D3 | Confirm B3 TRC21 fee formula (`gasUsed = max(exec, state)`) | ✅ **APPROVED** | See §6.3 |
| D4 | Confirm B4 fork coordination plan (4-phase, 2-epoch lead) | ✅ **APPROVED** | See §10.4 |

### 17.2 Scope Decisions (Can Defer to G2)

| # | Decision | Status | Notes |
|---|---|---|---|
| D5 | Should TRC21 transactions be subject to state gas, or exempt? | ✅ **APPROVED** | No exemption — TRC21 pays `max(exec, state)`. See §17.5 |
| D6 | Should special transactions consume state gas? | ✅ **APPROVED** | Exempt — bypass GasBudget. See §17.6 |
| D7 | Should XDCx precompiles charge state gas? | ✅ **APPROVED** | Execution-only wrapping. See §17.7 |
| D8 | Specific Amsterdam activation block? | **PENDING** | Do NOT select until G6 |
| D9 | Testnet strategy? | **PENDING** | Required for G5; provisional plan in §17.8 |
| D10 | Cross-client implementation commitment? | **PENDING** | Not consensus-critical for G1-G7 |

### 17.3 Explicit Non-Decisions

- **FOCIL/EIP-7805**: NOT a project objective. The 50 uncommitted FOCIL changes in the original repository are preserved but not part of this work.
- **EIP-8141 implementation**: NOT authorized. This document covers only the EIP-8037 prerequisite.
- **Nethermind implementation**: NOT required (B1 resolved — zero Nethermind validators).

---

### 17.4 B2 — Historical Replay Strategy

**Two-Stage Replay Design:**

| Stage | Name | Timing | Client | Proves | Does NOT Prove |
|---|---|---|---|---|---|
| **Stage A** | Baseline Replay | **Before G2** (if safely feasible) or early G2 | Current binary (`2d30685b4`) | Establishes ground truth: state roots, receipts, gas accounting for all historical blocks | Does NOT test Amsterdam rules |
| **Stage B** | Candidate Replay | After G3 (unit tests pass) | Amsterdam-enabled binary | Amsterdam implementation produces identical historical results pre-fork; correct 2D gas accounting post-fork | Cannot use pre-computed expectations for post-fork blocks (no historical precedent) |

**What Stage A proves:**
- Current chain state is deterministic and reproducible
- Baseline dataset for Stage B comparison
- Identifies any existing consensus quirks or edge cases

**What Stage B proves:**
- Amsterdam implementation does not alter historical state (pre-fork)
- Post-fork gas accounting follows EIP-8037 rules
- No consensus-critical regressions

**Critical Constraint**: Candidate replay cannot use pre-computed expectations for post-Amsterdam blocks because 2D gas accounting has no historical precedent. Stage B must rely on Stage A for pre-fork validation and internal consistency checks for post-fork.

**Safety**: Replay requires running nodes with historical data. This does NOT require restarting or modifying the original running chain (ItWorksinMyLocal). Replay can use a copy of chaindata or a isolated node.

---

### 17.5 D5 — TRC21 State-Gas Treatment

**Proposed Behavior**: TRC21 transactions pay state gas like all transactions. Fee = `max(executionGas, stateGas) × TRC21GasPrice`.

**EIP-8037 Requirement**: The EIP mandates two-dimensional gas accounting for all transactions. There is no exemption mechanism for alternative fee payment systems.

**XDC-Specific Compatibility**: TRC21 is a fee abstraction layer — users pay gas in TRC-20/21 tokens instead of native XDC. The GasBudget change affects how gas is **consumed** during EVM execution, not how it is **paid for**. TRC21 fee calculation must use the same `max(exec, state)` formula as native transactions to maintain consensus.

**Consequences for Existing Transactions**:
- Pre-Amsterdam: TRC21 transactions use scalar gas accounting (unchanged)
- Post-Amsterdam: TRC21 transactions pay based on `max(exec, state)` — may be higher than pre-Amsterdam for state-heavy operations
- All 3 TRC21 tiers (1/2/3) affected equally — the formula change is tier-agnostic

**Remaining Uncertainty**: None. The formula is deterministic and EIP-compliant.

**Recommendation**: **Approve** — TRC21 pays state gas. This is the only EIP-8037-compliant choice.

---

### 17.6 D6 — Special Transaction State-Gas Treatment

**Proposed Behavior**: Special transactions (block signer, XDCx trading/lending) bypass GasBudget entirely. They remain exempt from state gas.

**EIP-8037 Requirement**: The EIP does not address "special transactions" — this is an XDC-specific concept. Special transactions bypass normal EVM execution via `ApplySignTransaction` and `ApplyEmptyTransaction`.

**XDC-Specific Compatibility**: Special transactions are consensus-critical (epoch switches, block signing). They do not execute EVM bytecode and do not consume gas in the traditional sense. Routing them through GasBudget would require redesigning special transaction handling and introduce consensus risk.

**Consequences for Existing Transactions**:
- Zero impact — special transactions continue to produce `GasUsed=0` receipts
- No change to epoch switch logic, block signing, or XDCx trading/lending settlement
- GasPool accounting unaffected (special txs do not call `ChargeGasAmsterdam`)

**Remaining Uncertainty**: None. Special transactions bypass `StateTransition` entirely; no GasBudget interaction.

**Recommendation**: **Approve** — Special transactions remain exempt. Zero consensus risk.

---

### 17.7 D7 — XDCx Precompile State-Gas Treatment

**Proposed Behavior**: XDCx precompiles (RingCT, Bulletproof, price oracles) incur **no state gas charges**. They are wrapped as execution-only: `GasCosts{ExecutionGas: gasCost, StateGas: 0}`.

**EIP-8037 Requirement**: Precompiles that do not create accounts or storage slots should not charge state gas. The reference implementation wraps all precompiles as execution-only.

**XDC-Specific Compatibility**: XDCx precompiles perform computation/verification (RingCT validation, Bulletproof verification, price oracle queries). They do not create new accounts or storage slots. Charging state gas would be incorrect and non-standard.

**Consequences for Existing Transactions**:
- Pre-Amsterdam: Precompiles unchanged
- Post-Amsterdam: Precompiles continue to charge execution-only gas
- Historical transactions using these precompiles (if any) unaffected — they were Byzantium/Istanbul-era only, removed post-XDCv2

**Remaining Uncertainty**: Whether any historical transaction on chain 8669409671 actually called these precompiles. Evidence suggests no (XDCx LevelDB empty, LOG file only open/close entries), but full replay test (B2) will confirm.

**Recommendation**: **Approve** — XDCx precompiles execution-only. Matches reference behavior, correct semantics.

---

### 17.8 G5 — Provisional Testnet Plan

**Provisional Plan** (no resource allocation yet):
- 4 validators, same as mainnet topology
- 1-second block period (vs. 2s mainnet) for faster epoch boundaries
- Same epoch length (900 blocks) — epoch boundary logic must match mainnet
- Run for at least 3 full epochs pre-activation and 3 full epochs post-activation
- Chain ID: TBD (e.g., 8669409672)

**Not Yet Decided**:
- Resource allocation (machines, network)
- Genesis configuration (initial validators, balances)
- Whether to use existing devnet or deploy fresh
- Monitoring and alerting setup

**User Action Required**: Approve provisional plan before G5; allocate resources before implementation.

---

## 18. Minimum Implementation Scope

### 18.1 Mandatory EIP-8037 Functionality

| Component | Description | Rationale |
|---|---|---|
| `GasCosts` struct | Execution + State gas cost pair | Foundation type — all other code depends on this |
| `GasBudget` struct | 2D gas tracking with spillover, LIFO refund, frame forwarding | Core EIP-8037 innovation |
| `GasPool` 2D restructuring | `CheckGasAmsterdam`, `ChargeGasAmsterdam`, `Used()` max | Block-level 2D accounting |
| `state_transition.go` rewrite | `initRuntimeGasBudget`, `settleGas`, `chargeRuntimeGas`, `haltTopFrame` | Transaction-level 2D accounting |
| `IsAmsterdam` fork gate | `AmsterdamBlock` in ChainConfig, `Rules.IsAmsterdam`, NewEVM wiring | Consensus-critical activation |
| EIP-2028 override | `IsIstanbul=false` in all `IntrinsicGas` call sites | **CRITICAL** — prevents consensus fork |
| Receipt extension | `ExecutionGasUsed`, `StateGasUsed` appended | Observability and debugging |
| TRC21 compatibility | `max(exec, state) × TRC21GasPrice` formula | XDC-specific fee system |
| Special tx exemption | Bypass GasBudget for block signer, XDCx trading/lending | Preserve consensus-critical paths |
| XDCx precompile wrapping | Execution-only `GasCosts{ExecutionGas: N, StateGas: 0}` | Correct precompile semantics |

### 18.2 Mandatory XDPoSChain Compatibility Changes

| Change | File(s) | Rationale |
|---|---|---|
| Preserve TRC21 fee logic | `state_transition.go`, `state_processor.go` | XDC-specific fee abstraction |
| Preserve special tx routing | `state_processor.go` | Epoch switches, block signing |
| Preserve XDCx precompiles | `core/vm/contracts.go`, `core/vm/evm.go` | Trading, lending, privacy |
| Preserve EIP-2028 disable | `state_transition.go`, `txpool/validation.go` | XDC uses Frontier calldata pricing |
| Preserve `StaticCall` deviation | `core/vm/evm.go` | `readOnly` only when `IsTIPXDCXCancellationFee` |
| Wire `IsAmsterdam` into NewEVM | `core/vm/evm.go` | Currently unused `amsterdamInstructionSet` |

### 18.3 Optional Features (Deferred)

| Feature | Rationale for Deferral |
|---|---|
| EIP-8141 Frame Transactions | Separate project — requires EIP-8037 first |
| EIP-7708 transfer logs | Separate EIP — not required for EIP-8037 |
| EIP-7778 block gas semantic change | Separate EIP — affects `header.GasUsed` definition |
| P256 signature precompile | EIP-8141 sub-dependency — not needed for EIP-8037 |
| Blob transactions (EIP-4844/7594) | Optional — not required for 2D gas |
| Tracing hook V2 API | Enhanced observability — not consensus-critical |
| Nethermind implementation | Zero Nethermind validators — RPC-only concern |

### 18.4 Critical Consensus-Sensitive Code

| Code | Sensitivity | Failure Mode |
|---|---|---|
| `settleGas` formula | **Critical** | Wrong fee calculation → consensus fork |
| `initRuntimeGasBudget` reservoir split | **Critical** | Wrong gas_left/state split → out-of-gas or over-gas |
| `IsIstanbul=false` override | **Critical** | EIP-2028 activation → historical tx gas mismatch → fork |
| `IsAmsterdam` fork gate timing | **Critical** | Wrong activation block → premature/late fork → split |
| `GasPool.Used()` max formula | **Critical** | Wrong block GasUsed → masternode signature validation failure |
| `Absorb` spillover correction | **High** | Incorrect parent-child gas merge → frame gas leak |
| `Forward` 63/64 + state reservoir | **High** | Wrong child gas allocation → out-of-gas in nested calls |
| `ChargeState` spillover tracking | **High** | Missing spill tracking → incorrect refund |

### 18.5 Required Tests Before Implementation Complete

| Test Category | Count | Criteria |
|---|---|---|
| GasBudget unit tests | ~15 | All methods: Charge, Refund, Forward, Exit, Absorb, Drain |
| GasPool 2D unit tests | ~8 | Check/Charge legacy + Amsterdam, Used() max, snapshot |
| TRC21 regression tests | 21 | 9 matrix + 6 edge + 6 integration (all 3 tiers) |
| Existing test suite | All | Zero regressions |
| EIP-2028 override verification | 1 | IntrinsicGas uses 68 gas/byte |
| Bounds check tests | ~5 | Forward underflow, ChargeState exhaustion |
| Historical replay (Stage B) | 1 | Zero state root mismatches |

---

## Appendix A: Research Documents Consulted

| Document | Location | Date | Key Contribution |
|---|---|---|---|
| eip-8037-xdc-porting-design.md | ~/projects/ItWorksinMyLocal/docs/ | 2026-11-23 | Core porting design, file-by-file analysis |
| eip-8037-critical-design-validation.md | ~/projects/ItWorksinMyLocal/docs/ | 2026-11-23 | Validation, risk identification, EIP-2028 criticality |
| eip-8037-remaining-blockers-resolution.md | ~/projects/ItWorksinMyLocal/docs/ | 2026-11-23 | B1-B5 blocker resolutions, TRC21 design, fork plan |
| eip-8037-implementation-gate-review.md | ~/projects/ItWorksinMyLocal/docs/ | 2026-11-23 | G1-G7 gate structure, safety constraints |
| eip-8037-final-fork-readiness-review.md | ~/projects/ItWorksinMyLocal/docs/ | 2026-11-23 | Fork readiness, consensus safety requirements |
| eip-8141-original-xdc-technical-assessment.md | ~/projects/ItWorksinMyLocal/docs/ | 2026-11-23 | EIP-8141 dependency analysis, effort estimates |
| eip-8141-dependency-portability-validation.md | ~/projects/ItWorksinMyLocal/docs/ | 2026-11-23 | Dependency verification, file existence checks |
| eip-8037-nethermind-validator-compatibility.md | ~/projects/ItWorksinMyLocal/docs/ | 2026-11-23 | B1 resolution, Nethermind investigation |
| eip-8037-isolated-clone-verification.md | ~/projects/ItWorksinMyLocal-clean/docs/ | 2026-11-23 | Clone creation verification, original repo safety |
| eip-8037-final-approval-gate-review.md | ~/projects/ItWorksinMyLocal-clean/docs/ | 2026-11-23 | Pre-clone approval gate review |

---

## Appendix B: Evidence Classification

| Finding | Classification |
|---|---|
| xdc-geth-exact has complete EIP-8037 implementation | **[VERIFIED]** — Direct code inspection |
| XDPoSChain has zero EIP-8037 code | **[VERIFIED]** — Zero references to GasBudget, GasCosts, IsAmsterdam |
| Porting requires type system change | **[VERIFIED]** — uint64 → GasBudget affects every gas touchpoint |
| XDC-specific features require preservation | **[VERIFIED]** — TRC21, special txs, XDCx, BigBalance identified in code |
| 8 of 13 EIP-8141 prerequisites implemented | **[VERIFIED]** — Direct code inspection of each EIP |
| EIP-2028 not implemented in XDPoSChain | **[VERIFIED]** — No isIstanbul parameter in IntrinsicGas |
| Zero Nethermind validators on chain 8669409671 | **[VERIFIED]** — NonValidatorNode: true, no keystore, cannot sign blocks |
| ~1000 blocks current chain height | **[INFERRED]** — From 2.9MB chaindata estimate |
| Core port: 8-12 days; Integration: 5-8 days | **[INFERRED]** — From file line counts and complexity |
| All existing tests will pass post-port | **[NOT VERIFIED]** — Requires actual implementation and testing |

---

**Document Status**: G1 DESIGN APPROVED WITH CONDITIONS ✅  
**Approval Date**: 2026-11-24  
**Approved Decisions**: D5, D6, D7, B2  
**Next Action**: Await explicit G2 Implementation Approval.  
**STOP**: Do not proceed to implementation without explicit G2 authorization.
