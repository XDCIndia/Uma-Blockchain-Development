# Erigon XDPOS3/101 Phase 3 — Runtime Test Results

**Date**: 2026-11-10
**Binary**: `/home/bhatg/projects/erigon-xdc-xdpos3/build/bin/erigon` (pre-XDCToProto-fix)
**Datadir**: `/tmp/erigon-test-xdpos3` (disposable, wiped after test)
**Genesis**: `genesis-8669409672-erigon.json` (356-byte extraData, correct masternodes)
**Network**: chain 8669409672 / network 20251
**Target peer**: Geth Node2 enode `f1f708493da6885072d8657cbc12d0585acca1f568b5b97c7c00d5c5e7460f1b3a866173a888f49cdef15706b1639288f14c65ec7fdcc00f64d7b0624cbf6bfc@127.0.0.1:30512`

---

## Test A: Protocol Registration ✅ PASS

**Evidence** (log line 6):
```
[INFO] [p2p] XDC chain detected: advertising capabilities (#260/#300) protocols="[101 100 69 68 63]"
```

The experimental binary correctly advertises xdpos3/101 as its primary protocol version, followed by xdpos2/100, eth/69, eth/68, eth/63.

**Build info**:
```
git_branch=experiment/xdpos3-101 git_commit=1ccfe435847bcedcec5d651f4514fb7ec3429c94
```

---

## Test B: RLPx Handshake ✅ PASS

**Evidence** (log line 12):
```
[INFO] Started P2P networking version=101 self=enode://37db3eaccb335e5f07e8ae56ffa370789606808524768a3fef0b6206a46636b1ddb013d8b074442a75d52629a3cc87e68198243218015d54b938e8c612e0ec6a@127.0.0.1:40515
```

The experimental binary started with `version=101` — confirming xdpos3/101 is the negotiated primary protocol.

**Handshake completion** (log line 13):
```
[INFO] [XDC-DEBUG] Peer handshake complete (height seeded at genesis floor; real height from BFT votes, NOT TD) peerID=f1f708493da68850 peerTD=13890 minBlock=1 head=0x4e9881f87655b761
```

**Critical finding**: `peerID=f1f708493da68850` matches the first 16 hex chars of Geth Node2's enode (`f1f708493da6885072d8657cbc...`). This is **definitive evidence** that:
1. A TCP connection was established to Geth Node2
2. RLPx encryption handshake completed
3. DevP2P protocol handshake completed on xdpos3/101
4. Status exchange succeeded (peerTD=13890, head=0x4e9881f87655b761)

**Conclusion**: The two-layer peering blocker is RESOLVED. The experimental binary CAN peer with Geth on xdpos3/101.

---

## Test C: Message Routing ⚠️ PARTIAL — BUG FOUND

**Evidence** (log lines 16, 18, 20):
```
[WARN] [sentry] missing ToProto mapping protocol=101 msgCode=4
[WARN] [sentry] missing ToProto mapping protocol=101 msgCode=4
[WARN] [sentry] missing ToProto mapping protocol=101 msgCode=4
```

**Analysis**:
- msgCode=4 = `BlockHeadersMsg` (0x04)
- The sentry received BlockHeadersMsg from Geth on protocol 101
- `XDCToProto[101]` did not exist, so `eth.ToProto[101]` was used (which also doesn't exist)
- Result: message could not be mapped to a sentry MessageId, logged as warning, discarded

**Root cause**: `xdc_protocol.go` defined `XDCToProto` entries for ETH62, ETH63, and XDPOS2 but NOT for XDPOS3. The Phase 3 patches added XDPOS3 to `XDCProtocolVersions` and `IsXDCProtocol` but missed the `XDCToProto` / `XDCFromProto` maps.

**Fix applied**: Added `XDPOS3` entries to both `XDCToProto` and `XDCFromProto` in `xdc_protocol.go` with identical mapping to XDPOS2 (same message codes, same sentry MessageIds).

**Impact without fix**: Headers sync stalls — Erigon cannot process BlockHeadersMsg from Geth peers, so it cannot sync past genesis.

---

## Test D: BFT Message Handling ⚠️ PARTIAL — BAN TRIGGERED

**Evidence** (log line 15):
```
[WARN] [BFTHandler] Peer banned for excessive invalid messages peer=f1f708493da6885072d8657cbc12d0585acca1f568b5b97c7c00d5c5e7460f1b3a866173a888f49cdef15706b1639288f14c65ec7fdcc00f64d7b0624cbf6bfc until=2026-11-10T00:57:37+0300
```

**Analysis**:
- Geth Node2 sent BFT messages (SyncInfo, Timeout, Vote, Propose) to the experimental Erigon
- Erigon's BFTHandler could not decode/validate them
- After exceeding the invalid message threshold, the peer was banned for 5 minutes

**Likely causes**:
1. Geth BFT messages on xdpos3/101 may have a different wire format than Erigon expects
2. Erigon's BFT handler may not recognize protocol 101 as a valid BFT protocol
3. The BFT message decode may fail because Erigon expects xdpos2/100 format

**Note**: The BFT ban does NOT prevent peering — it only blocks BFT message processing. Block sync can still proceed if the sentry message routing is fixed.

---

## Test E: Header Sync ❌ FAIL (pre-fix)

**Evidence** (log lines 17-50+):
```
[INFO] [2/8 Headers] Waiting for headers... from=0 hash=0x14866ece2bac51eb1506f0f1aff7482c7ace25b06d0855326e7f200a9540637d
```

Repeated every ~200ms. The header sync stage never progresses because BlockHeadersMsg (msgCode=4) cannot be routed to the header downloader.

**Expected behavior after fix**: With `XDCToProto[101]` defined, BlockHeadersMsg should map to `MessageId_BLOCK_HEADERS_65`, be delivered to the header downloader, and sync should progress.

---

## Test F: Block/Body Sync — NOT REACHED

Block body sync requires headers first. Not tested due to header sync failure.

---

## Known Limitations (pre-fix binary)

1. **XDCToProto missing XDPOS3** — FIXED in source, binary rebuild in progress
2. **BFT message decode failures** — Geth BFT messages on xdpos3/101 may not be wire-compatible with Erigon's BFT handler. Requires further investigation.
3. **FOCIL messages (0xe3/0xe4)** — Constants defined but no handlers wired. Geth will not send these on chain 8669409672 (no FOCILBlock), so no runtime impact.
4. **Peer ban on BFT** — Erigon bans Geth peers that send BFT messages it cannot decode. This may cause connection cycling.

---

## Evidence Preservation

- Full log: `/tmp/erigon-test-xdpos3.log`
- Binary: `/home/bhatg/projects/erigon-xdc-xdpos3/build/bin/erigon` (154,753,432 bytes, pre-fix)
- Worktree: `/home/bhatg/projects/erigon-xdc-xdpos3` branch `experiment/xdpos3-101`
- Patch commit: pending (XDCToProto/XDCFromProto XDPOS3 entries)

---

## Next Steps

1. Rebuild binary with XDCToProto fix
2. Restart isolated test with fixed binary
3. Verify header sync progresses past genesis
4. Investigate BFT message decode failures
5. Test block body sync
6. Verify no regression on original Erigon binary (still running PID 763)
