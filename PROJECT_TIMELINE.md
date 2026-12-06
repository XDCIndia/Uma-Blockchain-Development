# PROJECT_TIMELINE (verified; first version)

Window: last ~3–4 months (2026-08→2026-12). Dates from git. Upstream-by-others excluded.

- **XDPoSChain base** `2d30685b4` (2026-08-11) upstream/main @ `XinFinOrg/XDPoSChain`.
- **EIP-8037** `XDPoSChain-eip8037-dev` `eip-8037-amsterdam` base `2d30685b4` (~2026-11). Pending.
- **FOCIL / EIP-7805** `a19a2d306` `feat/focil-eip7805-phase-a` (2026-11-28) ours. 
- **EIP-8141** uncommitted P1/P2.1/P2.2 (+P2.2.8) on `feat/eip8141-frame-transactions` base `2d30685b4`; `EIP8141-P2.2.md`; P2.2.8 closeout PASS. No P2.3/P2.4.
- **EIP-7951/P256VERIFY** included.
- **XoneGo** mixed-client XDPoS (~2026-11); resource-opt plan (2026-11-17, read-only/awaiting approval). Pending source.
- **Erigon** `erigon-xdc` (~2026-07), `experiment/xdpos3-101`; storage/sync investigation; no numeric claim. 
- **Geth Snap Sync / Net2040 chain 2040** `geth-snap-test`, `xdc-net2040-geth-snap`, `xdc-apothem-geth-snap-*`, `xdc-geth-exact` (~2026-09–11); RLP/decoding fixes; logs. Pending safe log copy.
- **Reth/Nethermind/Besu/XDCIndia Geth** builds/mixed-client/XDPoS V1/V2 (~2026-09–11). Pending.
- **P2.2.8 final validation** (this session): gofmt/goimports, make all, make quick-test, make test, git diff --check PASS; no commit of source; consolidation first version pushed here.

- **Incremental update (this commit)**: recovered EIP-8037 design/G1 + porting-matrix + transaction-map; XoneGo resource plan (empty deep-dive); Erigon optimizing-storage + disk-sizes + mdbx-compact; multi-client comparison; `REMAINING_WORK.md`. No new benchmarks; no source modifications.

- **Recovery update**: XoneGo private/not-local (not public-pushed); XoneRS + Net2040-xone + Net2040 reproducible configs; Nethermind/Besu scripts; Reth Hegota checklist; EIP-8037 inventory; Erigon runtime results; no numeric storage claim.
