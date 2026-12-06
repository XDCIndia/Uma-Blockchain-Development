# EIP-8037 → EIP-8141 Accelerated Roadmap

**Date**: 2026-11-24  
**Status**: G1 APPROVED WITH CONDITIONS ✅ — **G2 Implementation Approval PENDING**  
**Objective**: Reach implementation quickly with minimal, well-defined, technically correct scope

---

## 1. Critical Correction Matrix

Apply these to DESIGN.md before G1 approval. All are documentation-level; none invalidate the core design.

| # | Severity | Location | Problem | Correct Value | Evidence | Impact |
|---|---|---|---|---|---|---|
| C1 | **High** | §2.2 | `AuthorizationCreationSize = 120` | **23** | xdc-geth-exact/params/protocol_params.go:240 | Implementation — wrong constant |
| C2 | **High** | §2.3 | EIP-7702 auth charge = 183,600 | **35,190** (23×1530) | Same as above | Implementation — wrong charge |
| C3 | **High** | §10.1 vs §10.2 | `AmsterdamTime` vs `amsterdamBlock` inconsistent | Use **`AmsterdamBlock *big.Int`** | XDPoS epoch boundaries are block-number-based | Implementation — fork activation |
| C4 | **Medium** | §10.2 | Cites `epochSwitch.go:37-39` | **`params/config.go:615-617`** | Verified source | Documentation — wrong citation |
| C5 | **Medium** | §3.3, §5.5 | `GasUsed()` method name | **`Used()`** | xdc-geth-exact/core/gaspool.go:126 | Implementation — naming |
| C6 | **Medium** | §4.2 | 5 incorrect line numbers | contract.go: 42,126,138; gaspool.go: 26; config.go: 615-617 | Verified source | Documentation — line refs |
| C7 | **Medium** | §15.3 | Missing NewEVM wiring step | Add: "Wire `IsAmsterdam` into `NewEVM` chain rules switch" | jump_table.go:87-90 exists but unused | Implementation — required step |
| C8 | **Low** | §11.4 | Missing GasPool unit tests | Add `core/gaspool_test.go` with 2D accumulation tests | Gap identified | Testing — coverage |
| C9 | **Low** | §11.2 | Missing TRC21 epoch switch test | Add TRC21-INT-6 | Risk R3 in §6.4 | Testing — coverage |
| C10 | **Low** | §11 | Missing G5 devnet specs | Add devnet activation, receipt validation, sync client tests | Gap identified | Testing — G5 criteria |
| C11 | **Low** | §8.1 | Receipt RLP fork-gated switch not designed | Add design for versioned RLP or fork-gated encoding | Proactive XDC-specific need | Implementation — receipt compat |
| C12 | **Low** | §5.2 | No bounds checks in Forward/ChargeState | Add explicit checks | Review §3.4 | Implementation — safety |

---

## 2. Decision Table

All decisions require your explicit approval. None are pre-approved.

| # | Decision | Recommended | EIP-8037 Compliance | XDC Consensus Impact | Missing Evidence | Class |
|---|---|---|---|---|---|---|
| D5 | TRC21 state gas treatment | **No exemption** — TRC21 pays `max(exec, state)` | ✅ Required — EIP has no exemption mechanism | None — formula change only, validated by 20 tests | None | **A** (before G1) |
| D6 | Special transaction state gas | **Exempt** — bypass GasBudget entirely | ✅ Neutral — EIP doesn't address "special txs" (XDC-specific) | **Zero risk** — preserves existing consensus | None | **A** (before G1) |
| D7 | XDCx precompile state gas | **No state gas** — execution-only wrapping | ✅ Required — reference wraps all precompiles as execution-only | None — matches reference behavior | None | **A** (before G1) |
| B2 | Historical replay requirement | **Execute G4 replay before G2** | N/A — validation, not design | **Critical** — if precompile used, consensus breaks | Transaction-level verification of precompile calls | **A** (before G1) |
| G5 | Testnet strategy | **4-validator testnet, 1s period, 3 epochs pre/post** | N/A — testing infrastructure | None — isolated environment | Resource allocation approval | **C** (defer to G5) |

**Decision classes**: A = Must decide before G1 | B = Can decide before G2 | C = Can defer until G3-G7

---

## 3. Prioritized Implementation Roadmap

### Phase 0: G1 Design Finalization (Immediate)

| Deliverable | Dependencies | Effort | Blocking Risks | Exit Criteria |
|---|---|---|---|---|
| Apply corrections C1-C12 to DESIGN.md | None | 2-4 hours | None | All corrections applied |
| Resolve decisions D5, D6, D7, B2 | None | 1 hour | None | Decisions recorded in DESIGN.md |
| Update G1 acceptance criteria | Corrections + decisions | 1 hour | None | §16 checklist updated |
| User G1 approval | All above | — | — | **Explicit approval** |

**Parallel tasks**: None — all sequential but fast.

### Phase 1: G2 Implementation Approval

| Deliverable | Dependencies | Effort | Blocking Risks | Exit Criteria |
|---|---|---|---|---|
| Verify branch `eip-8037-amsterdam` at `2d30685b4` | G1 approval | 15 min | None | Clean clone confirmed |
| Confirm zero modifications to mainnet code | G1 approval | 15 min | None | `git status` clean except docs |
| Confirm EIP-2028 override preserved | G1 approval | 30 min | None | Code inspection complete |
| Confirm Amsterdam block configurable | G1 approval | 15 min | None | Config design reviewed |
| User G2 approval | All above | — | — | **Explicit approval** |

**Parallel tasks**: Code inspection tasks can run in parallel.

### Phase 2: EIP-8037 Core Implementation

| Deliverable | Dependencies | Effort | Blocking Risks | Exit Criteria |
|---|---|---|---|---|
| Port `gascosts.go` (GasCosts, GasBudget) | G2 approval | 1 day | None | File compiles |
| Port `gaspool.go` (2D GasPool) | G2 approval | 1 day | C5 naming | File compiles |
| Port `state_transition.go` (settleGas, initRuntimeGasBudget) | gascosts, gaspool | 2-3 days | C1, C2 constants | File compiles |
| Wire `IsAmsterdam` into NewEVM | state_transition | 0.5 day | C7 missing step | evm.go updated |
| Add `AmsterdamBlock` to ChainConfig | G2 approval | 0.5 day | C3 decision | config.go updated |
| Update receipt with 2D fields | state_transition | 1 day | C11 RLP design | receipt.go updated |
| Preserve TRC21, special txs, XDCx | All above | 1 day | D5-D7 decisions | Code inspection |

**Parallel tasks**: gascosts + gaspool + ChainConfig can start simultaneously. Receipt changes after state_transition.

**Total estimated effort**: 6-8 days

### Phase 3: Unit & Regression Testing (G3)

| Deliverable | Dependencies | Effort | Blocking Risks | Exit Criteria |
|---|---|---|---|---|
| GasBudget unit tests | gascosts | 1 day | None | All pass |
| GasPool 2D unit tests | gaspool | 0.5 day | C8 | All pass |
| Existing test suite | All implementation | 1-2 days | None | All pass |
| 21 TRC21 regression tests | TRC21 preservation | 2 days | C9 | All pass |
| EIP-2028 override verification | state_transition | 0.5 day | None | Confirmed 68 gas/byte |

**Total estimated effort**: 4-5 days

### Phase 4: Historical Replay (G4)

| Deliverable | Dependencies | Effort | Blocking Risks | Exit Criteria |
|---|---|---|---|---|
| Stage A: Baseline replay (current binary) | G3 pass | 1-2 days | Node availability | Baseline dataset complete |
| Stage B: Candidate replay (Amsterdam binary) | Stage A | 1-2 days | B2 precompile finding | Zero state root mismatches |
| Compare and analyze | Both stages | 0.5 day | None | All differences explained |

**Total estimated effort**: 2.5-4.5 days

**Note**: Requires running nodes — outside current safety boundaries. Needs explicit authorization.

### Phase 5: Devnet Testing (G5)

| Deliverable | Dependencies | Effort | Blocking Risks | Exit Criteria |
|---|---|---|---|---|
| Deploy 4-validator testnet | G4 pass, resources | 1 day | Testnet approval | Network running |
| Activate Amsterdam on testnet | Testnet running | 0.5 day | Config error | Fork activates correctly |
| Validate TRC21, receipts, sync | Testnet active | 1-2 days | C10 missing specs | All validations pass |

**Total estimated effort**: 2.5-3.5 days

### Phase 6: Operator Coordination (G6)

| Deliverable | Dependencies | Effort | Blocking Risks | Exit Criteria |
|---|---|---|---|---|
| Notify all 4 validators | G5 pass | 0.5 day | Operator availability | All notified |
| Publish upgrade timeline | G5 pass | 0.5 day | None | Timeline published |
| Coordinate binary deployment | Timeline | 2-3 days | Operator response | 100% validators ready |

**Total estimated effort**: 3-4 days (calendar time, not active work)

### Phase 7: Fork Activation (G7)

| Deliverable | Dependencies | Effort | Blocking Risks | Exit Criteria |
|---|---|---|---|---|
| Monitor activation block | G6 complete | 0.5 day | Validator failure | First Amsterdam block validated |
| Post-activation monitoring | Activation | 1-2 days | Network instability | 3 epochs stable |

**Total estimated effort**: 1.5-2.5 days

### Phase 8: EIP-8141 Frame Transactions

**Begin only after EIP-8037 G7 complete and stable.**

| Deliverable | Dependencies | Effort | Blocking Risks | Exit Criteria |
|---|---|---|---|---|
| EIP-8141 design document | G7 stable | 3-5 days | None | Design approved |
| Frame tx type implementation | EIP-8141 design | 5-7 days | EIP-8037 stability | Compiles |
| APPROVE opcode + introspection | Frame tx | 3-4 days | None | Compiles |
| Mempool rules + networking | Frame tx | 3-4 days | None | Compiles |
| Testing + replay | All above | 5-7 days | None | All pass |

**Total estimated effort**: 19-27 days (separate project)

---

## 5. G1 Approval Checklist

- [x] Corrections C1-C12 applied to DESIGN.md ✅
- [x] Decisions D5, D6, D7, B2 resolved and recorded ✅
- [x] §16 acceptance criteria updated to reflect corrections ✅
- [x] §17 decisions table updated with approved values ✅
- [x] User explicitly approves G1 ✅ **APPROVED 2026-11-24**

**Minimum viable design scope for G1**: ✅ All approved
- EIP-8037 core types (GasCosts, GasBudget)
- GasPool 2D restructuring
- State transition with Amsterdam settlement
- EIP-2028 override preserved
- TRC21 compatibility (no exemption) ✅ D5
- Special transactions exempt from state gas ✅ D6
- XDCx precompiles execution-only ✅ D7
- AmsterdamBlock fork activation at epoch boundary
- Receipt with appended 2D fields (XDC-specific)

---

## 6. Immediate Next Actions

1. ~~Review correction matrix~~ ✅ Done
2. ~~Approve decisions D5-D7, B2~~ ✅ Done — All approved 2026-11-24
3. ~~Apply corrections to DESIGN.md~~ ✅ Done
4. ~~Re-review corrected DESIGN.md~~ ✅ Done
5. ~~Grant G1 approval~~ ✅ Done — G1 APPROVED WITH CONDITIONS

**G1 Status**: ✅ **APPROVED WITH CONDITIONS**

**Next Phase**: G2 Implementation Approval — **REQUIRES EXPLICIT USER AUTHORIZATION**

**Estimated time to G2 readiness**: Immediate (G2 checks are quick — verify branch, safety constraints)

**Estimated time to implementation start**: Upon explicit G2 authorization

---

## Safety Confirmations

| Check | Status |
|---|---|
| Files created | `NEXT-STEPS.md` only |
| Files modified | None |
| Source code changed | None |
| Builds/tests run | None |
| Commits/pushes | None |
| Processes touched | None |
| Original repo | Untouched — 50 FOCIL changes preserved |
| ItWorksinMyLocal | Untouched |

---

**Status**: AWAITING USER REVIEW AND G1 APPROVAL  
**Next Action**: Review this document, approve decisions, apply corrections, grant G1.
