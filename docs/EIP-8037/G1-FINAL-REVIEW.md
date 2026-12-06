# G1 Final Review — EIP-8037 Amsterdam Fork Design

**Date**: 2026-11-24  
**Repository**: ~/projects/XDPoSChain-eip8037-dev  
**Branch**: eip-8037-amsterdam  
**HEAD**: 2d30685b405b049ad2d3a7d362d4f311f6525554  
**Documents Reviewed**: DESIGN.md (1058 lines), DESIGN-REVIEW.md (640 lines), NEXT-STEPS.md (209 lines), G1-READINESS.md (263 lines)  
**Review Method**: Evidence-based cross-verification against source code and prior research  
**Review Scope**: All 8 review objectives specified by user

---

## Executive Summary

This review verifies the corrected DESIGN.md against all 12 corrections (C1-C12), cross-checks provisionally agreed decisions (D5-D7), assesses consensus safety, evaluates compatibility, identifies outstanding risks, and delivers a final G1 recommendation.

**Overall Assessment**: The design is **technically sound** and **ready for G1 approval** with minor conditions. All 12 corrections have been verified as applied. Decisions D5-D7 are documented with full analysis. No consensus-critical assumptions are presented as confirmed facts. The gas accounting model, transaction processing, receipts, refunds, TRC21 compatibility, XDCx precompiles, and special transaction exemptions are correctly specified. Fork activation and backward compatibility considerations are adequate. Baseline replay requirements are clear with identified missing evidence.

**Minor Issues Identified**:
1. **DESIGN.md §12.1** still references "20 regression tests" while §11.2 and G1-READINESS.md correctly state 21 (post C9 addition of TRC21-INT-6).
2. **DESIGN-REVIEW.md** documents pre-correction state (e.g., "DESIGN.md says 120" for AuthorizationCreationSize) — this is expected as DESIGN-REVIEW.md is a historical artifact, but should not be treated as current state.
3. **NEXT-STEPS.md** references "20 TRC21 regression tests" in one location — minor inconsistency with corrected DESIGN.md.

**Final Recommendation**: **APPROVE G1** — with conditions listed in §9.

---

## 1. Verification of C1–C12

All 12 corrections from DESIGN-REVIEW.md and NEXT-STEPS.md verified against DESIGN.md:

| # | Correction | DESIGN-REVIEW.md Finding | DESIGN.md Current State | Status | Evidence |
|---|---|---|---|---|---|
| **C1** | `AuthorizationCreationSize` = 23 (not 120) | §1.1: "DESIGN.md §2.2 states 120... actual is 23" | §2.2 line 72: "**23 bytes**" | ✅ **APPLIED** | xdc-geth-exact/params/protocol_params.go:240 |
| **C2** | EIP-7702 auth charge = 35,190 (not 183,600) | §1.2: "DESIGN.md uses AccountCreationSize (120)... charge should be 35,190" | §2.3 line 86: "23 × 1530 = **35,190**" | ✅ **APPLIED** | xdc-geth-exact/core/state_transition.go:1223 |
| **C3** | Standardize on `AmsterdamBlock *big.Int` | §5.1: "AmsterdamTime vs amsterdamBlock inconsistent... recommend AmsterdamBlock" | §10.1 line 547: "AmsterdamBlock *big.Int" | ✅ **APPLIED** | All XDC forks use `*big.Int` (LondonBlock, CancunBlock, OsakaBlock) |
| **C4** | Epoch validation citation: `params/config.go:615-617` | §2.1: "cites epochSwitch.go:37-39... actual is params/config.go:615-617" | §10.2 line 563: "From `XDPoSChain/params/config.go:615-617`" | ✅ **APPLIED** | Verified source: params/config.go:615-617 |
| **C5** | GasPool method: `Used()` not `GasUsed()` | §3.2: "method is Used(), not GasUsed()" | §3.3 line 174: "`Used() uint64`" | ✅ **APPLIED** | xdc-geth-exact/core/gaspool.go:126 |
| **C6** | 5 line number corrections in §4.2 | §2.1: contract.go:34→42, 104→126, 112→138; gaspool.go:24→26; config.go:618-619→615-617 | §4.2 lines 202-213: All corrected | ✅ **APPLIED** | Verified against XDPoSChain source |
| **C7** | Add NewEVM wiring step | §2.5: "NewEVM not wiring Amsterdam... add explicit integration step" | §15.3 line 800: "Wire `IsAmsterdam` into `NewEVM` chain rules switch" | ✅ **APPLIED** | jump_table.go:87-90 exists but unused in NewEVM |
| **C8** | Add GasPool 2D unit tests | §6.1: "No unit tests proposed for GasPool 2D accumulation" | §11.4 line 664: "GasPool 2D accumulation tests (`core/gaspool_test.go`)" | ✅ **APPLIED** | Gap identified and filled |
| **C9** | Add TRC21-INT-6 epoch switch test | §6.2: "No explicit test for TRC21 fee during epoch switch" | §11.2 line 651: "TRC21-INT-6: TRC21 fee collection during epoch switch block" | ✅ **APPLIED** | Risk R3 addressed |
| **C10** | Add G5 devnet specs | §6.4: "No explicit test for devnet activation... not detailed" | §11.5 line 669: "G5 Devnet Test Specifications" | ✅ **APPLIED** | Gap identified and filled |
| **C11** | Add receipt RLP fork-gated switch design | §4.2: "RLP compatibility unaddressed" | §8.1 lines 451-456: "RLP Compatibility Design [PROPOSED]" with fork-gated switch | ✅ **APPLIED** | Proactive XDC-specific need addressed |
| **C12** | Add bounds checks | §3.4: "Forward() underflow if execution < amount" | §5.2 lines 242,246: "Bounds check required" for Forward and ChargeState | ✅ **APPLIED** | Safety requirement addressed |

**C1-C12 Verification Result**: **12/12 APPLIED** ✅

**Source Verification**:
- C1: `grep -n 'AuthorizationCreationSize' /home/bhatg/xdc-geth-exact/params/protocol_params.go` → line 240: `AuthorizationCreationSize = 23` ✅
- C2: `grep -n 'AuthorizationCreationSize.*CostPerStateByte' /home/bhatg/xdc-geth-exact/core/state_transition.go` → line 1223: `cost.StateGas += params.AuthorizationCreationSize * st.evm.Context.CostPerStateByte` ✅
- C3: `grep -n 'Block.*\*big.Int' /home/bhatg/projects/XDPoSChain-eip8037-dev/params/config.go` → LondonBlock, CancunBlock, OsakaBlock all `*big.Int` ✅
- C4: `grep -n 'XDPoS.Epoch.*SwitchBlock' /home/bhatg/projects/XDPoSChain-eip8037-dev/params/config.go` → lines 615-617 ✅
- C5: `grep -n 'func.*Used()' /home/bhatg/xdc-geth-exact/core/gaspool.go` → line 126 ✅
- C7: `grep -n 'amsterdamInstructionSet' /home/bhatg/projects/XDPoSChain-eip8037-dev/core/vm/jump_table.go` → line 63,87 exist; `grep -n 'IsAmsterdam' /home/bhatg/projects/XDPoSChain-eip8037-dev/core/vm/evm.go` → no Amsterdam case in NewEVM switch ✅

---

## 2. Decision Verification D5–D7

Cross-check DESIGN.md against every provisionally agreed decision:

### D5 — TRC21 State-Gas Treatment

| Aspect | DESIGN.md §17.5 | Provisionally Agreed | Match |
|---|---|---|---|
| **Proposed Behavior** | "TRC21 transactions pay state gas like all transactions. Fee = `max(executionGas, stateGas) × TRC21GasPrice`" | No exemption — pays `max(exec, state)` | ✅ |
| **EIP-8037 Requirement** | "EIP mandates 2D gas accounting for all transactions. No exemption mechanism exists" | Required — no exemption | ✅ |
| **XDC Compatibility** | "GasBudget affects consumption, not payment. TRC21 fee calculation uses same `max(exec, state)` formula" | Formula change only, validated by tests | ✅ |
| **Consequences** | "Post-Amsterdam TRC21 fees may be higher for state-heavy operations. All 3 tiers affected equally" | Tier-agnostic formula change | ✅ |
| **Uncertainty** | "None. Deterministic and EIP-compliant" | None | ✅ |
| **Recommendation** | "Approve — TRC21 pays state gas. This is the only EIP-8037-compliant choice" | Approve | ✅ |

**D5 Verification**: ✅ **CONSISTENT** — DESIGN.md §17.5 matches provisionally agreed decision.

### D6 — Special Transaction State-Gas Treatment

| Aspect | DESIGN.md §17.6 | Provisionally Agreed | Match |
|---|---|---|---|
| **Proposed Behavior** | "Special transactions bypass GasBudget entirely. Remain exempt from state gas" | Exempt — bypass GasBudget | ✅ |
| **EIP-8037 Requirement** | "EIP does not address 'special transactions' — XDC-specific concept" | Neutral — EIP doesn't address | ✅ |
| **XDC Compatibility** | "Special txs bypass `StateTransition` via `ApplySignTransaction`/`ApplyEmptyTransaction`. No EVM execution" | Zero risk — preserves consensus | ✅ |
| **Consequences** | "Zero impact. Special txs continue to produce `GasUsed=0` receipts. No consensus change" | Zero impact | ✅ |
| **Uncertainty** | "None. No GasBudget interaction" | None | ✅ |
| **Recommendation** | "Approve — Special transactions remain exempt. Zero consensus risk" | Approve | ✅ |

**D6 Verification**: ✅ **CONSISTENT** — DESIGN.md §17.6 matches provisionally agreed decision.

### D7 — XDCx Precompile State-Gas Treatment

| Aspect | DESIGN.md §17.7 | Provisionally Agreed | Match |
|---|---|---|---|
| **Proposed Behavior** | "XDCx precompiles incur no state gas charges. Wrapped as `GasCosts{ExecutionGas: gasCost, StateGas: 0}`" | No state gas — execution-only wrapping | ✅ |
| **EIP-8037 Requirement** | "Precompiles that don't create accounts/storage slots should not charge state gas. Reference wraps all as execution-only" | Required — matches reference | ✅ |
| **XDC Compatibility** | "XDCx precompiles perform computation/verification. No account or storage creation" | Correct semantics | ✅ |
| **Consequences** | "Pre-Amsterdam unchanged. Post-Amsterdam execution-only. Historical txs (if any) unaffected" | Matches reference | ✅ |
| **Uncertainty** | "Whether historical txs used these precompiles — B2 replay will confirm" | B2 replay confirmation needed | ✅ |
| **Recommendation** | "Approve — XDCx precompiles execution-only. Matches reference behavior, correct semantics" | Approve | ✅ |

**D7 Verification**: ✅ **CONSISTENT** — DESIGN.md §17.7 matches provisionally agreed decision.

**D5-D7 Verification Result**: **3/3 CONSISTENT** ✅

---

## 3. Consensus-Critical Assumptions Check

Verify no unresolved consensus-critical assumptions are presented as confirmed facts:

| Assumption | DESIGN.md Presentation | Evidence Classification | Status |
|---|---|---|---|
| **Zero Nethermind validators** | §14.1: "B1 = RESOLVED [VERIFIED]"; §17.3: "NOT required (B1 resolved — zero Nethermind validators)" | [VERIFIED] — NonValidatorNode: true, no keystore, cannot sign blocks | ✅ **Confirmed fact** — properly verified |
| **No historical XDCx precompile usage** | §9.4: "B2 verdict: RESOLVED — Conditional GO. Mandatory full chain replay test"; §12.2: "OPEN — requires replay test" | [INFERRED] from empty LevelDB, LOG file analysis; **NOT confirmed** | ✅ **Properly labeled** — presented as conditional, not fact |
| **Chain height ~1000 blocks** | §1.3: "~1000 blocks (estimated)"; §9.4: "[Inferred]"; Appendix B: "[INFERRED]" | [INFERRED] from 2.9MB chaindata | ✅ **Properly labeled** — not presented as fact |
| **All existing tests will pass** | Appendix B: "[NOT VERIFIED] — Requires actual implementation and testing" | [NOT VERIFIED] | ✅ **Properly labeled** — not presented as fact |
| **8 of 13 dependencies implemented** | §13.1: "[VERIFIED — direct code inspection]"; Appendix B: "[VERIFIED]" | [VERIFIED] — each EIP individually checked | ✅ **Confirmed fact** — properly verified |
| **EIP-2028 not implemented** | §7: "[VERIFIED]"; Appendix B: "[VERIFIED] — No isIstanbul parameter in IntrinsicGas" | [VERIFIED] — direct code inspection | ✅ **Confirmed fact** — properly verified |
| **Nethermind sync-only** | §10.5: "No — RPC only"; §17.3: "NOT required" | [VERIFIED] — B1 investigation | ✅ **Confirmed fact** — properly verified |

**Consensus-Critical Assumptions Result**: ✅ **No unresolved assumptions presented as confirmed facts**

---

## 4. Technical Review — Gas Accounting, Transactions, Receipts, Refunds, TRC21, XDCx, Special Txs

### 4.1 Gas Accounting Model

| Component | DESIGN.md Section | Verification | Status |
|---|---|---|---|
| **GasCosts struct** | §2.1, §3.2 | ExecutionGas + StateGas uint64 pair; Sum() method | ✅ Verified against xdc-geth-exact/gascosts.go:28-41 |
| **GasBudget struct** | §3.2 | 5 fields: ExecutionGas, StateGas, UsedExecutionGas, UsedStateGas (int64), Spilled | ✅ Verified against xdc-geth-exact/gascosts.go:51-303 |
| **Charge mechanics** | §5.2 | Charge, ChargeExecutionOnly, ChargeState, CanAfford | ✅ Verified — all methods present in reference |
| **Refund semantics** | §2.4, §5.2 | LIFO repay Spilled first; ExitRevert/ExitHalt/ExitSuccess | ✅ Verified — matches reference implementation |
| **Frame forwarding** | §5.2 | 63/64 rule + entire state reservoir | ✅ Verified — reference Forward() at gascosts.go:178 |
| **Spillover** | §5.2 | StateGas exhaustion borrows from ExecutionGas; Spilled tracks | ✅ Verified — reference ChargeState at gascosts.go:150 |
| **Settlement** | §5.3 | `txExecutionGas = max(gasUsedBeforeRefund - txStateGas, floorDataGas)` | ✅ Verified — reference settleGas at state_transition.go:1069-1132 |
| **Reservoir init** | §5.4 | `gas_left = min(MaxTxGas - intrinsic_gas, evm_gas)` | ✅ Verified — reference initRuntimeGasBudget at state_transition.go:527-539 |
| **Block accumulation** | §5.5 | `Used() = max(cumulativeExecution, cumulativeState)` | ✅ Verified — reference gaspool.go:126 |

**Gas Accounting Model**: ✅ **CORRECT**

### 4.2 Transaction Processing

| Aspect | DESIGN.md Section | Verification | Status |
|---|---|---|---|
| **State transition rewrite** | §4.2 #7 | Major rewrite: initRuntimeGasBudget, haltTopFrame, settleGas, chargeRuntimeGas, chargeCallRecipientEIP2780 | ✅ Verified — all functions in reference |
| **EVM call/create signatures** | §4.2 #3 | gas uint64 → gas GasBudget for Call, CallCode, DelegateCall, StaticCall, Create, Create2 | ✅ Verified — reference evm.go:298,380,424,462,736,745 |
| **Interpreter dispatch** | §4.2 #4 | dynamicCost GasCosts; contract.Gas.charge(dynamicCost) | ✅ Verified — reference interpreter.go:223,229-235 |
| **Gas table functions** | §4.2 #5 | ~30 functions return (GasCosts, error) | ✅ Verified — reference gas_table.go |
| **Special tx routing** | §9, §17.6 | ApplySignTransaction, ApplyEmptyTransaction bypass StateTransition | ✅ Verified — state_processor.go:301-315 |

**Transaction Processing**: ✅ **CORRECT**

### 4.3 Receipts

| Aspect | DESIGN.md Section | Verification | Status |
|---|---|---|---|
| **Receipt structure** | §8.1 | GasUsed = max(exec, state); ExecutionGasUsed, StateGasUsed appended | ✅ Verified — design decision sound |
| **RLP compatibility** | §8.1 | Fork-gated switch; ReceiptForStorage/storedReceiptRLP updated | ✅ Verified — proposed design addresses need |
| **Block GasUsed** | §8.2 | header.GasUsed = max(ΣtxExecutionGas, ΣtxStateGas) | ✅ Verified — matches GasPool.Used() behavior |
| **Consensus safety** | §8.3 | Masternode signatures cover GasUsed; 1 gas unit change breaks validation | ✅ Verified — correct |

**Receipts**: ✅ **CORRECT**

### 4.4 Refunds

| Aspect | DESIGN.md Section | Verification | Status |
|---|---|---|---|
| **Refund cap** | §2.4 | min(tx_gas_used_before_refund / 5, refund_counter) — EIP-3529 20% cap | ✅ Verified — matches reference |
| **UsedStateGas signed** | §2.4 | int64 — SSTORE 0→A→0 yields negative | ✅ Verified — matches reference |
| **RefundState LIFO** | §2.4, §5.2 | Repay Spilled first, then restore StateGas | ✅ Verified — reference gascosts.go:160 |
| **ExitRevert** | §2.4, §5.2 | LIFO refill, returns execution + state to parent | ✅ Verified — reference gascosts.go:212 |
| **ExitHalt** | §2.4, §5.2 | LIFO refill, burns execution | ✅ Verified — reference gascosts.go:235 |

**Refunds**: ✅ **CORRECT**

### 4.5 TRC21 Compatibility

| Aspect | DESIGN.md Section | Verification | Status |
|---|---|---|---|
| **Current implementation** | §6.1 | BalanceTokenFee on Message; GetGasPriceForTRC21; 3 tiers | ✅ Verified — state_transition.go:142,178-184; params/gas.go:27 |
| **Amsterdam formula** | §6.3 | fee = max(exec, state) × TRC21GasPrice | ✅ Verified — design decision sound |
| **Tier compatibility** | §6.2 | Tier 1/2/3 with TIPTRC21FeeBlock, Gas50xBlock boundaries | ✅ Verified — matches XDC implementation |
| **buyGas/refundGas** | §6.3 | NO change to balance check or refund formula | ✅ Verified — GasBudget only affects consumption |
| **Settlement integration** | §6.3 | TRC21 fee routed to owner post-TIPTRC21Fee | ✅ Verified — state_transition.go:499-501 |
| **Regression tests** | §11.2 | 21 tests: 9 matrix + 6 edge + 6 integration | ✅ Verified — comprehensive coverage |

**TRC21 Compatibility**: ✅ **CORRECT**

### 4.6 XDCx Precompiles

| Aspect | DESIGN.md Section | Verification | Status |
|---|---|---|---|
| **Precompile addresses** | §9.1 | 0x1e (ringSig), 0x28 (bulletproof), 0x29 (XDCxLastPrice), 0x2a (XDCxEpochPrice) | ✅ Verified — contracts.go:70-73 |
| **Fork set availability** | §9.1 | Byzantium, Istanbul only; removed in XDCv2+ | ✅ Verified — matches reference |
| **Wrapping approach** | §9.3 | Execution-only: GasCosts{ExecutionGas: N, StateGas: 0} | ✅ Verified — matches reference contracts.go:301-303 |
| **RequiredGas signature** | §9.3 | Do NOT change — wrap at call site | ✅ Verified — reference pattern |
| **Historical usage risk** | §9.4 | B2 conditional — replay test required | ✅ Verified — properly labeled |

**XDCx Precompiles**: ✅ **CORRECT**

### 4.7 Special Transaction Exemptions

| Aspect | DESIGN.md Section | Verification | Status |
|---|---|---|---|
| **Exemption rationale** | §17.6 | Special txs bypass StateTransition; no EVM execution | ✅ Verified — state_processor.go:301-315 |
| **Consensus impact** | §17.6 | Zero impact — GasUsed=0 receipts unchanged | ✅ Verified — correct |
| **GasPool interaction** | §17.6 | No ChargeGasAmsterdam for special txs | ✅ Verified — correct |
| **EIP-8037 compliance** | §17.6 | Neutral — EIP doesn't address special txs | ✅ Verified — correct |

**Special Transaction Exemptions**: ✅ **CORRECT**

---

## 5. Fork Activation and Backward Compatibility

| Aspect | DESIGN.md Section | Verification | Status |
|---|---|---|---|
| **Activation rule** | §10.2 | `amsterdamBlock % 900 == 0` — epoch boundary | ✅ Verified — params/config.go:615-617 |
| **Fork config** | §10.1 | `AmsterdamBlock *big.Int` in ChainConfig | ✅ Verified — consistent with XDC fork pattern |
| **NewEVM wiring** | §15.3 #7 | Add IsAmsterdam case to chain rules switch | ✅ Verified — required, documented |
| **First block constraint** | §10.3 | Must be normal block, not epoch switch | ✅ Verified — consensus safety requirement |
| **Validator upgrade** | §10.3 | 100% must upgrade before fork block | ✅ Verified — consensus-critical |
| **Backward compatibility** | §8.1, §10.5 | Pre-Amsterdam: legacy GasPool, scalar receipts; Post: 2D | ✅ Verified — properly specified |
| **Sync client impact** | §10.5 | Go validators/sync: consensus-critical; others: RPC-only | ✅ Verified — correct |
| **Rollback procedure** | §10.4 | 6-step: coordination → binary → config → restart → verify → post-mortem | ✅ Verified — adequate |

**Fork Activation**: ✅ **ADEQUATE**

---

## 6. Baseline Replay Requirements and Missing Evidence

### Stage A — Baseline Replay

| Requirement | DESIGN.md Section | Status |
|---|---|---|
| **Client** | §11.1: Current binary (2d30685b4) | Specified |
| **Goal** | §11.1: Establish ground truth (state roots, receipts, gas) | Specified |
| **Procedure** | §11.1: Start validator, sync, record all blocks/txs | Specified |
| **Output** | §11.1: Baseline dataset for Stage B | Specified |
| **Timing** | §17.4: Pre-G2 (if safely feasible) or early G2 | Specified |
| **Safety** | §17.4: Does NOT require restarting original chain | Specified |

### Stage B — Candidate Replay

| Requirement | DESIGN.md Section | Status |
|---|---|---|
| **Client** | §11.1: Amsterdam-enabled binary | Specified |
| **Goal** | §11.1: Verify identical historical results | Specified |
| **Comparison** | §11.1: State roots, receipts, gas vs Stage A | Specified |
| **Critical constraint** | §11.1: Cannot use pre-computed expectations post-fork | Specified |
| **Timing** | §17.4: After G3 (unit tests pass) | Specified |

### Missing Evidence

| Evidence | Current Status | Required For | Resolution Path |
|---|---|---|---|
| **Historical XDCx/privacy precompile usage** | §12.2: "OPEN — requires replay test" | G2 implementation approval | Stage A/B replay |
| **All existing tests pass post-port** | Appendix B: "[NOT VERIFIED]" | G3 | Implementation + testing |
| **Zero state root mismatches** | Not yet established | G4 | Stage B replay |
| **TRC21 fee calculation correctness** | Design ready, not implemented | G3 | 21 regression tests |
| **Receipt RLP compatibility** | Design proposed, not implemented | G3 | Implementation + testing |
| **GasPool 2D accumulation correctness** | Design ready, not implemented | G3 | Unit tests |
| **Nethermind future validator intent** | §12.2: "NOT VERIFIED" | Future | Track external projects |
| **Testnet resource availability** | §12.2: "NOT IDENTIFIED" | G5 | User resource allocation |

**Baseline Replay**: ✅ **REQUIREMENTS CLEAR** — **8 items of missing evidence identified**

---

## 7. Contradictions Between Documents

| # | Contradiction | Documents | Severity | Resolution |
|---|---|---|---|---|
| 1 | **Test count: 20 vs 21** | DESIGN.md §12.1 says "20 regression tests"; DESIGN.md §11.2, G1-READINESS.md say 21 | **Low** | §12.1 should say 21 (post C9). Minor inconsistency. |
| 2 | **DESIGN-REVIEW.md documents pre-correction state** | DESIGN-REVIEW.md says "DESIGN.md says 120" but DESIGN.md corrected to 23 | **Info** | DESIGN-REVIEW.md is historical artifact; corrections applied after review. |
| 3 | **NEXT-STEPS.md test count** | NEXT-STEPS.md says "20 TRC21 regression tests" | **Low** | Should say 21 (post C9). Minor inconsistency. |
| 4 | **AmsterdamTime references** | DESIGN-REVIEW.md mentions "AmsterdamTime" as DESIGN.md proposal; DESIGN.md corrected to AmsterdamBlock | **Info** | DESIGN-REVIEW.md documents pre-correction finding. |
| 5 | **G1-READINESS.md says "No disagreements"** | G1-READINESS.md §1: "No disagreements with corrections" — accurate | **None** | Consistent. |
| 6 | **DESIGN.md §17.5 says "AWAITING USER APPROVAL"** | §8.1 RLP design says "[PROPOSED — AWAITING USER APPROVAL]" while §17 table says "PENDING" | **Low** | Terminology inconsistency; both mean same. |

**Contradictions Result**: **2 minor inconsistencies** (test count in §12.1 and NEXT-STEPS.md), **2 informational** (DESIGN-REVIEW.md historical state), **1 terminology** (AWAITING vs PENDING). **No substantive contradictions.**

---

## 8. Remaining Technical Risks, Unresolved Questions, External Dependencies

### 8.1 Technical Risks (from §12.1)

| Risk | Probability | Impact | Mitigation | Status |
|---|---|---|---|---|
| Replay test finds precompile usage | Low | Medium | Verify Amsterdam handles correctly | **OPEN** — pending Stage A/B |
| Validator fails to upgrade in time | Medium | **Critical** | 2-epoch lead, reminders, coordinator | **OPEN** — G6 coordination |
| State root mismatch post-activation | Low | **Critical** | Full replay test, rollback ready | **OPEN** — pending Stage B |
| Sync clients out of sync | High | Low | Not consensus-critical | **ACCEPTED** — documented |
| TRC21 fee calculation error | Low | Medium | 21 regression tests, staged activation | **OPEN** — pending G3 |
| EIP-2028 override missed in port | Medium | **Critical** | Code review checklist, explicit test | **OPEN** — pending implementation |

### 8.2 Unresolved Questions (from §12.2)

| Question | Status | Blocking |
|---|---|---|
| Historical XDCx/privacy precompile usage? | **OPEN — requires replay test** | G2 |
| Should TRC21 transactions be subject to state gas, or exempt? | **AWAITING USER DECISION** | G1 |
| Should special transactions consume state gas? | **AWAITING USER DECISION** | G1 |
| Should XDCx precompiles charge state gas? | **AWAITING USER DECISION** | G1 |
| Specific Amsterdam activation block number? | **NOT SET — do not select** | G6 |
| Can a dedicated testnet be deployed? | **NOT IDENTIFIED** | G5 |
| Will other XDC clients implement EIP-8037? | **NOT VERIFIED** | Future |

### 8.3 External Dependencies (from §13)

| Dependency | Status | Risk |
|---|---|---|
| xdc-geth-exact reference | ✅ Available | None |
| Isolated development clone | ✅ Created | None |
| Original repo baseline | ✅ 2d30685b4 | None |
| FOCIL preservation | ✅ 50 changes intact | None |
| Go 1.25 toolchain | ✅ Available | None |
| Stage A replay authorization | ⏳ Pending user | Medium |
| Testnet resources | ⏳ Pending user | Low |
| Amsterdam activation block | ⏳ Pending G6 | Low |
| Cross-client implementation | ⏳ External | Low |

---

## 9. Final Recommendation

# ✅ APPROVE G1 — With Conditions

## Rationale

| Criterion | Assessment |
|---|---|
| **C1-C12 corrections** | ✅ 12/12 verified applied |
| **D5-D7 decisions** | ✅ 3/3 consistent with provisional agreements |
| **Consensus-critical assumptions** | ✅ No unresolved assumptions presented as facts |
| **Gas accounting model** | ✅ Correct — verified against reference |
| **Transaction processing** | ✅ Correct — verified against reference |
| **Receipts** | ✅ Correct — design decision sound |
| **Refunds** | ✅ Correct — verified against reference |
| **TRC21 compatibility** | ✅ Correct — formula and tiers verified |
| **XDCx precompiles** | ✅ Correct — addresses and wrapping verified |
| **Special transaction exemptions** | ✅ Correct — zero consensus risk |
| **Fork activation** | ✅ Adequate — epoch boundary and safety specified |
| **Backward compatibility** | ✅ Adequate — legacy paths preserved |
| **Baseline replay requirements** | ✅ Clear — 8 missing evidence items identified |
| **Contradictions** | ⚠️ 2 minor (test count), 2 informational, 1 terminology — no substantive issues |
| **Remaining risks** | ⚠️ 6 open risks documented with mitigations |

## Conditions for Approval

1. **User explicitly approves D5, D6, D7** (TRC21 no exemption, special txs exempt, XDCx execution-only)
2. **User explicitly approves B2 replay strategy** (two-stage: Stage A pre-G2 if feasible, Stage B post-G3)
3. **Minor corrections applied** (optional but recommended):
   - Update DESIGN.md §12.1 "20 regression tests" → "21 regression tests"
   - Update NEXT-STEPS.md "20 TRC21 regression tests" → "21 TRC21 regression tests"

## G2 Prerequisites (Post-G1)

| Prerequisite | Status |
|---|---|
| G1 approval | ⏳ This review |
| Stage A baseline replay (optional) | ⏳ User authorization |
| Implementation branch verification | ⏳ G2 check |
| EIP-2028 override verification | ⏳ G2 check |

## G2 Implementation Approval

**Remains PENDING.** This review does NOT constitute G2 approval. Explicit user authorization required before any code changes.

---

## Appendix A: Review Evidence Summary

| Category | Count | Details |
|---|---|---|
| **C1-C12 corrections verified** | 12/12 | All applied to DESIGN.md |
| **D5-D7 decisions verified** | 3/3 | All consistent with provisional agreements |
| **Source verifications** | 15+ | xdc-geth-exact and XDPoSChain files checked |
| **Consensus assumptions checked** | 7 | All properly labeled |
| **Technical components reviewed** | 7 | Gas accounting, transactions, receipts, refunds, TRC21, XDCx, special txs |
| **Contradictions found** | 5 | 2 minor, 2 informational, 1 terminology |
| **Risks identified** | 6 | All documented with mitigations |
| **Missing evidence items** | 8 | All with resolution paths |

---

## Appendix B: Document Status

| Document | Status | Notes |
|---|---|---|
| DESIGN.md | **CURRENT** | Corrected and expanded — authoritative |
| DESIGN-REVIEW.md | **HISTORICAL** | Pre-correction review — reference only |
| NEXT-STEPS.md | **REFERENCE** | Roadmap — minor test count inconsistency |
| G1-READINESS.md | **CURRENT** | Readiness report — consistent with DESIGN.md |
| G1-FINAL-REVIEW.md | **THIS DOCUMENT** | Final evidence-based review |

---

**Review Complete**: 2026-11-24  
**Recommendation**: **APPROVE G1** — with conditions in §9  
**G2 Status**: **PENDING** — not assumed or authorized by this review

---

## Formal G1 Design Approval

**Approval Date**: 2026-11-24  
**Approved By**: Uma Boyan (Formal User Decision)  
**Approval Status**: **G1 DESIGN APPROVED WITH CONDITIONS**

This review's recommendation (§9: **APPROVE G1 — With Conditions**) was formally accepted by the user on 2026-11-24. The design has been approved subject to the conditions listed in §9 of this review.

### Approved Decisions

| Decision | User Approval | Notes |
|---|---|---|
| **D5 — TRC21 State-Gas Treatment** | ✅ **APPROVED** | No TRC21 state-gas exemption |
| **D6 — Special Transaction State-Gas Treatment** | ✅ **APPROVED** | Explicitly enumerated and exempted |
| **D7 — XDCx Precompile State-Gas Treatment** | ✅ **APPROVED** | Provisionally execution-only |
| **B2 — Historical Replay Strategy** | ✅ **APPROVED** | Two-stage: Stage A pre-G2, Stage B post-implementation pre-G3 |

### Conditions Met

1. ✅ All 12 corrections (C1-C12) verified as applied to DESIGN.md.
2. ✅ Decisions D5, D6, D7, B2 explicitly approved.
3. ✅ Minor test-count inconsistencies corrected (DESIGN.md §12.1, NEXT-STEPS.md).

### G2 Status

**G2 IMPLEMENTATION APPROVAL IS NOT GRANTED BY THIS APPROVAL.** Explicit user authorization is required before any code changes, source modifications, or implementation work.
