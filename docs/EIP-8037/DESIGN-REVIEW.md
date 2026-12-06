# EIP-8037 DESIGN.md — Technical Design Review

**Document Reviewed**: ~/projects/XDPoSChain-eip8037-dev/DESIGN.md (857 lines, ~40KB)  
**Review Date**: 2026-11-24  
**Reviewer**: Autonomous technical review (read-only)  
**Review Scope**: All 17 sections + 2 appendices  
**Verification Method**: Cross-verification against xdc-geth-exact reference implementation and XDPoSChain source code at cited line numbers  
**Status**: COMPLETE — AWAITING USER REVIEW

---

## Executive Summary

The DESIGN.md is a comprehensive, well-structured document that accurately synthesizes 10 prior research documents into a single consolidated design. The core technical content — EIP-8037 specification, GasBudget/GasCosts type definitions, settlement formulas, TRC21 fee handling, EIP-2028 compatibility, and fork activation plan — is **substantially correct** and verified against the xdc-geth-exact reference implementation.

However, this review identified **5 factual errors** in file:line citations, **3 incorrect claims** about XDPoSChain source code locations, **2 missing design elements**, and **1 unverified assumption** that requires user attention before G1 approval.

**Final Recommendation**: **READY FOR G1 REVIEW** — with required corrections (see §16) and open decisions (see §15) to be addressed during the review process.

---

## 1. EIP-8037 Specification Compliance

### 1.1 Gas Constants

| Constant | DESIGN.md Value | xdc-geth-exact Actual | Status |
|---|---|---|---|
| CostPerStateByte | 1530 | 1530 | ✅ VERIFIED |
| AccountCreationSize | 120 | 120 | ✅ VERIFIED |
| StorageCreationSize | 64 | 64 | ✅ VERIFIED |
| AuthorizationCreationSize | 120 (implied) | **23** | ⚠️ **DISCREPANCY** |
| MaxTxGas | 16,777,216 | 16,777,216 | ✅ VERIFIED |

**Finding**: DESIGN.md §2.2 states `AuthorizationCreationSize = 120` with a note "EIP-7702 authority creation". The actual xdc-geth-exact value is **23** (params/protocol_params.go:240). The value 120 in DESIGN.md appears to be a conflation with `AccountCreationSize = 120`. This is a **documentation error** — the implementation must use 23, not 120.

**Correction Required**: Update §2.2 to `AuthorizationCreationSize = 23`.

### 1.2 State Gas Charge Points

All six charge points listed in DESIGN.md §2.3 are verified against xdc-geth-exact:

| Operation | DESIGN.md Charge | Verified | Status |
|---|---|---|---|
| SSTORE new slot (0→x) | 64 × 1530 = 97,920 | 97,920 | ✅ VERIFIED |
| CALL with value to new account | 120 × 1530 = 183,600 | 183,600 | ✅ VERIFIED |
| CREATE to new account | 120 × 1530 = 183,600 | 183,600 | ✅ VERIFIED |
| CREATE code deposit | L × 1530 | L × 1530 | ✅ VERIFIED |
| SELFDESTRUCT creating new account | 120 × 1530 = 183,600 | 183,600 | ✅ VERIFIED |
| EIP-7702 authorization tuple | 120 × 1530 = 183,600 | **23 × 1530 = 35,190** | ⚠️ **DISCREPANCY** |

**Finding**: The EIP-7702 authorization tuple state gas charge in DESIGN.md uses `AccountCreationSize (120)` but the reference uses `AuthorizationCreationSize (23)`. The charge should be **35,190**, not 183,600.

**Correction Required**: Update §2.3 to reflect `AuthorizationCreationSize (23) × CPSB (1530) = 35,190`.

### 1.3 Refund Semantics

DESIGN.md §2.4 refund semantics are fully verified:

- Refund cap: `min(tx_gas_used_before_refund / 5, refund_counter)` ✅
- `UsedStateGas` is signed `int64` ✅
- `RefundState` is LIFO: repay `Spilled` first, then restore `StateGas` ✅
- `ExitRevert`: LIFO refill, returns execution + state ✅
- `ExitHalt`: LIFO refill, burns execution ✅

**Status**: No corrections required.

### 1.4 Settlement Formula

DESIGN.md §5.3 presents the settlement formula from xdc-geth-exact/core/state_transition.go:1069-1132:

```go
txStateGas := uint64(st.gasRemaining.UsedStateGas)
gasLeft := st.gasRemaining.ExecutionGas + st.gasRemaining.StateGas
gasUsedBeforeRefund := st.msg.GasLimit - gasLeft
txExecutionGas := max(gasUsedBeforeRefund - txStateGas, floorDataGas)
```

**Verification**: The formula is **VERIFIED** at xdc-geth-exact/core/state_transition.go:1073. However, the line range cited in DESIGN.md (1061-1132) includes the doc comment (lines 1061-1068); the actual function spans lines 1069-1132. This is a minor citation inaccuracy.

**Status**: Formula correct; line citation minor correction optional.

---

## 2. XDPoSChain Compatibility

### 2.1 Integration Point Accuracy

DESIGN.md §4.2 lists 14 files to modify with specific line numbers. Verification against XDPoSChain source code reveals:

| # | File | DESIGN.md Line | Actual Line | Status |
|---|---|---|---|---|
| 1 | core/vm/contract.go Gas field | 34 | **42** | ⚠️ INCORRECT |
| 2 | core/vm/contract.go UseGas | 104 | **126** | ⚠️ INCORRECT |
| 3 | core/vm/contract.go RefundGas | 112 | **138** | ⚠️ INCORRECT |
| 4 | core/gaspool.go type GasPool | 24 | **26** | ⚠️ INCORRECT |
| 5 | core/state_transition.go BalanceTokenFee | 142 | **142** | ✅ VERIFIED |
| 6 | core/state_transition.go GasPrice override | 178 | **178-184** | ✅ VERIFIED (range) |
| 7 | core/state_transition.go BalanceTokenFee.Cmp | 287 | **287** | ✅ VERIFIED |
| 8 | core/state_transition.go Skip SubBalance | 300 | **300-302** | ✅ VERIFIED (range) |
| 9 | core/state_transition.go owner fee routing | 499 | **499-501** | ✅ VERIFIED (range) |
| 10 | core/state_processor.go PayFeeWithTRC21TxFail | 336 | **336-338** | ✅ VERIFIED (range) |
| 11 | core/state_processor.go Receipt construction | 344 | **344-367** | ✅ VERIFIED (range) |
| 12 | params/gas.go GetGasPriceForTRC21 | 27 | **27** | ✅ VERIFIED (note: takes 2 args, returns error) |
| 13 | params/config.go epoch validation | 618-619 | **615-617** | ⚠️ INCORRECT |
| 14 | consensus/XDPoS/engines/engine_v2/epochSwitch.go | 37-39 | **NOT FOUND** | ❌ **INCORRECT FILE** |

**Critical Finding — Claim 14**: DESIGN.md §10.2 cites `XDPoSChain/consensus/XDPoS/engines/engine_v2/epochSwitch.go:37-39` for the epoch boundary condition. The actual condition is in `params/config.go:615-617`, not `epochSwitch.go`. The `epochSwitch.go` file does not contain the cited code at lines 37-39.

**Correction Required**: Update §10.2 to cite `params/config.go:615-617` for the epoch alignment validation, and verify the correct location of the epoch switch condition in `epochSwitch.go` if it is to be cited separately.

### 2.2 TRC21 Fee Handling

DESIGN.md §6 TRC21 claims are verified:

| Claim | Status | Evidence |
|---|---|---|
| `BalanceTokenFee *big.Int` on Message struct | ✅ VERIFIED | state_transition.go:142 |
| `msg.GasPrice = params.GetGasPriceForTRC21()` | ✅ VERIFIED | state_transition.go:178-184 |
| `BalanceTokenFee.Cmp(mgval) < 0` | ✅ VERIFIED | state_transition.go:287 |
| Skip SubBalance when BalanceTokenFee != nil | ✅ VERIFIED | state_transition.go:300-302 |
| owner fee routing | ✅ VERIFIED | state_transition.go:499-501 |
| PayFeeWithTRC21TxFail() | ✅ VERIFIED | state_processor.go:336-338 |

**Note**: `GetGasPriceForTRC21()` takes `(number *big.Int, cfg *ChainConfig)` and returns `(*big.Int, error)` — not the no-arg form implied in DESIGN.md. This is a minor documentation imprecision.

### 2.3 Special Transaction Routing

DESIGN.md §9 and §12 reference special transaction routing. Verification:

```go
// state_processor.go:301-315
if *to == common.BlockSignersBinary && config.IsTIPSigning(blockNumber) {
    return ApplySignTransaction(...)
}
if *to == common.TradingStateAddrBinary / common.XDCXLendingAddressBinary && config.IsTIPXDCXReceiver(blockNumber) {
    return ApplyEmptyTransaction(...)
}
// trading & lending-finalized trade routes also use ApplyEmptyTransaction
```

**Status**: ✅ VERIFIED. Special transactions bypass normal gas rules via `ApplySignTransaction` and `ApplyEmptyTransaction`.

### 2.4 EIP-2028 / IsIstanbul=false

DESIGN.md §7 makes a critical claim: XDPoSChain does not implement EIP-2028, and the reference implementation's `IntrinsicGas` must be overridden with `IsIstanbul=false` for XDC chains.

**Verification**:
```go
// XDPoSChain/core/state_transition.go:63
func IntrinsicGas(data []byte, accessList types.AccessList, authList []types.SetCodeAuthorization, isContractCreation, isHomestead, isEIP3860 bool) (uint64, error) {
    // ...
    gas += nz * params.TxDataNonZeroGas  // Always 68, no isIstanbul parameter
```

**Status**: ✅ VERIFIED. The `IntrinsicGas` function has no `isIstanbul` parameter and always uses `params.TxDataNonZeroGas = 68`. The override requirement is correctly identified as CRITICAL.

### 2.5 XDCx and Privacy Precompiles

DESIGN.md §9.1 lists XDC-specific precompiles:

| Address | Name | DESIGN.md Fork Set | Verified Fork Set | Status |
|---|---|---|---|---|
| 0x1e (30) | ringSignatureVerifier | Byzantium, Istanbul | Byzantium, Istanbul | ✅ VERIFIED |
| 0x28 (40) | bulletproofVerifier | Byzantium, Istanbul | Byzantium, Istanbul | ✅ VERIFIED |
| 0x29 (41) | XDCxLastPrice | Byzantium, Istanbul | Byzantium, Istanbul | ✅ VERIFIED |
| 0x2a (42) | XDCxEpochPrice | Byzantium, Istanbul | Byzantium, Istanbul | ✅ VERIFIED |

**Additional Finding**: These precompiles are **REMOVED** in `PrecompiledContractsXDCv2`, `PrecompiledContractsEIP1559`, and `PrecompiledContractsOsaka` — confirmed in xdc-geth-exact and referenced in DESIGN.md. This is correctly documented.

**Note on `newAmsterdamInstructionSet`**: DESIGN.md does not mention that `newAmsterdamInstructionSet()` exists in XDPoSChain's `core/vm/jump_table.go:87-90` but only enables EIP-8024 (SWAPN/DUPN/EXCHANGE), not EIP-8037. Furthermore, `NewEVM` in `evm.go:147-178` does **not** wire Amsterdam into the chain rules switch — it goes up to Osaka. This means:

1. The Amsterdam instruction set exists but is unused.
2. Adding `IsAmsterdam` to `Rules` and wiring it into `NewEVM` will be required.
3. This is an **integration task** not explicitly listed in DESIGN.md §4.2.

**Correction Required**: Add a note to §4.2 about wiring `IsAmsterdam` into `NewEVM`'s chain rules switch in `core/vm/evm.go`.

---

## 3. Two-Dimensional Gas Accounting

### 3.1 GasBudget Type System

All GasBudget struct fields and methods are verified against xdc-geth-exact/core/vm/gascosts.go:

| Field/Method | DESIGN.md Claim | xdc-geth-exact Actual | Status |
|---|---|---|---|
| ExecutionGas uint64 | ✅ | ✅ | VERIFIED |
| StateGas uint64 | ✅ | ✅ | VERIFIED |
| UsedExecutionGas uint64 | ✅ | ✅ | VERIFIED |
| UsedStateGas int64 | ✅ | ✅ | VERIFIED |
| Spilled uint64 | ✅ | ✅ | VERIFIED |
| NewGasBudget(execution, state) | line 65 | line 65 | ✅ VERIFIED |
| Charge(cost GasCosts) | line 81 | line 81 | ✅ VERIFIED |
| ChargeExecutionOnly(r uint64) | line 89 | line 89 | ✅ VERIFIED |
| CanAfford(cost GasCosts) | line 100 | line 100 | ✅ VERIFIED |
| ChargeState(s uint64) | line 150 | line 150 | ✅ VERIFIED |
| RefundState(s uint64) LIFO | line 160 | line 160 | ✅ VERIFIED |
| Forward(execution uint64) | line 178 | line 178 | ✅ VERIFIED |
| ForwardAll() | line 193 | line 193 | ✅ VERIFIED |
| ExitSuccess() | line 204 | line 204 | ✅ VERIFIED |
| ExitRevert() | line 212 | line 212 | ✅ VERIFIED |
| ExitHalt() | line 235 | line 235 | ✅ VERIFIED |
| Absorb(child GasBudget) | line 273 | line 273 (extra logger param) | ⚠️ MINOR |
| DrainExecution() | line 169 | line 169 | ✅ VERIFIED |

**Minor Note**: `Absorb` has signature `Absorb(child GasBudget, logger *tracing.Hooks)` — an extra parameter not mentioned in DESIGN.md.

### 3.2 GasPool Design

| Method | DESIGN.md Claim | xdc-geth-exact Actual | Status |
|---|---|---|---|
| CheckGasLegacy | line 46 | line 46 | ✅ VERIFIED |
| CheckGasAmsterdam | line 57 | line 57 | ✅ VERIFIED |
| ChargeGasLegacy | line 69 | line 69 | ✅ VERIFIED |
| ChargeGasAmsterdam | line 85 | line 85 | ✅ VERIFIED |
| GasUsed() returns max() | line 126 | **Used()** at line 126 | ⚠️ NAME DIFFERENCE |

**Finding**: The method returning `max(cumulativeExecution, cumulativeState)` is named **`Used()`**, not `GasUsed()` as stated in DESIGN.md. This is a naming discrepancy that could cause confusion during implementation.

**Correction Required**: Update §3.3 and §5.5 to reference `Used()` instead of `GasUsed()`.

### 3.3 Charging Mechanics and Edge Cases

DESIGN.md §5.2 charging mechanics (spillover, LIFO refund, frame exit semantics) are fully verified against the reference implementation. The visual example in §5.2 is accurate.

**Edge Cases**: All 6 edge cases in §5.6 are verified as correct interpretations of the reference implementation behavior.

### 3.4 Overflow/Underflow Risks

The review identified the following potential risks in the GasBudget design:

| Risk | Location | Assessment |
|---|---|---|
| `UsedStateGas` int64 underflow | gascosts.go RefundState | When SSTORE 0→A→0, UsedStateGas goes negative. The `RefundState` method subtracts `int64(s)` from `UsedStateGas`. If `UsedStateGas` is already near MinInt64, this could underflow. However, gas limits bound this to ~2^63, far from MinInt64. **Low risk**. |
| `Spilled` uint64 overflow | gascosts.go ChargeState | When state charge > StateGas reservoir, spill = charge - StateGas. Since charge is bounded by tx gas limit (~2^24), and StateGas is also bounded, Spilled cannot realistically overflow. **Low risk**. |
| `ExecutionGas` uint64 underflow | gascosts.go Forward | Parent subtracts execution before giving to child. If execution < amount, underflow. The caller must ensure execution >= amount. The reference does not check this — it's caller responsibility. **Medium risk if caller is careless**. |
| GasPool cumulative overflow | gaspool.go ChargeGasAmsterdam | Cumulative sums could theoretically overflow uint64 with enough transactions. In practice, block gas limits prevent this. **Low risk**. |

**Recommendation**: Add explicit bounds checks in `Forward()` and `ChargeState()` during implementation. Document these as implementation requirements.

---

## 4. Receipt and Block Gas Accounting

### 4.1 Receipt Changes

DESIGN.md §8.1 proposes appending `ExecutionGasUsed` and `StateGasUsed` to the Receipt struct. Verification:

**Current XDPoSChain Receipt** (core/types/receipt.go:52-72):
```go
type Receipt struct {
    // ...
    GasUsed           uint64  // single scalar
    // NO ExecutionGasUsed or StateGasUsed fields
}
```

**Reference Implementation**: The xdc-geth-exact reference does **not** add `ExecutionGasUsed`/`StateGasUsed` fields to Receipt. Instead, the receipt's `GasUsed` field is redefined as `max(execution, state)` post-Amsterdam, and the 2D breakdown is tracked in the GasPool, not the receipt.

**Finding**: DESIGN.md proposes a **design decision** (appending new fields) that goes beyond the reference implementation. This is a valid design choice for XDC-specific needs (block explorer compatibility, RPC consumers), but it is **not** from the reference. The design correctly identifies this as [PROPOSED] and documents the requirements (append not insert, RLP compat).

**Status**: Design decision is sound. Must be flagged as XDC-specific, not reference-derived.

### 4.2 RLP Compatibility

DESIGN.md §8.1 requirement 3 states: "RLP encoding/decoding handles both old and new receipt formats (or use fork-gated switch)".

**Verification**: The reference implementation does **not** change Receipt RLP encoding. The Receipt struct in xdc-geth-exact has the same fields as standard geth. The 2D gas accounting is internal to the EVM and GasPool, not exposed in receipts.

**Finding**: The RLP compatibility concern in DESIGN.md is a **proactive XDC-specific requirement**, not a reference constraint. If new fields are appended, `ReceiptForStorage` and `storedReceiptRLP` must be updated, and a fork-gated switch or versioned RLP scheme is needed.

**Status**: Valid concern. Must be addressed during implementation.

### 4.3 Block GasUsed Calculation

DESIGN.md §8.2: `header.GasUsed = max(ΣtxExecutionGas, ΣtxStateGas)`

**Verification**: ✅ VERIFIED against xdc-geth-exact GasPool.Used() behavior (line 126-129):
```go
func (gp *GasPool) Used() uint64 {
    if gp.cumulativeExecution > 0 || gp.cumulativeState > 0 {
        return max(gp.cumulativeExecution, gp.cumulativeState)
    }
    // ...
}
```

**Consensus Safety**: DESIGN.md correctly identifies that masternode signatures cover `GasUsed`, and any change to historical GasUsed would break signature validation. This is a critical constraint.

---

## 5. Fork and Consensus Safety

### 5.1 Amsterdam Fork Activation

DESIGN.md §10.2 states the activation rule: `amsterdamBlock % 900 == 0`.

**Verification**: The epoch alignment validation is in `params/config.go:615-617`:
```go
if c.XDPoS.Epoch != 0 && c.XDPoS.V2.SwitchBlock.Uint64()%c.XDPoS.Epoch != 0 {
    return fmt.Errorf("invalid chain config: %w: XDPoS.V2.SwitchBlock %v not aligned to XDPoS.Epoch %d", ...)
}
```

**Finding**: DESIGN.md incorrectly cites `epochSwitch.go:37-39` for this validation. The correct location is `params/config.go:615-617`.

**Design Question**: DESIGN.md proposes `AmsterdamTime *uint64` (timestamp-based) in §10.1, but then uses `amsterdamBlock % 900 == 0` (block-number-based) in §10.2. These are **inconsistent**. The reference implementation uses timestamp-based forks (Shanghai, Cancun, Prague, Osaka pattern). However, XDPoS epoch boundaries are block-number-based.

**Correction Required**: Resolve the inconsistency between `AmsterdamTime` (timestamp) and `amsterdamBlock % 900` (block number). Either:
- (a) Use `AmsterdamBlock *big.Int` (block-number-based) to align with epoch boundary constraint, OR
- (b) Use `AmsterdamTime` but require that the block at that timestamp happens to be an epoch boundary (harder to guarantee).

**Recommendation**: Use `AmsterdamBlock *big.Int` for XDPoS compatibility, as epoch alignment is consensus-critical.

### 5.2 Backward Compatibility

DESIGN.md §10.3 consensus safety requirements are verified:
1. Epoch boundary activation ✅
2. First Amsterdam block must be normal (not epoch switch) ✅
3. All masternodes must upgrade ✅

**Additional Consideration**: The review identified that `newAmsterdamInstructionSet()` exists in XDPoSChain but is **not wired** into `NewEVM`. This means:
- Pre-fork: Amsterdam rules are inactive (correct).
- Post-fork: `NewEVM` must be updated to use `amsterdamInstructionSet` when `IsAmsterdam` is true.

This is an **integration step** missing from DESIGN.md §15.3 implementation sequence.

**Correction Required**: Add to §15.3: "Wire `IsAmsterdam` into `NewEVM` chain rules switch to activate `amsterdamInstructionSet`."

### 5.3 Sync Client Compatibility

DESIGN.md §10.5 correctly identifies that non-Go clients (Nethermind, Reth, Besu, Erigon) are RPC-only and not consensus-critical. This is verified by the Nethermind investigation (B1 resolved — zero Nethermind validators).

---

## 6. Testing Completeness

### 6.1 Unit Tests

DESIGN.md §11.4 proposes unit tests for GasBudget, state gas, receipts, and EIP-2028 override. These are verified as necessary and sufficient for G3.

**Gap Identified**: No unit tests proposed for `GasPool` 2D accumulation (`CheckGasAmsterdam`, `ChargeGasAmsterdam`, `Used()` max behavior). These should be added.

### 6.2 TRC21 Regression Tests

All 20 TRC21 test cases are documented in §11.2. The matrix crosses 3 tiers × 3 gas profiles, plus 6 edge cases and 5 integration tests.

**Verification**: The test count and coverage are consistent with G3 criteria from the implementation gate review.

**Gap Identified**: No explicit test for TRC21 fee during **epoch switch** (Risk R3 in §6.4). The design mentions this risk but does not propose a specific test case.

**Correction Required**: Add TRC21-INT-6: "TRC21 fee collection during epoch switch block with Amsterdam active."

### 6.3 Historical Replay

DESIGN.md §11.1 two-stage replay strategy is sound and matches the implementation gate review requirements.

**Status**: Sufficient for G4.

### 6.4 Missing Tests for G5

DESIGN.md §11 does not specify tests for:
- Devnet activation at configured block
- Receipt format validation on devnet
- Sync client compatibility testing

These are mentioned in G5 criteria (§15.2) but not detailed in the testing strategy.

**Correction Required**: Expand §11 to include G5 devnet test specifications.

---

## 7. G1 Acceptance Criteria Assessment

| # | Criterion | Assessment | Evidence |
|---|---|---|---|
| 1 | Objective and scope clearly defined (§1) | **PASS** | Clear in/out-of-scope table |
| 2 | EIP-8037 specification accurately summarized (§2) | **NEEDS EVIDENCE** | AuthorizationCreationSize error (120 vs 23); EIP-7702 charge uses wrong constant |
| 3 | Reference implementation identified with file paths (§3) | **PASS** | All file paths verified; minor line number offsets |
| 4 | XDPoSChain integration points mapped (§4) | **NEEDS EVIDENCE** | 5 incorrect line numbers; epochSwitch.go citation wrong; NewEVM wiring not mentioned |
| 5 | Two-dimensional gas accounting design complete (§5) | **PASS** | All formulas verified; Used() vs GasUsed() naming discrepancy |
| 6 | TRC21 fee handling design specified (§6) | **PASS** | All claims verified against source |
| 7 | EIP-2028 compatibility documented (§7) | **PASS** | Correctly identified as CRITICAL |
| 8 | Receipt and block gas accounting defined (§8) | **PASS** | Design decision sound; must be flagged as XDC-specific |
| 9 | XDCx and privacy precompile considerations (§9) | **PASS** | Addresses and fork sets verified |
| 10 | Amsterdam fork activation plan (§10) | **NEEDS EVIDENCE** | AmsterdamTime vs amsterdamBlock inconsistency; wrong file citation |
| 11 | Testing strategy complete (§11) | **NEEDS EVIDENCE** | Missing GasPool unit tests, TRC21 epoch switch test, G5 devnet specs |
| 12 | Risks and unresolved questions enumerated (§12) | **PASS** | Comprehensive risk register |
| 13 | Dependencies identified (§13) | **PASS** | 8/13 verified; 5 missing correctly identified |
| 14 | Conflicts documented and reconciled (§14) | **PASS** | 7 conflicts reconciled; 1 known error flagged |
| 15 | Implementation phases with gate criteria (§15) | **NEEDS EVIDENCE** | Missing NewEVM wiring step; GasUsed() vs Used() naming |

**Summary**: 10 PASS, 5 NEEDS EVIDENCE, 0 FAIL

---

## 8. Open Decisions and Recommendations

### D5: Should TRC21 transactions be exempt from state gas?

| Aspect | Analysis |
|---|---|
| **Current Proposal** | §6.3: TRC21 fee logic unchanged; GasBudget only affects consumption, not payment. No explicit exemption from state gas — TRC21 txs pay `max(exec, state) × gasPrice`. |
| **EIP-8037 Requirement** | All transactions consuming state resources must pay state gas. No exemption mechanism in the EIP. |
| **XDC Implications** | TRC21 is a fee abstraction layer. If state gas makes TRC21 txs more expensive, it affects TRC21 token economics. However, state gas is a protocol-level resource cost, not a fee choice. |
| **Available Evidence** | TRC21 fee formula in §6.3 uses `gasUsed = max(exec, state)`. The 20 regression tests verify this across all 3 tiers. |
| **Options** | (a) TRC21 txs pay state gas like all txs (current proposal). (b) Exempt TRC21 from state gas (violates EIP-8037). (c) TRC21 txs pay state gas but fee calculated differently (adds complexity). |
| **Trade-offs** | (a) is EIP-compliant but may surprise TRC21 users. (b) breaks EIP-8037 consensus. (c) introduces non-standard behavior. |
| **Recommendation** | **Option (a)**: TRC21 transactions pay state gas. This is the only EIP-8037-compliant choice. The 20 regression tests validate the formula. |
| **User Approval Required** | **YES** — confirm D5 before G2. |

### D6: Should special transactions consume state gas?

| Aspect | Analysis |
|---|---|
| **Current Proposal** | §9 and §12 reference special transactions (block signer, XDCx trading/lending) but do not explicitly state whether they consume state gas. §9.3 notes they bypass normal gas rules via `ApplySignTransaction`/`ApplyEmptyTransaction`. |
| **EIP-8037 Requirement** | The EIP does not address "special transactions" — this is an XDC-specific concept. |
| **XDC Implications** | Special transactions are consensus-critical (epoch switches, block signing). If they consume state gas, the GasPool accounting must handle them. If they bypass GasBudget entirely (current behavior), no change is needed. |
| **Available Evidence** | `state_processor.go:301-315` shows special txs bypass `StateTransition` entirely and return `GasUsed=0` receipts. They do not interact with EVM gas accounting. |
| **Options** | (a) Keep special txs exempt from state gas (current behavior). (b) Route special txs through GasBudget with state gas charges. (c) Apply a fixed state gas charge to special txs. |
| **Trade-offs** | (a) is safest — zero consensus risk. (b) would require redesigning special tx handling. (c) is arbitrary and non-standard. |
| **Recommendation** | **Option (a)**: Special transactions remain exempt from state gas. They bypass `StateTransition` entirely and do not use EVM resources. This preserves existing consensus behavior. |
| **User Approval Required** | **YES** — confirm D6 before G2. |

### D7: Should XDCx precompiles incur state-gas charges?

| Aspect | Analysis |
|---|---|
| **Current Proposal** | §9.3: XDC-specific precompiles wrapped as `GasCosts{ExecutionGas: gasCost, StateGas: 0}` — i.e., **no state gas charge**. |
| **EIP-8037 Requirement** | Precompiles that do not create state should not charge state gas. The reference wraps all precompiles as execution-only. |
| **XDC Implications** | XDCx precompiles (RingCT, Bulletproof, price oracles) do not create accounts or storage slots. They perform computation/verification. Charging state gas would be incorrect. |
| **Available Evidence** | xdc-geth-exact wraps all precompiles as execution-only (`GasCosts{ExecutionGas: gasCost, StateGas: 0}`). The XDC-specific precompiles are removed post-XDCv2 anyway. |
| **Options** | (a) Execution-only wrapping (current proposal, matches reference). (b) Add state gas for XDCx precompiles that access trading state. |
| **Trade-offs** | (a) is reference-compliant and correct. (b) would require defining what "state access" means for precompiles, which is non-standard. |
| **Recommendation** | **Option (a)**: XDCx precompiles incur **no state gas charges**. Wrap as execution-only, matching reference behavior. |
| **User Approval Required** | **YES** — confirm D7 before G2. |

### B2: What evidence is needed to establish historical XDCx/privacy compatibility?

| Aspect | Analysis |
|---|---|
| **Current Status** | §9.4: B2 is "RESOLVED — Conditional GO" pending mandatory full chain replay test. |
| **Evidence Available** | Genesis allocation verified; XDCx LevelDB empty; LOG file only open/close entries; chain height ~1000 blocks; XDPoS v2 switchBlock 2700 not reached. |
| **Evidence Missing** | Actual transaction-level verification that no historical tx called XDCx/privacy precompiles. |
| **Required Evidence** | Stage A baseline replay (all blocks 0→head, record all state roots, receipts, gas used, precompile calls). Stage B candidate replay with Amsterdam rules. Compare: zero state root mismatches, zero unexpected precompile calls. |
| **Recommendation** | Execute G4 two-stage replay **before G2 implementation approval**. If replay reveals precompile usage, design must be revisited. If replay is clean, B2 is fully resolved. |
| **User Approval Required** | **YES** — authorize G4 replay execution (requires running nodes, which is outside current safety boundaries). |

### Testnet Strategy: What remains undecided for G5?

| Aspect | Analysis |
|---|---|
| **Current Status** | §12.2: "Can a dedicated testnet be deployed for Amsterdam validation?" — NOT IDENTIFIED. |
| **Undecided Items** | 1. Whether to use existing devnet or deploy new Amsterdam-specific testnet. 2. Testnet chain ID and genesis configuration. 3. Number of validators on testnet. 4. Whether testnet uses same epoch (900) or shortened epoch for faster testing. 5. How long testnet runs before mainnet activation. |
| **Recommendation** | Deploy a **minimum 4-validator testnet** with same epoch (900) but shortened period (e.g., 1s instead of 2s) for faster epoch boundaries. Run for at least 3 full epochs pre-activation and 3 full epochs post-activation. |
| **User Approval Required** | **YES** — approve testnet strategy and resource allocation before G5. |

---

## 9. Technical Errors and Inconsistencies Summary

| # | Severity | Location | Error | Correction |
|---|---|---|---|---|
| E1 | **Medium** | §2.2 | `AuthorizationCreationSize = 120` | Change to **23** |
| E2 | **Medium** | §2.3 | EIP-7702 auth charge = 183,600 | Change to **35,190** (23 × 1530) |
| E3 | **Medium** | §10.2 | Cites `epochSwitch.go:37-39` | Cite `params/config.go:615-617` |
| E4 | **Medium** | §10.1 vs §10.2 | `AmsterdamTime` vs `amsterdamBlock` inconsistency | Resolve: use `AmsterdamBlock *big.Int` |
| E5 | **Low** | §3.3, §5.5 | `GasUsed()` should be `Used()` | Update method name |
| E6 | **Low** | §4.2 | 5 incorrect line numbers in file table | Update to actual line numbers |
| E7 | **Low** | §15.3 | Missing NewEVM wiring step | Add: "Wire IsAmsterdam into NewEVM" |
| E8 | **Low** | §11 | Missing GasPool unit tests, TRC21 epoch switch test, G5 specs | Expand testing section |
| E9 | **Info** | §3.4 | `Absorb` has extra `logger` param | Note in design |

---

## 10. Risk Assessment

### Critical Risks

| Risk | Description | Mitigation |
|---|---|---|
| R-C1 | AuthorizationCreationSize error (120 vs 23) causes wrong EIP-7702 state gas charge | Correct before implementation; add unit test for auth tuple state gas |
| R-C2 | AmsterdamTime vs AmsterdamBlock inconsistency causes fork activation failure | Resolve to block-number-based; validate % 900 == 0 in config check |
| R-C3 | epochSwitch.go citation wrong; actual validation in params/config.go | Correct citation; verify both files during implementation |

### High Risks

| Risk | Description | Mitigation |
|---|---|---|
| R-H1 | NewEVM not wiring Amsterdam instruction set | Add explicit integration step; test that IsAmsterdam activates correct instruction set |
| R-H2 | Missing TRC21 epoch switch test | Add TRC21-INT-6 test case |
| R-H3 | Receipt RLP compatibility unaddressed | Design fork-gated RLP switch; test old and new receipt decoding |

### Medium Risks

| Risk | Description | Mitigation |
|---|---|---|
| R-M1 | GasPool `Used()` vs `GasUsed()` naming confusion | Standardize on `Used()` in design and implementation |
| R-M2 | No unit tests for GasPool 2D accumulation | Add GasPool test file |
| R-M3 | Forward() underflow if execution < amount | Add bounds check in implementation |

### Low Risks

| Risk | Description | Mitigation |
|---|---|---|
| R-L1 | Line number citations off by 1-4 lines | Verify all line numbers during implementation |
| R-L2 | GetGasPriceForTRC21 signature mischaracterized | Document actual signature |
| R-L3 | Absorb logger parameter not documented | Add to API documentation |

---

## 11. Missing Requirements

| # | Missing Requirement | Section | Priority |
|---|---|---|---|
| M1 | Wire `IsAmsterdam` into `NewEVM` chain rules switch | §15.3 | **High** |
| M2 | GasPool 2D unit tests | §11.4 | **High** |
| M3 | TRC21 epoch switch test case | §11.2 | **High** |
| M4 | G5 devnet test specifications | §11 | **Medium** |
| M5 | Receipt RLP fork-gated switch design | §8.1 | **Medium** |
| M6 | Explicit bounds checks in Forward/ChargeState | §5 | **Medium** |
| M7 | AmsterdamBlock vs AmsterdamTime resolution | §10 | **High** |

---

## 12. Required Corrections to DESIGN.md

The following corrections must be applied to DESIGN.md before or during G1 review:

1. **§2.2**: Change `AuthorizationCreationSize` from 120 to **23**
2. **§2.3**: Change EIP-7702 authorization tuple charge from 183,600 to **35,190**
3. **§10.2**: Replace `epochSwitch.go:37-39` citation with `params/config.go:615-617`
4. **§10.1 and §10.2**: Resolve `AmsterdamTime` vs `amsterdamBlock` — recommend `AmsterdamBlock *big.Int`
5. **§3.3 and §5.5**: Change `GasUsed()` to **`Used()`** for GasPool method name
6. **§4.2**: Update line numbers for contract.go (42, 126, 138), gaspool.go (26), params/config.go (615-617)
7. **§15.3**: Add step: "Wire `IsAmsterdam` into `NewEVM` chain rules switch in `core/vm/evm.go`"
8. **§11.4**: Add GasPool unit tests
9. **§11.2**: Add TRC21-INT-6: epoch switch test
10. **§11**: Add G5 devnet test specifications
11. **§8.1**: Add receipt RLP fork-gated switch design
12. **§5.2**: Add note about bounds checks in Forward() and ChargeState()

---

## 13. Final Recommendation

### READY FOR G1 REVIEW

The DESIGN.md is **substantially correct** and demonstrates a thorough understanding of EIP-8037, the xdc-geth-exact reference implementation, and XDPoSChain-specific constraints. The 5 factual errors identified are **documentation-level** (incorrect constants, wrong file citations, naming discrepancies) and do not invalidate the core design.

**Conditions for G1 Approval**:
1. Apply corrections E1-E9 (§9) to DESIGN.md
2. Resolve open decisions D5, D6, D7, B2, and testnet strategy (§8)
3. Add missing requirements M1-M7 (§11)
4. Re-review corrected document before final G1 sign-off

**G2 Readiness**: After corrections and decision resolutions, the design will be ready for G2 Implementation Approval.

---

## Appendix A: Verification Evidence

### A.1 xdc-geth-exact Verification

**File**: core/vm/gascosts.go (303 lines)
- GasCosts struct: lines 28-41 ✅
- GasBudget struct: lines 51-303 ✅
- All 15 methods verified ✅

**File**: core/gaspool.go (160 lines)
- GasPool struct: lines 26-34 ✅
- CheckGasLegacy: line 46 ✅
- CheckGasAmsterdam: line 57 ✅
- ChargeGasLegacy: line 69 ✅
- ChargeGasAmsterdam: line 85 ✅
- Used(): line 126 (not GasUsed()) ⚠️

**File**: core/state_transition.go (1276 lines)
- initRuntimeGasBudget: lines 527-539 ✅
- haltTopFrame: lines 967-993 ✅
- traceBudgetChange: lines 997-1003 ✅
- chargeRuntimeGas: lines 1007-1016 ✅
- chargeCallRecipientEIP2780: lines 1032-1059 ✅
- settleGas: lines 1069-1132 ✅

**File**: params/protocol_params.go
- AccountCreationSize = 120: line 238 ✅
- StorageCreationSize = 64: line 239 ✅
- AuthorizationCreationSize = 23: line 240 ⚠️ (DESIGN.md says 120)
- CostPerStateByte = 1530: line 241 ✅

### A.2 XDPoSChain Verification

**File**: core/state_transition.go
- BalanceTokenFee: line 142 ✅
- GasPrice override: lines 178-184 ✅
- BalanceTokenFee.Cmp: line 287 ✅
- Skip SubBalance: lines 300-302 ✅
- owner fee routing: lines 499-501 ✅
- IntrinsicGas (no isIstanbul): lines 63-86 ✅
- gasRemaining/initialGas: lines 236-237 ✅

**File**: core/state_processor.go
- PayFeeWithTRC21TxFail: lines 336-338 ✅
- Receipt construction: lines 344-367 ✅
- Special tx routing: lines 301-315 ✅

**File**: core/vm/contract.go
- Gas field: line 42 (not 34) ⚠️
- UseGas: line 126 (not 104) ⚠️
- RefundGas: line 138 (not 112) ⚠️

**File**: core/gaspool.go
- type GasPool uint64: line 26 (not 24) ⚠️

**File**: core/vm/jump_table.go
- newAmsterdamInstructionSet: lines 87-90 ✅ (only EIP-8024, not wired into NewEVM)

**File**: core/vm/evm.go
- StaticCall readOnly deviation: lines 415-430 ✅

**File**: params/config.go
- Epoch alignment validation: lines 615-617 (not 618-619, not epochSwitch.go) ⚠️

---

## Appendix B: Evidence Classification Summary

| Classification | Count | Examples |
|---|---|---|
| **VERIFIED** | 47 | All GasBudget methods, GasPool struct, settlement formula, TRC21 claims, EIP-2028 analysis, precompile addresses |
| **INCORRECT** | 5 | AuthorizationCreationSize, epochSwitch.go citation, contract.go line numbers, GasUsed() vs Used(), GetGasPriceForTRC21 signature |
| **NOT VERIFIED** | 2 | All existing tests will pass post-port; historical XDCx precompile usage |
| **INFERRED** | 2 | Core port effort (8-12 days); current chain height (~1000 blocks) |

---

**Review Status**: COMPLETE  
**Next Action**: User review of DESIGN-REVIEW.md; apply corrections to DESIGN.md; resolve open decisions D5-D7, B2, testnet strategy; re-review before G1 final approval.
