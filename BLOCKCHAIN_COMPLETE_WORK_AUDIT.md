# BLOCKCHAIN_COMPLETE_WORK_AUDIT (first version)

Source repo `XinFinOrg/XDPoSChain`, base `2d30685b4`. Work window last ~3–4 months. Honest classification; no fabrication; upstream-by-others not ours; pending items marked.

## XDPoSChain / Geth (implementations/XDPoSChain)
- provenance `2d30685b4`; patch `eip8141-tracked.patch`; copied modified+new non-junk.
- EIP-8141 P1/P2.1/P2.2 + EIP-7951; state/VM/params; XDC preservation. (1) scoped-validated. No P2.3/P2.4.

## FOCIL / EIP-7805 (implementations/FOCIL)
- source `feat/focil-eip7805-phase-a`, `a19a2d306`, base `2d30685b4`; patch + snapshot + `PHASE_D_*`. Not merged. (1) per commit scope.

## EIP-8141 (implementations/EIP-8141)
P1; P2.1 (six opcodes 0xb0–0xb5; APPROVE defined-not-registered 0xaa); P2.2/P2.2.8 frame engine; transient+journal; dormancy; `rejectAllApproval`; test-only stub; atomic; expiry; default; D-A/D-B/D-D; spec 1/1a/1b/2/3; `EIP-8141-IMPLEMENTATION-PLAN.md`,`EIP8141-AUDIT-REPORT.md`,`EIP8141-P2.2.md`. PASS `gofmt/goimports/make all/make quick-test/make test/git diff --check`. No P2.3/P2.4.

## EIP-7951 (implementations/EIP-7951)
P256VERIFY 0x100; `contracts_p256*`; `eip7951_p256verify.json`; `crypto/p256.go`; `P256VerifyGas`; K1/P256 sig. (1).

## EIP-8037 (pending)
`XDPoSChain-eip8037-dev` branch `eip-8037-amsterdam`; `EIP8037_*`; not merged. (2)/(4). Not in this first push.

## XoneGo (references/XoneGo.md; pending source)
xone-rs; mixed-client XDPoS; startup/sync/consensus/peer; scripts/results; `xone-go-resource-optimization-plan.md`; `xone-go-deep-dive.md` empty. Source repo not confirmed. (3)/(4).

## Erigon (references/Erigon.md; benchmarks pending)
`erigon-xdc`,`erigon-xdc-xdpos3`; XDC; genesis; XDPoS; sync; storage; `sync-measure`; `erigon-mdbx-compact`; snapshot; Geth Snap comparison. **No validated numeric storage-reduction measurements found; not invented.** (4).

## Geth Snap Sync (references/Geth-Snap-Sync.md; pending safe logs)
`geth-snap-test`,`xdc-net2040-geth-snap`,`xdc-apothem-geth-snap-{test,corrected}`,`xdc-geth-exact`,`xdposchain-source-check`,Net2040 chain 2040,header sync,peer discovery,RLP/decoding fixes,storage,speed,config,`net2040-geth*.log`. (2)/(3)/(4). Source logs NOT copied (secrets scan).

## Other clients (references/Multi-Client.md; pending)
Reth(`reth-hegota-study`,`XDCIndia/reth`),Nethermind,Besu,XDCIndia Geth(`XDCIndia/go-ethereum`,`xdc-geth-exact`,`geth-snap-test`,geth1175,oldxdc),XDPoSChain. mixed-client,BlockSigner,XDPoS V1/V2,V1→V2,Apothem/bootnode,genesis/network,fee/gas/TRC21. (2)/(3)/(4).

## Source provenance (references/)
Recorded repo URL, branch, SHA, base, uncommitted/untracked, upstream version. Original repos unmodified; junk/backups/secrets/db/binaries excluded.

## Excluded
secrets/keys/tokens/.env/keystore/jwt/wallet; chaindata/backups/db; binaries; junk; `:`,`= p.read_text()`,`*.bak`,`tatus --short`,`deploy-experiment-validator`,etc. No unverified benchmarks. 

## Pending (subsequent commits)
full XoneGo source, Erigon numeric benchmarks + safe logs, Net2040 safe logs, EIP-8037 consolidation, Reth/Nethermind/Besu snapshots, full per-commit enumeration. **Not claimed complete.**

## Incremental update (this commit)
Recovered (safe docs): `docs/EIP-8037/*`,`docs/XoneGo/*`,`docs/Erigon/*`,`docs/Multi-Client/*`. `REMAINING_WORK.md`. XoneGo source + Erigon numeric evidence + safe Net2040 logs + full multi-client snapshots still pending (not claimed). Secrets/binary/db scan clean; `git diff --check` run.

## Recovery update (this commit)
- XoneGo: `XDCIndia/xOneGo` EXISTS but is **PRIVATE** + not local + destination PUBLIC => source NOT included; not claimed. Local actual client = **XoneRS** `XDCIndia/xOneRS`; recovered `xdc-node-net2040-xone-rs` scripts/config/genesis + `xOneRS` provenance; no XoneGo(Go) local source. 
- EIP-8037: `eip-8037-amsterdam`, HEAD=`2d30685b4`, commits_vs_base=0, **docs-only**; inventory added. Not merged; no P2.3/P2.4. Nethermind `docs/eip-8037-nethermind-validator-compatibility`. 
- Net2040: reproducible `net2040-genesis.json`,`clients.d`,`xone-rs`; safe logs not copied; no invented numbers. 
- Nethermind/Besu: no local source repo; recovered integration scripts + genesis (`nethermind.sh`,`besu.sh`,`start-besu.sh`,`genesis-besu.json`); binaries/db not included; not claiming source. 
- Reth Hegota: `HARDFORK-CHECKLIST`, patch + `network.rs` + provenance + `reth-xdc-bootnode-injection-bug`. 
- Erigon vs Geth Snap: **no validated XDC numeric measurements found; not fabricated.** `PHASE3-RUNTIME-TEST-RESULTS` (runtime, not storage); Erigon upstream `llms-full` numbers are upstream-mainnet docs, NOT our XDC measurement; `origin/feat/sync-measure-xdc20` not local.

## EIP-8037 correction + recovery
Also `xdcindia/feat/1536-amsterdam-eips{,-v2}` + `xdcindia/feat/1536-amsterdam-block-gate` on **XDCIndia/go-ethereum** (NOT XDPoSChain `eip-8037-amsterdam`): `core/eip8037_test.go`,`core/vm/eip8037_test.go`,`consensus/XDPoS/amsterdam_xdc_test.go`,`core/types/amsterdam_rlp_compat_test.go`,`params/amsterdam_block_test.go`,`consensus/misc/gaslimit.go`. Recovered `recovered/eip8037-xdcindia-geth/`. Honest: EIP-8037 **tests/config** present; full 2D-gas **implementation not separately extracted**; XDPoSChain `eip-8037-amsterdam` remains **docs-only, no commits**; not merged. (Corrects earlier blanket 'no EIP-8037 implementation'.)
