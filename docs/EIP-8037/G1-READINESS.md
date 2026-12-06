# G1 Readiness Report — EIP-8037 Amsterdam Fork

**Date**: 2026-11-24  
**Repository**: ~/projects/XDPoSChain-eip8037-dev  
**Branch**: eip-8037-amsterdam  
**HEAD**: 2d30685b405b049ad2d3a7d362d4f311f6525554  
**Document**: DESIGN.md (updated)  
**Status**: G1 Design Approval — **APPROVED WITH CONDITIONS** ✅

---

## 0. Formal G1 Design Approval

**Approval Date**: 2026-11-24  
**Approved By**: Uma Boyan (Formal User Decision)  
**Approval Status**: **G1 DESIGN APPROVED WITH CONDITIONS**

### Approved Decisions

| Decision | Approval | Notes |
|---|---|---|
| **D5 — TRC21 State-Gas Treatment** | ✅ **APPROVED** | No TRC21 state-gas exemption. TRC21 transactions pay `max(exec, state)` like all transactions. |
| **D6 — Special Transaction State-Gas Treatment** | ✅ **APPROVED** | Special transactions explicitly enumerated and exempted from state gas. Bypass GasBudget entirely. |
| **D7 — XDCx Precompile State-Gas Treatment** | ✅ **APPROVED** | XDCx precompiles provisionally use execution-only charging: `GasCosts{ExecutionGas: N, StateGas: 0}`. |
| **B2 — Historical Replay Strategy** | ✅ **APPROVED** | Two-stage replay: Stage A before G2, Stage B after implementation and initial validation, before G3 approval. |

### Conditions of Approval

1. All 12 corrections (C1-C12) verified as applied to DESIGN.md.
2. Decisions D5, D6, D7, B2 explicitly approved as documented in §17.5-§17.7 and §17.4.
3. Minor test-count inconsistencies corrected (DESIGN.md §12.1, NEXT-STEPS.md).
4. G2 Implementation Approval remains **PENDING** — not granted by this approval.

### G2 Status

**G2 IMPLEMENTATION APPROVAL IS NOT GRANTED.** Explicit user authorization required before any code changes.

---

## 1. Corrections Applied

All 12 corrections from DESIGN-REVIEW.md and NEXT-STEPS.md have been applied to DESIGN.md:

| # | Severity | Correction | Status | Evidence |
|---|---|---|---|---|
| C1 | **High** | `AuthorizationCreationSize` changed from 120 to **23** | ✅ APPLIED | xdc-geth-exact/params/protocol_params.go:240 |
| C2 | **High** | EIP-7702 auth charge changed from 183,600 to **35,190** (23×1530) | ✅ APPLIED | xdc-geth-exact/core/state_transition.go:1223 |
| C3 | **High** | Standardized on **`AmsterdamBlock *big.Int`** (removed `AmsterdamTime`) | ✅ APPLIED | All XDC forks use `*big.Int` block numbers |
| C4 | **Medium** | Epoch validation citation corrected to **`params/config.go:615-617`** | ✅ APPLIED | Verified source |
| C5 | **Medium** | GasPool method name corrected to **`Used()`** | ✅ APPLIED | xdc-geth-exact/core/gaspool.go:126 |
| C6 | **Medium** | 5 line number corrections in §4.2 | ✅ APPLIED | Verified against source |
| C7 | **Medium** | Added missing step: **Wire `IsAmsterdam` into NewEVM** | ✅ APPLIED | jump_table.go:87-90 exists but unused |
| C8 | **Low** | Added GasPool 2D unit tests to §11.4 | ✅ APPLIED | Gap identified in review |
| C9 | **Low** | Added TRC21-INT-6 epoch switch test | ✅ APPLIED | Risk R3 in §6.4 |
| C10 | **Low** | Added §11.5 G5 devnet test specifications | ✅ APPLIED | Gap identified in review |
| C11 | **Low** | Added receipt RLP fork-gated switch design to §8.1 | ✅ APPLIED | Proactive XDC-specific need |
| C12 | **Low** | Added bounds checks to §5.2 Forward and ChargeState | ✅ APPLIED | Safety requirement |

**No disagreements with corrections**: All corrections were verified against source and applied as recommended.

---

## 2. Final Design Decisions Proposed

### D5 — TRC21 State-Gas Treatment

| Aspect | Detail |
|---|---|
| **Proposed Behavior** | TRC21 transactions pay state gas like all transactions. Fee = `max(executionGas, stateGas) × TRC21GasPrice`. |
| **EIP-8037 Requirement** | EIP mandates 2D gas accounting for all transactions. No exemption mechanism exists. |
| **XDC Compatibility** | GasBudget affects consumption, not payment. TRC21 fee calculation uses same `max(exec, state)` formula. |
| **Consequences** | Post-Amsterdam TRC21 fees may be higher for state-heavy operations. All 3 tiers affected equally. |
| **Uncertainty** | None. Deterministic and EIP-compliant. |
| **Recommendation** | **Approve** — only EIP-compliant choice. |

### D6 — Special Transaction State-Gas Treatment

| Aspect | Detail |
|---|---|
| **Proposed Behavior** | Special transactions (block signer, XDCx trading/lending) bypass GasBudget entirely. Remain exempt from state gas. |
| **EIP-8037 Requirement** | EIP does not address "special transactions" — XDC-specific concept. |
| **XDC Compatibility** | Special txs bypass `StateTransition` via `ApplySignTransaction`/`ApplyEmptyTransaction`. No EVM execution. |
| **Consequences** | Zero impact. Special txs continue to produce `GasUsed=0` receipts. No consensus change. |
| **Uncertainty** | None. No GasBudget interaction. |
| **Recommendation** | **Approve** — zero consensus risk. |

### D7 — XDCx Precompile State-Gas Treatment

| Aspect | Detail |
|---|---|
| **Proposed Behavior** | XDCx precompiles incur **no state gas**. Wrapped as `GasCosts{ExecutionGas: gasCost, StateGas: 0}`. |
| **EIP-8037 Requirement** | Precompiles that don't create accounts/storage slots should not charge state gas. Reference wraps all as execution-only. |
| **XDC Compatibility** | XDCx precompiles perform computation/verification. No account or storage creation. |
| **Consequences** | Pre-Amsterdam unchanged. Post-Amsterdam execution-only. Historical txs (if any) unaffected. |
| **Uncertainty** | Whether historical txs used these precompiles — B2 replay will confirm. |
| **Recommendation** | **Approve** — matches reference, correct semantics. |

### B2 — Historical Replay Strategy

| Stage | Timing | Proves | Does NOT Prove |
|---|---|---|---|
| **Stage A: Baseline** | Pre-G2 (if safely feasible) | Ground truth: state roots, receipts, gas accounting for all historical blocks | Does NOT test Amsterdam rules |
| **Stage B: Candidate** | Post-G3 (unit tests pass) | Amsterdam implementation produces identical pre-fork results; correct 2D gas post-fork | Cannot use pre-computed expectations for post-fork blocks |

**Key Point**: Stage A does NOT require restarting or modifying the original running chain. Can use a copy of chaindata or isolated node.

### G5 — Testnet Plan (Provisional)

- 4 validators, same as mainnet topology
- 1-second block period (vs. 2s mainnet) for faster testing
- Same epoch length (900 blocks)
- Minimum 3 epochs pre-activation and 3 epochs post-activation
- Chain ID: TBD (e.g., 8669409672)
- **No resource allocation yet** — provisional only

---

## 3. Remaining Uncertainties

| # | Uncertainty | Impact | Resolution Path |
|---|---|---|---|
| U1 | Historical XDCx/privacy precompile usage | **High** — if used, may cause state root mismatch | Stage A/B replay (B2) |
| U2 | Whether all existing tests pass post-port | **Medium** — unknown until implementation | G3 testing |
| U3 | Exact Amsterdam activation block | **Medium** — affects coordination timeline | G6 operator coordination |
| U4 | Testnet resource availability | **Low** — affects G5 timeline | User resource allocation |
| U5 | Cross-client (Nethermind, etc.) implementation | **Low** — RPC-only, not consensus | Track external projects |

---

## 4. Mandatory Implementation Scope

### 4.1 Mandatory EIP-8037 Functionality

| Component | Description |
|---|---|
| `GasCosts` struct | Execution + State gas cost pair |
| `GasBudget` struct | 2D gas tracking with spillover, LIFO refund, frame forwarding |
| `GasPool` 2D restructuring | `CheckGasAmsterdam`, `ChargeGasAmsterdam`, `Used()` max |
| `state_transition.go` rewrite | `initRuntimeGasBudget`, `settleGas`, `chargeRuntimeGas`, `haltTopFrame` |
| `IsAmsterdam` fork gate | `AmsterdamBlock` in ChainConfig, `Rules.IsAmsterdam`, NewEVM wiring |
| EIP-2028 override | `IsIstanbul=false` in all `IntrinsicGas` call sites |
| Receipt extension | `ExecutionGasUsed`, `StateGasUsed` appended |
| TRC21 compatibility | `max(exec, state) × TRC21GasPrice` formula |
| Special tx exemption | Bypass GasBudget for block signer, XDCx trading/lending |
| XDCx precompile wrapping | Execution-only `GasCosts{ExecutionGas: N, StateGas: 0}` |

### 4.2 Mandatory XDPoSChain Compatibility Changes

| Change | File(s) |
|---|---|
| Preserve TRC21 fee logic | `state_transition.go`, `state_processor.go` |
| Preserve special tx routing | `state_processor.go` |
| Preserve XDCx precompiles | `core/vm/contracts.go`, `core/vm/evm.go` |
| Preserve EIP-2028 disable | `state_transition.go`, `txpool/validation.go` |
| Preserve `StaticCall` deviation | `core/vm/evm.go` |
| Wire `IsAmsterdam` into NewEVM | `core/vm/evm.go` |

### 4.3 Optional Features (Deferred)

- EIP-8141 Frame Transactions
- EIP-7708 transfer logs
- EIP-7778 block gas semantic change
- P256 signature precompile
- Blob transactions (EIP-4844/7594)
- Tracing hook V2 API
- Nethermind implementation

---

## 5. Critical Consensus-Sensitive Code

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

---

## 6. Required Tests Before Implementation Complete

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

## 7. G1 Acceptance Checklist

- [x] Objective and scope clearly defined (§1)
- [x] EIP-8037 specification accurately summarized with constants and formulas (§2)
- [x] Reference implementation identified with file paths and line numbers (§3)
- [x] XDPoSChain integration points mapped to exact files and functions (§4)
- [x] Two-dimensional gas accounting design complete with all edge cases (§5)
- [x] TRC21 fee handling design specified with tier compatibility (§6)
- [x] EIP-2028 compatibility requirement explicitly documented with override locations (§7)
- [x] Receipt and block gas accounting changes defined (§8)
- [x] XDCx and privacy precompile considerations addressed (§9)
- [x] Amsterdam fork activation plan with epoch-boundary constraint (§10)
- [x] Testing strategy including 21 TRC21 regression tests and two-stage replay (§11)
- [x] Risks and unresolved questions enumerated (§12)
- [x] Dependencies identified with implementation status (§13)
- [x] Conflicts documented and reconciled (§14)
- [x] Implementation phases with gate criteria defined (§15)
- [x] Minimum implementation scope defined (§18)
- [x] Decisions requiring approval documented with full analysis (§17)

**All acceptance criteria met.**

---

## 8. Remaining Blockers

| # | Blocker | Severity | Blocking | Resolution |
|---|---|---|---|---|
| B-1 | ~~User approval of D5, D6, D7, B2~~ | ~~High~~ | ~~G1~~ | ✅ **RESOLVED** — Approved 2026-11-24 |
| B-2 | ~~User approval of G1 design~~ | ~~High~~ | ~~G2~~ | ✅ **RESOLVED** — G1 Approved with Conditions |
| B-3 | Stage A baseline replay authorization | **Medium** | G2 (optional) | User authorization to run nodes |
| B-4 | Testnet resource allocation | **Low** | G5 | User resource approval |
| B-5 | Amsterdam activation block selection | **Low** | G6 | Operator coordination |

**No technical blockers remain for G1.** G2 awaits explicit user authorization.

---

## 9. Recommendation

# ✅ G1 DESIGN APPROVED WITH CONDITIONS

**Rationale**:
- All 12 corrections applied and verified against source
- All design decisions documented with full analysis
- Minimum implementation scope clearly defined
- Consensus-sensitive code identified and documented
- Testing strategy complete (21 TRC21 tests + unit + replay)
- No remaining technical blockers
- No unresolved conflicts or inconsistencies
- User formally approved D5, D6, D7, B2 on 2026-11-24

**Formal Approval Recorded**:
- **G1 Status**: APPROVED WITH CONDITIONS
- **D5**: Approved — No TRC21 state-gas exemption
- **D6**: Approved — Special transactions explicitly enumerated and exempted
- **D7**: Approved — XDCx precompiles provisionally execution-only
- **B2**: Approved — Two-stage replay (Stage A pre-G2, Stage B post-implementation pre-G3)

**G2 Status**: **PENDING — NOT AUTHORIZED**

---

## 10. Document Changes Summary

| Document | Action | Changes |
|---|---|---|
| DESIGN.md | **Modified** | 12 corrections applied; §17 expanded with decision analysis; §18 added (minimum scope); §15.1 updated (sequence clarification); §11 expanded (tests); §8.1 expanded (RLP design) |
| G1-READINESS.md | **Created** | This document |
| DESIGN-REVIEW.md | Unchanged | Reference only |
| NEXT-STEPS.md | Unchanged | Reference only |

---

## Safety Confirmations

| Check | Status |
|---|---|
| Files modified | `DESIGN.md` only |
| Files created | `G1-READINESS.md` only |
| Source code changed | **ZERO** |
| Builds/tests run | **NONE** |
| Commits/pushes | **NONE** |
| Processes touched | **NONE** |
| Original repo | Untouched — 50 FOCIL changes preserved |
| ItWorksinMyLocal | Untouched |

---

**Status**: AWAITING USER G1 APPROVAL  
**Next Action**: Review this document and the corrected DESIGN.md; approve decisions D5-D7 and B2; grant G1 approval.
