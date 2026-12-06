# REMAINING_WORK (honest; nothing fabricated)

First version `83853c2` + this incremental update. Pending; not claimed complete. Originals untouched.

- **XoneGo**: source repo not fully confirmed (xone-rs binary + `xone-snap-test/xOneRS` + `xdc-node-net2040-xone-rs` + `xdc-node-net2040-xone-rs/xone-rs`); recovered `xone-go-resource-optimization-plan.md` (read-only/awaiting-approval); `xone-go-deep-dive.md` EMPTY; sync/mint not numerically verified. Need actual XoneGo source + safe logs.
- **Erigon**: recovered `optimizing-storage.md`, `disk-sizes.json`, `erigon-mdbx-compact`. **Storage-reduction vs Geth Snap Sync: no validated numeric measurements; `sync-measure.sh` exists not run; not invented.** Need measured disk/sync + hardware/config/sync-mode + safe logs. `erigon-xdc-xdpos3` snapshot pending.
- **EIP-8037**: recovered `DESIGN.md`,`DESIGN-REVIEW.md`,`G1-FINAL-REVIEW.md`,`G1-READINESS.md`,`NEXT-STEPS.md`,`EIP8037_PORTING_MATRIX.md`,`XDPoSChain-transaction-map.md`. `XDPoSChain-eip8037-dev` `eip-8037-amsterdam`. **Not merged; no P2.3/P2.4 impact; separate.** Full source snapshot pending.
- **Multi-client**: recovered client comparison docs. Reth/Nethermind/Besu/XDCIndia-Geth full snapshots + safe results pending. BlockSigner/XDPoS V1→V2 evidence pending.
- **Geth Snap Sync/Net2040**: `geth-snap-test`,`xdc-net2040-geth-snap`,`xdc-apothem-geth-snap-*`,`xdc-geth-exact`, chain 2040; RLP/decoding; **safe logs not copied (secrets); no numbers.** Pending safe evidence.
- **FOCIL**: complete in first version; no further.
- **XDPoSChain/EIP-8141/EIP-7951**: complete scoped; no P2.3/P2.4.
- **Security**: re-scan; exclude secrets/keys/tokens/.env/keystore/jwt/chaindata/backups/db/binaries/junk; no unverified benchmarks.

## Actual recovered source (this push)
`recovered/<project>/`: PROVENANCE + `uncommitted-tracked.patch`/`staged.patch` + copied modified/untracked non-junk non-secret files for geth-snap-test, xdc-geth-exact, erigon-xdc, erigon-xdc-xdpos3, reth-hegota-study, XDPoSChain-eip8037-dev; `recovered/XoneRS-src` (tracked `xOneRS` source; `conformance/vectors` trimmed); `recovered/XoneRS`. 
- **XoneGo (Go): NOT found**; actual client is **XoneRS** (`XDCIndia/xOneRS`, `xone-rs`); not claiming XoneGo source. 
- **EIP-8037: docs only; NO implementation commits** on `eip-8037-amsterdam` (`HEAD=2d30685b4`); not merged; no P2.3/P2.4. 
- **Erigon storage: no validated numeric measurements.** Reth/Nethermind/Besu: no local uncommitted source recovered here; see `XDCIndia/ItWorksinMyLocal` refs + `references/Multi-Client.md`.

## Security (Net2040 test validator)
`password.txt`/`address.txt` (test-Net2040 validator, NOT mainnet) briefly in public `2a88b6e`, removed `5d0fdab`, NOT in current tree. Public history retains it; **no force-push/history rewrite**. Password reuse=0 in working trees (`.git` excluded); active-on-chain not verifiable. **Manual: rotate/invalidate test validator password + re-key keystore offline; never re-add; no production/mainnet creds.**
