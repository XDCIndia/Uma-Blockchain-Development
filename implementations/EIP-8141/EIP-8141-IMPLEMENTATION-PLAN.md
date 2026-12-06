# EIP-8141 Frame Transactions — Revised Architecture & Implementation Plan

**Repository**: /home/bhatg/XDPoSChain  
**Branch**: feat/eip8141-frame-transactions  
**Base**: upstream/main @ 2d30685b405b049ad2d3a7d362d4f311f6525554  
**Date**: 2026-11-24  
**Status**: AWAITING USER APPROVAL — no code written  
**Spec baseline**: EIP-8141 @ ethereum/EIPs master, status **Draft**, created 2026-01-29  
**Spec requires**: 1559, 2718, 2780, 3529, 3607, 4844, 7594, 7702, 7708, 7778, 7825, 7976, 8037

> **Honesty constraint (per user directive)**: This plan does NOT describe any implementation with zero state gas as fully EIP-8141 compliant. All deviations are explicit in §7.

---

## 1. Objective

Implement EIP-8141 (Frame Transactions, type `0x06`) in XDC Geth with maximum protocol correctness achievable **without EIP-8037** (G2 not authorized), while structurally preserving everything EIP-8037 will later activate.

---

## 2. Dependency & Compatibility Matrix

Legend — XDC status: ✅ present / ⚠️ partial / ❌ absent. Consensus change: does activation alter validity rules or state/ReceiptsRoot computation.

| EIP | Requirement (used by 8141) | XDC Status | Required Modifications | Consensus Change? | Depends on 8037? | Independently Implementable? | Tests Required |
|---|---|---|---|---|---|---|---|
| **1559** | base fee for fee budget | ✅ `EIP1559Block`, `DynamicFeeTxType 0x02`, baseFee checks in state_transition.go:336-356 | None | — | No | Yes | Fee budget math vs block baseFee |
| **2718** | typed tx envelope | ✅ TxData interface, tx types 0x00/0x01/0x02/0x04 | Add 0x06 to type switch, signer, marshalling | Yes (new type) | No | Yes | RLP round-trip, hash vectors |
| **2780** | intrinsic cost basis (`TX_BASE_COST=12000`, `TX_VALUE_COST=6000`) | ⚠️ XDC uses `TxGas=21000`, `TxGasContractCreation=53000`, Frontier calldata 68/4 (EIP-2028 disabled) | **Do NOT reprice legacy txs.** 8141's `FRAME_TX_INTRINSIC_COST=12000` and `TX_VALUE_COST=6000` are self-contained constants; apply only to frame txs | No (frame-scoped only) | No | Yes | Intrinsic gas vectors from spec formulas |
| **3529** | refund quotient 5 | ✅ | None | — | No | Yes | Refund cap tests |
| **3607** | exemption: sender may be contract | ✅ present for other types | Frame txs bypass 3607 check (spec §Transaction origination) | Yes (0x06 only) | No | Yes | Contract-sender acceptance test |
| **4844/7594** | blob hashes, blob gas, KZG wrapper | ❌ No blob tx type, no blobpool, no KZG | **Restrict `blob_versioned_hashes` to empty** (deviation D-B). No wrapper, no blob gas | Yes (rejection rule) | No | Yes (as restriction) | Empty-blob acceptance, non-empty rejection |
| **7702** | delegation indicator dispatch in frames | ✅ `SetCodeTxType 0x04` | Frame dispatch must resolve 7702 delegation for `resolved_target` | Yes (0x06 path) | No | Yes | Delegated-target frame execution |
| **7708** | transfer log on value-bearing frames | ❌ absent | Implement transfer-log emission for frame value transfers (fork-gated). Optionally chain-wide later | Yes (logsBloom/ReceiptsRoot) | No | Yes | Log emission, bloom correctness |
| **7778** | block gas accounted pre-refund | ❌ absent | **Defer with EIP-8037** — only meaningful for 2D block accounting (deviation D-D) | Yes | Yes (paired) | No (defer) | Post-8037 |
| **7825** | tx gas cap 2²⁴ | ✅ `params.MaxTxGas` (Osaka-gated) | Apply cap to `max(intrinsic + Σexec, calldata_floor)` per spec Constraints | Yes (0x06 only) | No | Yes | Cap boundary tests |
| **7976** | calldata floor (token-based) | ⚠️ `FloorDataGas` exists (7623-style) | Frame txs use 8141's own token math (`STANDARD_TOKEN_COST=4`, floor `16/token`) — independent of legacy path | No (frame-scoped) | No | Yes | Floor binding tests |
| **8037** | state gas dimension | ❌ absent (G1 design approved, G2 pending) | **Not implemented in this milestone.** Frame `limits.state` structurally carried; charged zero (deviation D-A) | Yes (when later activated) | — | No (this IS the dependency) | Post-8037 |
| **3651** | warm coinbase in access init | ❌ absent | Frame txs warm `tx.sender` + precompiles per spec; coinbase warming omitted (deviation D-E) or add (5-line change, fork-gated) | Yes (if added) | No | Yes | Warm/cold access cost tests |
| **RIP-7212** | P256VERIFY for P256 sig scheme | ❌ absent | Implement secp256r1 precompile at `0x100`, fork-gated; OR reject scheme 0x2 (deviation D-F) | Yes (precompile activation) | No | Yes | P256 sig validation vectors |
| **7819 SETDELEGATE (0xf6)** | mempool banned list mentions it | ❌ absent | None — banning an absent opcode is vacuous | No | No | Yes | n/a |
| **7843 SLOTNUM (0x4b)** | mempool banned list mentions it | ❌ absent | None — vacuous | No | No | Yes | n/a |

---

## 3. EIP-8141 Feature Independence vs EIP-8037

### 3.1 Implementable NOW, protocol-correct, independent of 8037

| # | Feature | Files | Notes |
|---|---|---|---|
| F1 | Tx type 0x06: `FrameTx` struct `[chain_id, nonce, sender, frames, signatures, fees, blob_versioned_hashes]` | `core/types/tx_frame.go` (new) | Full RLP, accessors, copy, size |
| F2 | `compute_sig_hash` with empty-msg signature elision (bytes → length) | `core/types/transaction_signing.go` | Spec-exact |
| F3 | Signature validation: ARBITRARY (0x0), SECP256K1 (0x1, EIP-2 low-s, v∈{0,1}), P256 (0x2, low-s, signer=keccak(qx‖qy)[12:]) | `core/types/tx_frame.go` + crypto | P256 needs P256VERIFY (§4.2) |
| F4 | Frame loop: modes DEFAULT/VERIFY/SENDER, caller semantics (`ENTRY_POINT=0xaa` vs sender), per-frame `resolved_target` dispatch (precompile → empty-code default code → 7702 delegation → contract) | `core/frame_transition.go` (new — **not** forced into StateTransition) | Spec §Behavior |
| F5 | Approval context (`payer`, `sender_approved`), journaled with state | `core/state/journal.go`, `statedb` or frame-scoped journal | Rollback on frame revert/batch unroll |
| F6 | `APPROVE (0xaa)`: scope check vs `frame.flags`, payer collection of `max_cost`, nonce increment, RETURN-semantics exit | `core/vm/instructions.go`, `opcodes.go`, `jump_table.go`, `interface.go` | State-gas charge on sender creation = 0 pending 8037 (deviation D-A) |
| F7 | Introspection: TXPARAM 0xb0, FRAMEDATALOAD 0xb1, FRAMEDATACOPY 0xb2, FRAMEPARAM 0xb3, SIGPARAM 0xb4, SIGDATACOPY 0xb5 | same vm files | `TXPARAM_STATE_GAS_LEFT`/`FRAMEPARAM_STATE_GAS_*` exist and return real values once 8037 lands; before that they return the (zero) state pool — labeled deviation |
| F8 | ORIGIN returns frame caller; GASPRICE returns `base_fee + max_priority_fee // max_gas` — frame txs only | `core/vm/instructions.go` | Per-tx-type dispatch, other types unchanged |
| F9 | Atomic batches: flag 0x4, batch unroll, skipped status 0x2 | `core/frame_transition.go` | Full semantics |
| F10 | Default code (VERIFY path: scope/signer checks → APPROVE) | `core/frame_transition.go` | Spec §Default code |
| F11 | Expiry verifier frame: `EXPIRY_VERIFIER=0x81413f0cF12e9b6a49B1D0439E081c577D57FfFf`, 8-byte timestamp check, validity constraints, ≤1 per tx | `core/frame_transition.go` + deployment doc | Contract itself deployed as ordinary tx (synthetic deployer tx in spec) |
| F12 | Fee budget & settlement: `required_max_fee`, `max_cost`, refund `max_cost − base_fee_paid − priority_fee_paid`, burn/coinbase split | `core/frame_transition.go` | 1D-exec version; formula otherwise spec-exact |
| F13 | Receipt for 0x06: `[cumulative_gas_used, payer, [[status, [exec, state], logs]...]]`, per-frame status incl. 0x2, no tx-level status | `core/types/receipt.go` | Consensus: new typed receipt encoding, fork-gated |
| F14 | Intrinsic gas: `12000 + 475·frames + frame_data + signature_data + signature_verification + value_transfer` + calldata floor | `core/frame_transition.go` | Spec §Gas Accounting formulas verbatim |
| F15 | Mempool: structural rules, 4 recognized prefixes, banned-opcode trace, MAX_VERIFY_GAS=100k, paymaster reservation accounting, (sender,nonce) replacement, revalidation | `core/txpool/` (validation.go + legacypool hooks) | MAX_VERIFY_STATE_GAS vacuous pre-8037 |
| F16 | Networking: plain TransactionPayload for non-blob frame txs; Receipts message encoding | `eth/protocols` | Blob wrapper excluded (D-B) |
| F17 | RPC: tx + receipt JSON representation | `internal/ethapi` | Derived tx status documented |
| F18 | EIP-3607 exemption for 0x06 | `core/txpool/validation.go` | Spec §Transaction origination |

### 3.2 NOT implementable without EIP-8037 (blocked, listed for completeness)

| # | Feature | Why blocked |
|---|---|---|
| B1 | `limits.state` enforcement — per-frame state gas pools | No state-gas charge points exist |
| B2 | State-gas charges: SSTORE 0→x (64·1530), account creation (120·1530), code deposit (L·1530) | EIP-8037 core |
| B3 | State-gas journaling, cross-frame refills, outstanding-charge ownership | EIP-8037 core |
| B4 | 2D block accounting (`block_state_gas_used`, per-dimension reservations) | EIP-8037 + 7778 |
| B5 | `TXPARAM_STATE_GAS_LEFT` / `FRAMEPARAM_STATE_GAS_*` returning live values | Needs B1 |
| B6 | APPROVE sender-creation state-gas charge (120·1530) | Needs B1 |
| B7 | MAX_VERIFY_STATE_GAS enforcement | Needs B1 |

**Structural provision made now**: frame `limits.state` is parsed, validated (`total < 2^64`), carried in receipts, and introspectable — but pre-8037 a frame tx **must declare `limits.state = 0` for all frames** (consensus rejection otherwise). This is honest: the field exists, the dimension is gated off, and no silent zero-substitution of real charges occurs.

---

## 4. Dependency Evaluations

### 4.1 Empty blob restriction — RECOMMENDED ADOPT (deviation D-B)
- XDC has zero blob infrastructure (no 4844 tx type, no KZG, no blobpool).
- Spec: non-blob frame txs use plain payloads; blob hashes only matter when non-empty.
- Implementation: validation rejects `len(blob_versioned_hashes) > 0`; RPC/networking never wrap.
- Cost: ~10 lines. Risk: none. Future-proof: lift restriction when/if 4844 lands.

### 4.2 P256VERIFY / RIP-7212 — RECOMMENDED IMPLEMENT
- P256 scheme (0x2) is one of three spec signature schemes; rejecting it degrades the PQ-migration story that motivates 8141.
- RIP-7212 precompile at `0x100` is self-contained (~200 lines + test vectors), fork-gated, no interaction with XDC precompiles.
- Gas cost per spec: 6700 for P256 sig validation (validation-time), precompile itself has its own RIP-7212 gas schedule for in-EVM calls.
- Alternative (rejected): reject scheme 0x2 — would make every P256-signed frame tx invalid; documented as fallback if precompile review fails.

### 4.3 EIP-7708 transfer logs — RECOMMENDED IMPLEMENT (frame-scoped)
- Spec mandates transfer log for `frame.value > 0` to non-sender targets.
- Implement emission on the frame-execution path only (not chain-wide) to minimize consensus surface; fork-gated.
- Affects logsBloom/ReceiptsRoot → consensus change, hence fork gate.
- Effort: small (~50 lines + tests).

### 4.4 EIP-7778 pre-refund block gas — DEFER with 8037
- 7778 matters only for 2D block accounting (execution counted pre-refund, state net).
- Without 8037 there is one dimension; adopting 7778 alone would change block `gasUsed` semantics for ALL txs — out of scope, unnecessary risk.
- Deferral is a labeled deviation (D-D) with zero functional impact on frame txs in 1D mode beyond spec-formula differences in block accounting.

### 4.5 EIP-2780 intrinsic repricing — DO NOT ADOPT chain-wide
- XDC intrinsic pricing (21000/53000, calldata 68/4, EIP-2028 disabled) is consensus-critical for historical replay and current txs.
- 8141's intrinsic constants (`FRAME_TX_INTRINSIC_COST=12000`, per-frame 475, `TX_VALUE_COST=6000`, token costs 4/16) are **self-contained**; apply only within frame-tx validation.
- No conflict: legacy/typed txs keep XDC pricing; frame txs use spec pricing. No deviation.

### 4.6 EIP-3651 warm coinbase — RECOMMENDED IMPLEMENT (fork-gated, tiny)
- Spec's access-list init references 3651. Adding coinbase to initial warm set is a ~5-line change, fork-gated, applies to 0x06 only if we want minimal surface.

---

## 5. Mandatory Protocol Requirements vs XDC-Specific Adaptations

### 5.1 Mandatory (spec-critical, implemented verbatim)
- Payload encoding, constraints (all `assert`s in spec §Constraints)
- Signature hash + elision rule
- Signature validation rules (all three schemes)
- Frame semantics: modes, flags, approval scopes, atomic batches, VERIFY staticness
- APPROVE behavior incl. all revert/halt conditions
- Introspection opcodes incl. out-of-bounds/undefined-param halts
- Default code behavior
- Expiry verifier semantics
- Gas formulas: intrinsic, floor, max_gas, settlement, refund, fee budget
- Receipt encoding incl. status 0x2, payer field, no tx-level status
- Mempool structural + trace rules (public-mempool policy)
- ORIGIN/GASPRICE frame-tx semantics

### 5.2 XDC-specific adaptations (documented, fork-gated)
| Adaptation | Reason |
|---|---|
| `limits.state` must be 0 (pre-8037) | 8037 not implemented; see D-A |
| Empty `blob_versioned_hashes` only | No blob infra; see D-B |
| New fork gate (§8) | XDC has no Amsterdam fork scheduled; 8037 reserved Amsterdam |
| Integration with `state_processor.go` special-tx routing | Preserve block-signer/XDCx/lending/penalty paths; 0x06 classified non-special |
| TRC21 untouched | Frame txs are separate type; paymaster frames supersede TRC21-style sponsorship natively |
| XDPoS consensus untouched | Epoch switch, penalties, rewards unaffected; frame txs processed as ordinary txs at block level post-validation |
| Miner/txpool denylist logic extended to 0x06 | XDC has txpool denylist (validation_denylist_test.go) |

---

## 6. Phased Implementation Plan

| Phase | Scope | Consensus-active? | Effort | Exit criteria |
|---|---|---|---|---|
| **P0** | This plan approved | — | — | User approval |
| **P1: Types & crypto** | `tx_frame.go`, RLP, sig hash, sig validation, JSON, P256VERIFY precompile (dormant), params constants | No (no activation) | 3–4 days | Unit tests: RLP round-trip, spec constraint asserts, sig vectors (K1/P256), hash vectors |
| **P2: Frame engine** | `frame_transition.go`, APPROVE, 6 introspection opcodes, ORIGIN/GASPRICE dispatch, default code, expiry verifier, atomic batches, approval journaling, journal extension | Gated off | 5–7 days | EVM-level tests: spec examples 1/1a/1b/2/3, batch unroll, VERIFY staticness, all APPROVE revert paths |
| **P3: Integration & receipts** | state_processor hook, receipt type 0x06, settlement, 7708 logs (frame path), block processing, fork gate config | Fork-gated | 3–4 days | Block-level tests; receiptsRoot correctness; XDC special-tx regression (TRC21, signers, XDCx) |
| **P4: Txpool & miner** | validation prefix simulation, banned-opcode tracer, prefix shapes, paymaster reservations, replacement/eviction, miner inclusion | Fork-gated | 4–5 days | Mempool policy tests; DoS trace-rule tests; replacement tests |
| **P5: RPC & networking** | ethapi tx/receipt JSON, plain payload propagation | Fork-gated | 2–3 days | RPC round-trip tests |
| **P6: System tests** | End-to-end on devnet: deploy account, sponsored tx, expiry, batch | Devnet | 2–3 days | Live devnet pass |
| **P7 (deferred)** | EIP-8037 activation → unlock `limits.state > 0`, B1–B7, 7778 | Post-G2-of-8037 | separate milestone | — |

**Total P1–P6 estimate**: 19–26 days.

---

## 7. Deviation Register (explicit, non-negotiable honesty)

| ID | Deviation | Spec section | Reason | Resolution path |
|---|---|---|---|---|
| **D-A** | `limits.state` accepted but must be 0; no state-gas charges; state-dim receipt fields always 0 | §Gas Accounting, §Frame gas pools, §APPROVE | EIP-8037 not implemented (G2 pending) | Lift in P7 after 8037 G2+implementation |
| **D-B** | `blob_versioned_hashes` must be empty | §Blob handling, §Networking | No 4844/7594 infra | Lift when 4844 adopted |
| **D-C** | EIP-7708 logs emitted on frame path only (not chain-wide) | §Behavior | Minimal consensus surface | Optional chain-wide later |
| **D-D** | Block gas accounting remains post-refund 1D (no 7778) | §Block-level gas accounting | Meaningful only with 2D | P7 |
| **D-E** | EIP-3651 coinbase warming: implement for 0x06 only | §Cross-frame interactions | XDC lacks 3651 | Optional chain-wide later |
| **D-F** | P256 scheme available only if P256VERIFY precompile approved | §Transaction Signatures | Precompile is new consensus surface | Fallback: reject scheme 0x2 |

**Not compliant claim**: With D-A/D-B/D-D active, the implementation is **EIP-8141-compatible in 1D-gas mode, not fully compliant**. Full compliance requires P7.

---

## 8. Fork Activation Strategy

- Amsterdam is reserved by the approved EIP-8037 design (G1). Options:
  - **Option 1 (recommended)**: new gate `EIP8141Block *big.Int` (block-number-based, consistent with XDC fork style), independent of Amsterdam. Frame txs activate here; state dimension unlocks later at Amsterdam.
  - Option 2: gate everything under Amsterdam — blocks all 8141 work behind 8037 G2. Simpler config, slower delivery.
- Gate must align to XDPoS epoch boundary (epoch 900) like all XDC forks.
- All new consensus behavior (type 0x06 validity, opcodes, receipts, 7708, precompile 0x100, 3651-for-0x06) activates at the gate; pre-gate behavior byte-identical.

---

## 9. XDC Preservation Requirements (hard constraints)

1. `state_processor.go` special routing (block signers `BlockSignersBinary`, XDCx trading/lending, `ApplySignTransaction`, `ApplyEmptyTransaction`) — **untouched**; 0x06 never routes there.
2. TRC21 path (`BalanceTokenFee`, `GetGasPriceForTRC21`, `PayFeeWithTRC21TxFail`) — **untouched**.
3. XDPoS engines v1/v2, epoch switch, penalties, rewards — **untouched**.
4. Legacy/0x01/0x02/0x04 tx processing — byte-identical pre-fork and post-fork.
5. Frontier calldata pricing (EIP-2028 disabled) — preserved; frame intrinsic uses its own token math.
6. txpool denylist behavior — extended, not weakened.
7. The 10 untracked junk files in the working tree — never committed.
8. `feat/focil-eip7805-phase-a` — never touched, merged, or rebased onto.

---

## 10. Testing Strategy

| Layer | Tests |
|---|---|
| Types | RLP encode/decode round-trips; all spec constraint asserts (mode/flag/target/value/atomic-batch rules, sig struct rules, `sig.msg` length rules, 2^64 total gas overflow); sig hash elision vectors |
| Crypto | secp256k1 vectors (v/r/s, low-s rejection, wrong signer); P256 vectors (low-s normalization note, signer=keccak(qx‖qy)[12:]); ARBITRARY structural checks |
| EVM | APPROVE: all scope/revert/halt paths, nonce increment, max_cost collection; introspection: every param id, OOB halts, ARBITRARY-only SIGDATACOPY; ORIGIN/GASPRICE in all 3 modes; default code VERIFY logic; expiry verifier (valid/expired/wrong-length); atomic batch unroll + skipped receipts; TSTORE discard between frames |
| State | Frame revert → approval context rollback; receipts per-frame status/gas; 7708 log emission |
| Settlement | Intrinsic/floor/max_gas vectors; refund math; payer refund never negative; fee cap rejection |
| Block/Consensus | Fork activation at epoch boundary; receiptsRoot with 0x06 receipts; XDC regression: epoch switch block, TRC21 tiers, XDCx special txs, block signers — all identical pre/post fork for non-0x06 |
| Txpool | 4 prefix shapes accept/reject; banned opcode traces; MAX_VERIFY_GAS; paymaster reservation accounting; replacement ±10%; revalidation on head change |
| RPC | JSON marshal/unmarshal; derived status |

---

## 11. Risks

| Risk | Impact | Mitigation |
|---|---|---|
| EIP-8141 is Draft — spec may change | Medium | Pin to current master commit in code comments; isolate spec-derived constants |
| XDPoS epoch-boundary activation mishap | High | Reuse proven fork-gate pattern; devnet first |
| Banned-opcode tracer bugs → DoS or false rejects | Medium | Extensive trace tests; conservative defaults |
| Receipt format breaks indexers/explorers | Medium | Document derived status; RPC compatibility notes |
| P256VERIFY implementation bug | High | Use RIP-7212 official test vectors; consider audited constant-time impl |
| 8037-later migration of `limits.state` gate | Low | Gate is a single validation assert; removal is trivial |

---

## 12. Decisions Requiring Your Approval

| # | Decision | Recommendation |
|---|---|---|
| AP-1 | Approve this plan (P0) | Approve |
| AP-2 | Adopt deviation register D-A…D-F | Approve |
| AP-3 | Fork gate: `EIP8141Block` (Option 1) vs Amsterdam-gated (Option 2) | Option 1 |
| AP-4 | Implement P256VERIFY (0x100) vs reject P256 scheme | Implement |
| AP-5 | EIP-7708 frame-scoped vs chain-wide | Frame-scoped |
| AP-6 | EIP-3651 for 0x06 only | Approve |
| AP-7 | Phase order P1→P6 as sequenced | Approve |

---

**STOP**: No code will be written until you approve this plan. G2 for EIP-8037 remains pending and untouched by this plan.
