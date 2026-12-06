# Phase D — FOCIL Consensus Integration: Final Detailed Design

**Branch:** `feat/focil-eip7805-phase-a`
**Status:** Awaiting approval — do NOT modify consensus-critical code yet.
**Scope:** VoteWithIL generation, separate pools, QuorumCertWithIL, deterministic IL aggregation, ExtraFields_v3, header validation, fork activation.

---

## 1. VoteWithIL Generation and Signing

### Existing Implementation

- `types.Vote` (core/types/consensus_v2.go:29-65) — has `ProposedBlockInfo`, `Signature`, `GapNumber`, `signer`.
- `types.VoteWithIL` (core/types/inclusion_list.go:301-318) — embeds `Vote` + `ILSummaryHash`.
- `sendVote()` (engine_v2/vote.go:20-61) — generates `VoteSigHash`, signs, broadcasts via `broadcastToBftChannel`.
- `VoteWithILSigHash()` (core/types/inclusion_list.go, added Phase C groundwork) — signature hash over `(ProposedBlockInfo, GapNumber, ILSummaryHash)`.

### Missing Functionality

- `sendVoteWithIL()` — generate and broadcast VoteWithIL when FOCIL is active.
- Fork-aware vote type selection in `ProposedBlockHandler`.
- IL summary hash computation before voting.

### Exact Functions and Files Requiring Changes

| File | Function | Change |
|------|----------|--------|
| `engine_v2/vote.go` | `sendVote()` | Add FOCIL branch: if `IsFOCIL(blockInfo.Number)`, call `sendVoteWithIL()` instead. |
| `engine_v2/vote.go` | NEW: `sendVoteWithIL()` | Compute IL summary, sign `VoteWithILSigHash`, broadcast `*types.VoteWithIL`. |
| `engine_v2/engine.go` | `ProposedBlockHandler()` | After `verifyVotingRule`, check `IsFOCIL` to decide vote type. |

### Proposed Data Flow

```
ProposedBlockHandler verifies block
  → verifyVotingRule passes
  → if IsFOCIL(header.Number):
       → ComputeCanonicalILSummary(round, parentHash)
       → sendVoteWithIL(blockInfo, ilSummaryHash)
            → sign VoteWithILSigHash(ProposedBlockInfo, GapNumber, ILSummaryHash)
            → voteWithILHandler(chain, voteWithIL)  [local processing]
            → broadcastToBftChannel(voteWithIL)
    else:
       → sendVote(blockInfo) [legacy path unchanged]
```

### Consensus Safety Risks

- **Risk:** Validator signs VoteWithIL without valid IL summary → QC binds to invalid IL set.
  **Mitigation:** `ComputeCanonicalILSummary` must be deterministic and validated before signing.
- **Risk:** Mixing Vote and VoteWithIL in same round → ambiguous QC.
  **Mitigation:** Strict separation: after `IsFOCIL`, ONLY VoteWithIL is accepted. Legacy Vote is dropped.

### Required Tests

- `TestSendVoteWithIL_FOCILActive` — verify correct signature and broadcast.
- `TestSendVoteWithIL_LegacyFallback` — verify legacy Vote path before fork.
- `TestSendVoteWithIL_NonCommittee` — verify non-committee node cannot sign.

---

## 2. Separate Vote Pool and Anti-Equivocation Rules

### Existing Implementation

- `votePool *utils.Pool` (engine.go:65) — stores `*types.Vote`.
- `voteHandler()` (vote.go:63-125) — adds Vote to pool, checks threshold, calls `onVotePoolThresholdReached`.
- `ForensicsProcessor.DetectEquivocationInVotePool()` — detects same signer voting for different blocks.
- `voteWithILPool *utils.Pool` (engine.go:66, Phase D groundwork) — added but unused.

### Missing Functionality

- `voteWithILHandler()` — process VoteWithIL, add to `voteWithILPool`.
- Anti-equivocation: prevent validator from signing both Vote and VoteWithIL for same round.
- Anti-equivocation: detect conflicting `ILSummaryHash` from same validator.

### Exact Functions and Files Requiring Changes

| File | Function | Change |
|------|----------|--------|
| `engine_v2/vote.go` | NEW: `voteWithILHandler()` | Parallel to `voteHandler()`: round check, pool add, threshold check, call `onVoteWithILPoolThresholdReached`. |
| `engine_v2/vote.go` | NEW: `onVoteWithILPoolThresholdReached()` | Generate `QuorumCertWithIL` when threshold reached. |
| `engine_v2/vote.go` | NEW: `verifyVoteWithILs()` | Verify VoteWithIL signatures against masternodes. |
| `engine_v2/vote.go` | NEW: `hygieneVoteWithILPool()` | Clean old VoteWithIL entries (round > currentRound + 10). |
| `engine_v2/engine.go` | `periodicJob()` | Add `hygieneVoteWithILPool()`. |
| `engine_v2/engine.go` | `setNewRound()` | Clear `voteWithILPool` and `currentRoundILs`. |

### Proposed Data Flow

```
VoteWithIL received
  → VerifyVoteWithILMessage (signature, round)
  → voteWithILHandler
       → Round check: vote.Round == currentRound or currentRound+1
       → Anti-equivocation check:
            - Has this signer sent Vote (legacy) for this round? → REJECT
            - Has this signer sent VoteWithIL with different ILSummaryHash? → REJECT + forensics
       → voteWithILPool.Add(vote)
       → ForensicsProcessor.DetectEquivocationInVoteWithILPool(vote, voteWithILPool)
       → If pool size >= threshold:
            → verifyVoteWithILs (re-verify all signatures)
            → onVoteWithILPoolThresholdReached
                 → Collect valid signatures
                 → Generate QuorumCertWithIL
                 → processQCWithIL
```

### Consensus Safety Risks

- **Risk:** Validator sends both Vote and VoteWithIL → double-counting toward QC.
  **Mitigation:** Track `highestVotedRound` per type. After FOCIL, reject legacy Vote entirely.
- **Risk:** Same validator sends VoteWithIL with different IL summary hashes → equivocation.
  **Mitigation:** Pool keyed by `(round, signer)` — detect and reject, report to forensics.
- **Risk:** Pool flooding with invalid VoteWithIL.
  **Mitigation:** Signature verification before pool add.

### Required Tests

- `TestVoteWithILPool_AntiEquivocation` — same signer, different IL hash → reject.
- `TestVoteWithILPool_DuplicateVote` — same signer, same IL hash → idempotent accept.
- `TestVoteWithILPool_MixedVoteTypes` — legacy Vote after FOCIL → reject.
- `TestVoteWithILPool_Threshold` — threshold reached → QC generated.

---

## 3. QuorumCertWithIL Generation and Verification

### Existing Implementation

- `types.QuorumCert` (core/types/consensus_v2.go) — `ProposedBlockInfo`, `Signatures`, `GapNumber`.
- `types.QuorumCertWithIL` (core/types/inclusion_list.go:322-354) — embeds `QuorumCert` + `ILSummaryHash`.
- `onVotePoolThresholdReached()` (vote.go:178-227) — collects signatures, generates QC.
- `verifyQC()` (engine.go:903-990) — verifies QC signatures and gap number.
- `processQC()` (engine.go:993-1030) — updates `highestQuorumCert`, `lockQuorumCert`, commits blocks.

### Missing Functionality

- `onVoteWithILPoolThresholdReached()` — generate `QuorumCertWithIL`.
- `verifyQCWithIL()` — verify `QuorumCertWithIL` including IL summary hash consistency.
- `processQCWithIL()` — process `QuorumCertWithIL`, update state.

### Exact Functions and Files Requiring Changes

| File | Function | Change |
|------|----------|--------|
| `engine_v2/vote.go` | NEW: `onVoteWithILPoolThresholdReached()` | Collect VoteWithIL signatures, generate `QuorumCertWithIL`. |
| `engine_v2/engine.go` | NEW: `verifyQCWithIL()` | Verify QC signatures + verify `ILSummaryHash` matches canonical aggregation. |
| `engine_v2/engine.go` | NEW: `processQCWithIL()` | Update `highestQuorumCert`/`lockQuorumCert` with `QuorumCertWithIL`. |
| `engine_v2/engine.go` | `getExtraFields()` | Support decoding `ExtraFields_v3` (returns `QuorumCertWithIL`). |
| `engine_v2/verifyHeader.go` | `verifyHeader()` | Use `verifyQCWithIL` for FOCIL-active blocks. |

### Proposed Data Flow

```
onVoteWithILPoolThresholdReached
  → Collect valid VoteWithIL signatures
  → Compute canonical ILSummaryHash from currentRoundILs
  → quorumCertWithIL = &QuorumCertWithIL{
       QuorumCert: {ProposedBlockInfo, Signatures, GapNumber},
       ILSummaryHash: canonicalILSummaryHash,
    }
  → processQCWithIL(chain, quorumCertWithIL)
       → Update highestQuorumCert/lockQuorumCert
       → commitBlocks (if round continuous)
       → setNewRound(round+1)
```

### Consensus Safety Risks

- **Risk:** QC binds to wrong IL summary hash.
  **Mitigation:** `ILSummaryHash` MUST be computed via `ComputeCanonicalILSummary()` from `currentRoundILs`, not from vote messages.
- **Risk:** `QuorumCertWithIL` verification accepts mismatched IL hash.
  **Mitigation:** `verifyQCWithIL` recomputes canonical hash from block's IL set and compares.

### Required Tests

- `TestQuorumCertWithIL_Generation` — valid generation from pool.
- `TestQuorumCertWithIL_Verification` — valid QC passes, tampered IL hash fails.
- `TestQuorumCertWithIL_GapNumber` — gap number validation.

---

## 4. Deterministic Inclusion-List Aggregation

### Existing Implementation

- `types.ILSummaryHashV2()` (core/types/inclusion_list.go:174-232) — canonical hash over sorted `(signer, contentHash)` pairs.
- `types.AuthenticatedILSummaryHashV2()` (core/types/inclusion_list.go:59-162) — verifies signatures, detects equivocation, computes hash.
- `engine_v2/inclusion_list.go` — `GetILCommittee()`, `GetCommitteeSeed()`, `VerifyILCommittee()`.
- `currentRoundILs map[common.Hash]*types.SignedInclusionList` (engine.go:78, Phase D groundwork).

### Missing Functionality

- `ComputeCanonicalILSummary()` — deterministic aggregation from `currentRoundILs`.
- `InclusionListHandler()` — currently a stub (Phase C groundwork), needs to add ILs to `currentRoundILs`.

### Exact Functions and Files Requiring Changes

| File | Function | Change |
|------|----------|--------|
| `engine_v2/engine.go` | `InclusionListHandler()` | Add verified IL to `currentRoundILs`. |
| `engine_v2/inclusion_list.go` | NEW: `ComputeCanonicalILSummary(round, parentHash)` | Deterministic aggregation: filter valid committee ILs, detect equivocation, return `ILSummaryHashV2`. |
| `engine_v2/engine.go` | `setNewRound()` | Clear `currentRoundILs`. |

### How Validators Independently Derive the Same Canonical IL Summary

**Critical Design Point:** Different nodes may receive different subsets of ILs at different times. The canonical summary must be **deterministic** and **independent of message arrival order**.

**Solution: Committee-Based Deterministic Selection**

1. **Committee Selection:** At round start, ALL validators compute the same IL committee via `GetILCommittee(round, epochSeed, masternodes)` — deterministic seeded selection.

2. **IL Collection Window:** Each committee member broadcasts ONE `SignedInclusionList` for the round. Non-committee ILs are ignored.

3. **Equivocation Exclusion:** If a committee member sends multiple ILs with different content, ALL their ILs are excluded (deterministic rule from `ILSummaryHashV2`).

4. **Canonical Aggregation:**
   ```
   ComputeCanonicalILSummary(round, parentHash):
       committee = GetILCommittee(round, epochSeed, masternodes)
       validILs = []
       for each member in committee:
           if member has exactly ONE IL in currentRoundILs:
               validILs.append(IL)
           else if member has MULTIPLE ILs with different content:
               // Equivocation: exclude all
               continue
       return ILSummaryHashV2(round, parentHash, validILs)
   ```

5. **Determinism Guarantee:**
   - Committee selection is deterministic (seeded by round + epoch).
   - Equivocation exclusion is deterministic (same signer, different content = exclude all).
   - Hash computation is order-independent (sorted by signer address).
   - **Late ILs:** If a validator hasn't received all ILs when computing the summary, they compute a DIFFERENT hash. This is safe because:
     - The PROPOSER includes the full `[]*SignedInclusionList` in the block.
     - Validators verify the proposed block's IL set matches `ILSummaryHashV2`.
     - QC only forms when ≥2/3 validators agree on the block (and thus the IL set).

**Key Insight:** The IL summary is NOT computed from local pool state for QC generation. It is computed from the PROPOSED BLOCK's included IL set. Local pool is only for tracking and equivocation detection.

### Proposed Data Flow

```
Round starts
  → Committee members create and broadcast SignedInclusionList
  → All nodes: InclusionListHandler adds verified ILs to currentRoundILs
  → Proposer creates block:
       → ComputeCanonicalILSummary from currentRoundILs
       → Include []*SignedInclusionList in block body
       → Include ILSummaryHash in ExtraFields_v3
  → Validators verify block:
       → Recompute ILSummaryHashV2 from block's included ILs
       → Compare with ExtraFields_v3.ILSummaryHash
       → Verify each IL signature and committee membership
       → If valid, vote with VoteWithIL{ILSummaryHash}
```

### Consensus Safety Risks

- **Risk:** Proposer includes invalid ILs or omits valid ones.
  **Mitigation:** Validators reject block if recomputed hash ≠ proposed hash.
- **Risk:** Different validators have different `currentRoundILs` → different local summaries.
  **Mitigation:** Local summary is NOT used for consensus. Only block-included IL set matters.

### Required Tests

- `TestComputeCanonicalILSummary_Deterministic` — same input, same hash regardless of order.
- `TestComputeCanonicalILSummary_Equivocation` — equivocator excluded.
- `TestComputeCanonicalILSummary_LateIL` — late IL doesn't change canonical hash (already committed).

---

## 5. ExtraFields_v3 Block Proposal Integration

### Existing Implementation

- `types.ExtraFields_v2` — `Round`, `QuorumCert`.
- `types.ExtraFields_v3` (core/types/inclusion_list.go:356-388) — `Round`, `QuorumCert *QuorumCertWithIL`.
- `getExtraFields()` (utils.go:244-262) — decodes `ExtraFields_v2` only.
- `Prepare()` (engine.go:337-430) — creates `ExtraFields_v2` in header.

### Missing Functionality

- `Prepare()` FOCIL branch: create `ExtraFields_v3` when `IsFOCIL(header.Number)`.
- `getExtraFields()` support for `ExtraFields_v3`.
- Block body storage for `[]*SignedInclusionList`.

### Exact Functions and Files Requiring Changes

| File | Function | Change |
|------|----------|--------|
| `engine_v2/engine.go` | `Prepare()` | If `IsFOCIL(header.Number)`: create `ExtraFields_v3` with `QuorumCertWithIL`. |
| `engine_v2/utils.go` | `getExtraFields()` | Detect version byte: 2 → `ExtraFields_v2`, 3 → `ExtraFields_v3`. Return appropriate QC type. |
| `engine_v2/engine.go` | `Finalize()` | Store `[]*SignedInclusionList` in block body (or reference via hash). |
| `core/types/block.go` | Block struct | Add field for `InclusionLists []*SignedInclusionList` (optional, for FOCIL blocks). |

### Proposed Data Flow

```
Prepare (FOCIL-active block)
  → currentRound = x.currentRound
  → highestQC = x.highestQuorumCert (may be QuorumCertWithIL)
  → if IsFOCIL(header.Number):
       → ilSummary = ComputeCanonicalILSummary(currentRound, header.ParentHash)
       → qcWithIL = &QuorumCertWithIL{QuorumCert: highestQC, ILSummaryHash: ilSummary}
       → extra = ExtraFields_v3{Round: currentRound, QuorumCert: qcWithIL}
    else:
       → extra = ExtraFields_v2{Round: currentRound, QuorumCert: highestQC}
  → header.Extra = extra.EncodeToBytes()
```

### Consensus Safety Risks

- **Risk:** ExtraFields_v3 not backward compatible → old nodes reject new blocks.
  **Mitigation:** Version byte distinguishes v2/v3. Old nodes only see v2 (before FOCIL activation).
- **Risk:** `QuorumCertWithIL` type breaks RLP of existing structures.
  **Mitigation:** `ExtraFields_v3` uses version byte 3, separate decode path.

### Required Tests

- `TestPrepare_ExtraFields_v3` — FOCIL block has version 3 extra.
- `TestPrepare_LegacyExtraFields_v2` — pre-FOCIL block has version 2 extra.
- `TestGetExtraFields_v3` — decode version 3 correctly.

---

## 6. Header and Block Validation

### Existing Implementation

- `verifyHeader()` (verifyHeader.go:20-208) — validates QC, round, proposer, masternodes.
- `verifyQC()` (engine.go:903-990) — verifies QC signatures, gap number.

### Missing Functionality

- `verifyHeader()` FOCIL branch: verify `QuorumCertWithIL` and IL summary.
- `verifyQCWithIL()` — verify QC signatures + IL summary hash consistency.
- Block body validation: verify included ILs match `ILSummaryHash`.

### Exact Functions and Files Requiring Changes

| File | Function | Change |
|------|----------|--------|
| `engine_v2/verifyHeader.go` | `verifyHeader()` | After `getExtraFields`, if FOCIL-active: call `verifyQCWithIL` instead of `verifyQC`. Verify block's IL set matches `ILSummaryHash`. |
| `engine_v2/engine.go` | NEW: `verifyQCWithIL()` | Verify `QuorumCertWithIL`: signatures + recompute `ILSummaryHashV2` from block's ILs and compare. |
| `engine_v2/engine.go` | NEW: `VerifyBlockILs()` | Verify each included IL: signature, committee membership, round, parent hash. |

### Proposed Data Flow

```
verifyHeader (FOCIL-active block)
  → getExtraFields → detects ExtraFields_v3
  → verifyQCWithIL(quorumCertWithIL, blockILs)
       → Verify QC signatures (same as verifyQC)
       → Recompute ILSummaryHashV2(round, parentHash, blockILs)
       → Compare with quorumCertWithIL.ILSummaryHash
       → If mismatch → REJECT
  → VerifyBlockILs(blockILs)
       → Each IL: verify signature, committee membership, round, parentHash
  → Continue with existing validation (proposer, timestamp, etc.)
```

### Consensus Safety Risks

- **Risk:** Block includes invalid ILs but valid QC.
  **Mitigation:** `verifyQCWithIL` recomputes hash from block's actual ILs — any invalid IL changes the hash.
- **Risk:** `ILSummaryHash` in ExtraFields_v3 doesn't match block's ILs.
  **Mitigation:** Direct comparison in `verifyQCWithIL`.

### Required Tests

- `TestVerifyHeader_FOCIL_Valid` — valid FOCIL block passes.
- `TestVerifyHeader_FOCIL_InvalidIL` — block with invalid IL fails.
- `TestVerifyHeader_FOCIL_MismatchedHash` — ExtraFields_v3.ILSummaryHash ≠ recomputed hash → fail.

---

## 7. FOCIL Fork Activation and Legacy Compatibility

### Existing Implementation

- `params/config_forks.go` — `IsFOCIL(blockNumber)` checks if FOCIL is active.
- `ProtocolVersion` — xdpos3 (101) indicates FOCIL wire support.
- `Handshake()` (peer.go) — fork-aware capability negotiation (Phase C fix).

### Missing Functionality

- Engine-level fork check: `IsFOCIL` used consistently across vote/propose/verify paths.
- Activation block handling: first FOCIL block transition.
- Capability negotiation verification for peers at different chain heights.

### Exact Functions and Files Requiring Changes

| File | Function | Change |
|------|----------|--------|
| `engine_v2/vote.go` | `sendVote()` | Add `if !IsFOCIL(...)` guard for legacy path. |
| `engine_v2/vote.go` | `voteHandler()` | Add `if IsFOCIL(...)` guard: reject legacy Vote. |
| `engine_v2/engine.go` | `ProposedBlockHandler()` | Select vote type based on `IsFOCIL`. |
| `engine_v2/verifyHeader.go` | `verifyHeader()` | Select QC verification based on `IsFOCIL`. |
| `params/config_forks.go` | `IsFOCIL()` | Ensure consistent block-number check. |

### Capability Negotiation Verification for Peers at Different Heights

**Scenario:** Node A at block 100 (pre-FOCIL), Node B at block 200 (post-FOCIL).

- **Node A connects to Node B:**
  - Node A's `ourCapabilities` = 0 (not past FOCIL).
  - Node B's protocol version = xdpos3 (if negotiated).
  - Effective capability = `0 & CapabilityFOCIL` = 0.
  - **Result:** FOCIL disabled for this peer connection.

- **Node B connects to Node A:**
  - Node B's `ourCapabilities` = `CapabilityFOCIL` (past FOCIL).
  - Node A's protocol version = xdpos2 (legacy).
  - Effective capability = `CapabilityFOCIL & 0` = 0.
  - **Result:** FOCIL disabled for this peer connection.

- **Both nodes past FOCIL:**
  - Both have `CapabilityFOCIL`, both xdpos3.
  - Effective = `CapabilityFOCIL & CapabilityFOCIL` = `CapabilityFOCIL`.
  - **Result:** FOCIL enabled.

**Safety:** Nodes at different heights cannot use FOCIL with each other. This is correct — they are on different consensus rules.

### Proposed Data Flow

```
Block N (pre-FOCIL):
  → ExtraFields_v2, legacy Vote, no IL validation

Block F (first FOCIL block, F = FOCIL activation block):
  → ExtraFields_v3 with QuorumCertWithIL
  → VoteWithIL only
  → IL validation active

Block F+1 and beyond:
  → Same as Block F
```

### Consensus Safety Risks

- **Risk:** FOCIL activates mid-epoch, committee selection inconsistent.
  **Mitigation:** `GetILCommittee` uses epoch seed, not block number. Committee is stable within epoch.
- **Risk:** Old binary sees ExtraFields_v3 → decode error → chain split.
  **Mitigation:** This is a hard fork. Old binaries must upgrade.

### Required Tests

- `TestFOCILActivation_FirstBlock` — first FOCIL block valid.
- `TestFOCILActivation_LegacyVoteRejected` — legacy Vote after activation rejected.
- `TestFOCILActivation_CapabilityNegotiation` — peers at different heights negotiate correctly.

---

## Summary of All Changes

### New Functions (12)

| Function | File | Purpose |
|----------|------|---------|
| `sendVoteWithIL()` | `engine_v2/vote.go` | Generate and broadcast VoteWithIL |
| `voteWithILHandler()` | `engine_v2/vote.go` | Process incoming VoteWithIL |
| `onVoteWithILPoolThresholdReached()` | `engine_v2/vote.go` | Generate QuorumCertWithIL |
| `verifyVoteWithILs()` | `engine_v2/vote.go` | Batch verify VoteWithIL signatures |
| `hygieneVoteWithILPool()` | `engine_v2/vote.go` | Clean old VoteWithIL entries |
| `ComputeCanonicalILSummary()` | `engine_v2/inclusion_list.go` | Deterministic IL aggregation |
| `verifyQCWithIL()` | `engine_v2/engine.go` | Verify QuorumCertWithIL |
| `processQCWithIL()` | `engine_v2/engine.go` | Process QuorumCertWithIL |
| `VerifyBlockILs()` | `engine_v2/engine.go` | Validate block's IL set |

### Modified Functions (10)

| Function | File | Change |
|----------|------|--------|
| `sendVote()` | `engine_v2/vote.go` | FOCIL branch |
| `voteHandler()` | `engine_v2/vote.go` | Reject legacy Vote after FOCIL |
| `ProposedBlockHandler()` | `engine_v2/engine.go` | Select vote type |
| `Prepare()` | `engine_v2/engine.go` | ExtraFields_v3 support |
| `getExtraFields()` | `engine_v2/utils.go` | Version-aware decode |
| `verifyHeader()` | `engine_v2/verifyHeader.go` | FOCIL validation branch |
| `setNewRound()` | `engine_v2/engine.go` | Clear FOCIL state |
| `periodicJob()` | `engine_v2/engine.go` | Add hygiene |
| `InclusionListHandler()` | `engine_v2/engine.go` | Add to currentRoundILs |
| `Finalize()` | `engine_v2/engine.go` | Store ILs in block |

---

## Approval Checklist

Before implementation, please confirm:

1. **Vote type selection:** After `IsFOCIL`, ONLY VoteWithIL is valid. Legacy Vote is rejected. ✓
2. **IL summary source:** Canonical summary is computed from the PROPOSED BLOCK's included IL set, not from local pool state. ✓
3. **ExtraFields versioning:** v2 before FOCIL, v3 after. Version byte distinguishes. ✓
4. **QC verification:** `verifyQCWithIL` recomputes IL hash from block and compares with QC's `ILSummaryHash`. ✓
5. **Anti-equivocation:** Same signer + different IL hash = reject + forensics. ✓
6. **Committee selection:** `GetILCommittee` is deterministic and stable within epoch. ✓

**Awaiting your approval to proceed with Phase D implementation.**
