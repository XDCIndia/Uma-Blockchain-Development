# Uma Blockchain Development

Consolidated public record of XDC / XDPoSChain blockchain engineering work (last ~3–4 months). **First verified version.** Not a fork; original sources are referenced by repo + pinned revision and left untouched. No secrets, keys, binaries, databases, or unverified benchmarks.

## Status
- **XDPoSChain / Geth:** included (`implementations/XDPoSChain/`, full diff patch). Base `XinFinOrg/XDPoSChain@2d30685b4`.
- **EIP-8141 P1 / P2.1 / P2.2 / P2.2.8:** included (`implementations/EIP-8141/`, `implementations/XDPoSChain/`). `gofmt/goimports`, `make all`, `make quick-test`, `make test`, `git diff --check` PASS. **No P2.3 / P2.4.** `EIP-8141` dormant; no full-compliance claim (D-A/D-B/D-D).
- **EIP-7951 / P256VERIFY:** included (`implementations/EIP-7951/`). RIP-7212 `0x100`, gas `P256VerifyGas`.
- **FOCIL / EIP-7805:** included (`implementations/FOCIL/`, patch + snapshot). Source branch `feat/focil-eip7805-phase-a`, commit `a19a2d306`, base `2d30685b4`. Not merged; history via patch.
- **EIP-8037:** separate investigation (`~/projects/XDPoSChain-eip8037-dev`, `EIP8037_*`, `docs/eip-8037-*`); **not merged; pending consolidation.**
- **Geth Snap Sync / Net2040 (chain 2040):** investigated (`geth-snap-test`, `xdc-net2040-geth-snap`, `xdc-apothem-geth-snap-*`, `xdc-geth-exact`, RLP/decoding fixes, Net2040 logs). **Source refs in `references/Geth-Snap-Sync.md`; safe log/script consolidation pending. No invented numbers.**
- **XoneGo:** mixed-client XDPoS experiments + `xone-rs` + startup/sync/consensus/peer evidence; `xone-go-resource-optimization-plan.md`. **XoneGo source location not fully confirmed; pending.** See `references/XoneGo.md`.
- **Erigon:** `erigon-xdc`, `erigon-xdc-xdpos3`, XDC integration, genesis, XDPoS, sync/storage experiments, `sync-measure`, `erigon-mdbx-compact`, snapshot bootstrap. **Storage-reduction claim NOT numerically validated; no invented numbers.** See `references/Erigon.md`, `benchmarks/`.
- **Other clients:** Reth, Nethermind, Besu, XDCIndia Geth; mixed-client; BlockSigner; XDPoS V1/V2 + V1→V2; Apothem/bootnode; genesis/network; fee/gas/TRC21; `origin/*` refs. **Pending full consolidation.** See `references/Multi-Client.md`.
- **NOT original work:** upstream commits by other authors are not attributed to Uma.

## Structure
`implementations/{XDPoSChain,FOCIL,EIP-8141,EIP-7951}`, `clients/*`, `experiments/`, `benchmarks/`, `scripts/`, `test-results/`, `references/`, `docs/*`, `audit/`.
See `BLOCKCHAIN_COMPLETE_WORK_AUDIT.md`, `PROJECT_TIMELINE.md`.

## Build (XDPoSChain work)
Requires Go. Source pinned `2d30685b4` + apply `implementations/XDPoSChain/eip8141-tracked.patch`. Validation already PASS; re-run `gofmt -w`, `goimports -w`, `make all`, `make quick-test`, `make test`, `git diff --check` in `~/XDPoSChain`. FOCIL: apply `implementations/FOCIL/focil-eip7805.patch` on `2d30685b4`. **Do not implement P2.3/P2.4.**

## Safety
No credentials, private keys, tokens, `.env`, keystore, jwt, chaindata, backups, binaries, junk. Verify before any push.

## Recovered docs
EIP-8037, XoneGo, Erigon, Multi-Client, Geth-Snap-Sync; see `REMAINING_WORK.md`.
