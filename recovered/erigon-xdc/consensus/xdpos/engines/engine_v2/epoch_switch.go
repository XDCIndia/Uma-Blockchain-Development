// Copyright (c) 2018 XDPoSChain
// Ported from xdc-geth-pr5 to Erigon
// XDPoS V2 epoch switch handling

package engine_v2

import (
	"fmt"
	"math/big"
	"os"
	"sort"
	"sync"

	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/holiman/uint256"

	"github.com/erigontech/erigon/common"
	"github.com/erigontech/erigon/common/log/v3"
	"github.com/erigontech/erigon/consensus/xdpos/types"
	"github.com/erigontech/erigon/consensus/xdpos/utils"
	"github.com/erigontech/erigon/db/kv"
	"github.com/erigontech/erigon/execution/chain"
	"github.com/erigontech/erigon/execution/protocol/rules"
	etypes "github.com/erigontech/erigon/execution/types"
)

// Cache sizes for epoch switch information
const (
	InmemoryEpochSwitches    = 128 // Number of recent epoch switch infos to keep in memory
	InmemoryRound2EpochBlock = 900 // Number of round to epoch block mappings to cache
)

// epochDiagEnabled gates the env-controlled V2 epoch-switch diagnostic log
// (XDC_V2_EPOCH_DIAG=1). Off by default; pure observability, no behaviour change.
// Used to capture round-resolution at timeout-shifted boundaries when the V2
// reward path diverges from the legacy producer's state root.
var epochDiagEnabled = os.Getenv("XDC_V2_EPOCH_DIAG") == "1"

// XDPoS_v2 is the XDPoS 2.0 BFT consensus engine
type XDPoS_v2 struct {
	config *chain.XDPoSConfig
	db     kv.RwDB // Consensus database for snapshot persistence (#65)

	// Caches for epoch switch information
	epochSwitches        *lru.Cache[common.Hash, *types.EpochSwitchInfo]
	round2epochBlockInfo *lru.Cache[types.Round, *types.BlockInfo]
	snapshots            *lru.Cache[common.Hash, *SnapshotV2] // V2 gap-block snapshots (#65)

	// BFT state (protected by lock)
	currentRound       types.Round
	highestQuorumCert  *types.QuorumCert
	highestTimeoutCert *types.TimeoutCert
	lockQuorumCert     *types.QuorumCert
	highestCommitBlock *types.BlockInfo
	highestVotedRound  types.Round // tracks highest round where this node cast a vote (#76)

	// Message pools for Vote and Timeout collection (#38)
	votePool    *VotePool
	timeoutPool *TimeoutPool

	// Forensics subsystem (#72)
	forensics *Forensics

	// Timeout worker lifecycle (#73, #74)
	roundChangeCh chan types.Round // signals new round to timeoutWorker
	stopCh        chan struct{}    // closed to stop background goroutines
	isInitialised bool             // true after Initial() has run

	// producerRoundCh edge-triggers the block producer (node/eth/xdc_v1_producer.go)
	// on every round advance, mirroring canonical geth-XDC's setNewRound ->
	// newRoundCh (engine.go ~2751-2762). Without this the producer is
	// level-polled on a ~2s ticker reading currentRound asynchronously mutated
	// by advanceRound: by the time the poll observes round R, the network has
	// often already moved past it, so the proposal for R arrives late, R times
	// out, and the phase shift causes a persistent every-other-turn miss.
	// Buffered(1), non-blocking send (signalProducerRoundChange), coalescing —
	// a burst of advances collapses to a single pending signal — so this NEVER
	// blocks advanceRound / the BFT hot path. Separate from roundChangeCh
	// (single-consumer, owned by timeoutWorker) so adding this consumer does
	// not steal timeoutWorker's timer-reset signal.
	producerRoundCh chan struct{}

	// broadcastFn is the OUTBOUND BFT transport hook (#300). When the engine
	// produces a Vote / Timeout / SyncInfo it calls this fn, which the node
	// layer (backend.New) wires to eth.GlobalBFTHandler so the message is sent
	// to xdpos2/100 peers. nil on observer nodes / before wiring → broadcast is
	// a no-op (self-processing still happens). Mirrors geth-XDC's
	// broadcastToBftChannel → bfter dispatch (consensus/XDPoS/engines/engine_v2).
	broadcastMu sync.RWMutex
	broadcastFn func(msg interface{})

	// epochMN* is a persistent number-keyed index of the active masternode set,
	// seeded from header.Validators when each V2 epoch-switch header is verified.
	// It lets QC / creator resolution find a block's masternodes via a floor lookup
	// (greatest epoch-switch block <= N) WITHOUT walking the ancestor chain — which is
	// unreliable during header sync (download links get evicted, ancestors aren't yet
	// persisted, by-number lookups are empty). Unlike epochSwitches (hash-keyed LRU,
	// evictable), this retains the masternode set even after the header link is gone.
	// Mirrors geth's snapshot seeding from headers during sync (XDCIndia/go-ethereum #459).
	epochMNMu    sync.RWMutex
	epochMNNums  []uint64                    // epoch-switch block numbers, sorted ascending
	epochMNByNum map[uint64][]common.Address // epoch-switch block number -> active masternodes
	// (A) round-based index: epochNum (= GetSwitchEpoch + round/Epoch) -> active
	// masternodes, and -> epoch-switch block number. V2 epochs are 900 ROUNDS, not
	// blocks; with timeouts the round/block alignment drifts, so block-number resolution
	// returns the wrong epoch's set at boundaries (geth #220/#222). Resolving by the
	// block's/QC's round gives the set the proposer actually signed, so QC signatures
	// verify. Seeded from epoch-switch header.Validators (keyed by that header's round).
	epochMNByEpoch map[uint64][]common.Address // round-epoch -> masternodes
	epochMNEpochSw map[uint64]uint64           // round-epoch -> epoch-switch block number

	lock sync.RWMutex
}

// SeedEpochSwitchMasternodes records the active masternode set established by the V2
// epoch-switch header at block `number` with round `round` (its header.Validators).
// Idempotent. Seeds both the block-number index (legacy floor lookup) and the
// round-based index (epochNum = GetSwitchEpoch + round/Epoch). Called during header
// verification so subsequent blocks/QCs in the epoch resolve their masternode set
// without walking the ancestor chain.
func (x *XDPoS_v2) SeedEpochSwitchMasternodes(number uint64, round types.Round, mns []common.Address) {
	if len(mns) == 0 {
		return
	}
	x.epochMNMu.Lock()
	defer x.epochMNMu.Unlock()
	cp := make([]common.Address, len(mns))
	copy(cp, mns)

	// Block-number index (legacy).
	if x.epochMNByNum == nil {
		x.epochMNByNum = make(map[uint64][]common.Address)
	}
	if _, ok := x.epochMNByNum[number]; !ok {
		x.epochMNByNum[number] = cp
		i := sort.Search(len(x.epochMNNums), func(i int) bool { return x.epochMNNums[i] >= number })
		x.epochMNNums = append(x.epochMNNums, 0)
		copy(x.epochMNNums[i+1:], x.epochMNNums[i:])
		x.epochMNNums[i] = number
	}

	// Round-based index (A): key by epochNum derived from the round.
	if x.epochMNByEpoch == nil {
		x.epochMNByEpoch = make(map[uint64][]common.Address)
		x.epochMNEpochSw = make(map[uint64]uint64)
	}
	epochNum := x.GetSwitchEpoch() + uint64(round)/x.config.Epoch
	if _, ok := x.epochMNByEpoch[epochNum]; !ok {
		x.epochMNByEpoch[epochNum] = cp
		x.epochMNEpochSw[epochNum] = number
	}
}

// MasternodesForRound resolves the active masternode set (and the epoch-switch block
// number) for the V2 epoch containing `round`, from the round-based seed index. Returns
// (0, nil) if the governing epoch-switch header hasn't been seeded. This is the
// round-correct resolution the proposer used; QC signatures verify against it even when
// block-number resolution would pick the wrong epoch at timeout-shifted boundaries.
func (x *XDPoS_v2) MasternodesForRound(round types.Round) (uint64, []common.Address) {
	x.epochMNMu.RLock()
	defer x.epochMNMu.RUnlock()
	if x.epochMNByEpoch == nil {
		return 0, nil
	}
	epochNum := x.GetSwitchEpoch() + uint64(round)/x.config.Epoch
	mns := x.epochMNByEpoch[epochNum]
	if len(mns) == 0 {
		return 0, nil
	}
	return x.epochMNEpochSw[epochNum], mns
}

// epochSwitchForBlock returns the epoch-switch block number governing block n (the
// greatest seeded epoch-switch number <= n) and its masternode set, or (0,nil) if none.
func (x *XDPoS_v2) epochSwitchForBlock(n uint64) (uint64, []common.Address) {
	x.epochMNMu.RLock()
	defer x.epochMNMu.RUnlock()
	if len(x.epochMNNums) == 0 {
		return 0, nil
	}
	i := sort.Search(len(x.epochMNNums), func(i int) bool { return x.epochMNNums[i] > n }) - 1
	if i < 0 {
		return 0, nil
	}
	sw := x.epochMNNums[i]
	return sw, x.epochMNByNum[sw]
}

// epochInfoFromIndex synthesises an EpochSwitchInfo for header h from the seeded
// epoch-switch masternode index, when the normal ancestor-walk resolution is
// unavailable (header sync). Returns nil if the index has no governing entry for h.
func (x *XDPoS_v2) epochInfoFromIndex(h *etypes.Header, hash common.Hash) *types.EpochSwitchInfo {
	sw, mns := x.epochSwitchForBlock(h.Number.Uint64())
	if len(mns) == 0 {
		return nil
	}
	info := &types.EpochSwitchInfo{
		Masternodes:    mns,
		MasternodesLen: len(mns),
		EpochSwitchBlockInfo: &types.BlockInfo{
			Number: new(big.Int).SetUint64(sw),
			Round:  0,
		},
	}
	log.Info("[getEpochSwitchInfo] resolved masternodes via seeded epoch-switch index",
		"number", h.Number.Uint64(), "hash", hash.Hex()[:16],
		"epochSwitchNumber", sw, "masternodes", len(mns))
	return info
}

// NewXDPoS_v2 creates a new XDPoS V2 engine
func NewXDPoS_v2(config *chain.XDPoSConfig) (*XDPoS_v2, error) {
	return NewXDPoS_v2WithDB(config, nil)
}

// NewXDPoS_v2WithDB creates a new XDPoS V2 engine with a consensus DB for snapshot persistence (#65)
func NewXDPoS_v2WithDB(config *chain.XDPoSConfig, db kv.RwDB) (*XDPoS_v2, error) {
	epochSwitches, err := lru.New[common.Hash, *types.EpochSwitchInfo](InmemoryEpochSwitches)
	if err != nil {
		return nil, fmt.Errorf("failed to create epoch switches cache: %w", err)
	}

	round2epochBlockInfo, err := lru.New[types.Round, *types.BlockInfo](InmemoryRound2EpochBlock)
	if err != nil {
		return nil, fmt.Errorf("failed to create round2epoch cache: %w", err)
	}

	snapshots, err := initSnapshotsCache()
	if err != nil {
		return nil, fmt.Errorf("failed to create snapshots cache: %w", err)
	}

	return &XDPoS_v2{
		config:               config,
		db:                   db,
		epochSwitches:        epochSwitches,
		round2epochBlockInfo: round2epochBlockInfo,
		snapshots:            snapshots,
		forensics:            NewForensics(),
		roundChangeCh:        make(chan types.Round, 1),
		producerRoundCh:      make(chan struct{}, 1),
		stopCh:               make(chan struct{}),
	}, nil
}

// RoundChangeCh returns the producer-visible round-advance signal channel
// (buffered cap 1, coalescing). The V1/V2 block producer (node/eth/xdc_v1_producer.go)
// selects on this alongside its ~2s poll ticker so a round advance triggers an
// immediate propose attempt instead of waiting for the next poll (refs the
// every-other-turn proposer miss fix). Read-only from the caller's side —
// only advanceRound (via signalProducerRoundChange) ever sends on it.
func (x *XDPoS_v2) RoundChangeCh() <-chan struct{} {
	return x.producerRoundCh
}

// GetSwitchEpoch computes the switch epoch from switch block
func (x *XDPoS_v2) GetSwitchEpoch() uint64 {
	if x.config.V2 == nil || x.config.V2.SwitchBlock == nil {
		return 0
	}
	return x.config.V2.SwitchBlock.Uint64() / x.config.Epoch
}

// GetEpochSwitchInfo gets epoch switch info for a given header/hash.
//
// Phase-2 hardening (mirrors geth v155/v146):
//   - isEpochSwitch path: if masternodes are empty after GetExtraFields, falls back to
//     the DB snapshot seeded at the gap block by Phase 1 (UpdateSnapshotBySigners).
//   - Non-epoch-switch recursion: when the parent header is absent from DB (bulk sync),
//     synthesises epoch info from (A) header.Validators, then (B) the gap-block snapshot.
//   - No-empty-masternodes guard: returns an error instead of caching empty masternode data,
//     which would permanently poison the cache for all blocks in the epoch.
func (x *XDPoS_v2) GetEpochSwitchInfo(chain rules.ChainHeaderReader, header *etypes.Header, hash common.Hash) (*types.EpochSwitchInfo, error) {
	// Check cache first.
	// v146 FIX: validate cached entry — evict if masternodes are empty to prevent
	// permanently cached bad data during sync (mirrors geth getEpochSwitchInfoInner:1707-1713).
	if epochSwitchInfo, ok := x.epochSwitches.Get(hash); ok && epochSwitchInfo != nil {
		if len(epochSwitchInfo.Masternodes) > 0 {
			log.Debug("[getEpochSwitchInfo] cache hit",
				"number", epochSwitchInfo.EpochSwitchBlockInfo.Number,
				"hash", hash.Hex()[:16])
			return epochSwitchInfo, nil
		}
		// Cache hit with empty masternodes — evict and recompute.
		log.Warn("[getEpochSwitchInfo] cache hit returned empty masternodes, evicting and recomputing",
			"hash", hash.Hex()[:16], "epochSwitchNumber", epochSwitchInfo.EpochSwitchBlockInfo.Number)
		x.epochSwitches.Remove(hash)
	}

	h := header
	if h == nil {
		log.Debug("[getEpochSwitchInfo] header not provided, fetching by hash", "hash", hash.Hex()[:16])
		h = chain.GetHeaderByHash(hash)
		if h == nil {
			return nil, fmt.Errorf("[getEpochSwitchInfo] cannot find header from db hash %v", hash.Hex())
		}
	}

	isEpochSwitch, _, err := x.IsEpochSwitch(h)
	if err != nil {
		return nil, err
	}

	if isEpochSwitch {
		log.Debug("[getEpochSwitchInfo] header is epoch switch",
			"hash", hash.Hex()[:16],
			"number", h.Number.Uint64())

		// Handle genesis block (block 0) differently
		if h.Number.Uint64() == 0 {
			log.Debug("[getEpochSwitchInfo] block 0, init epoch differently")
			// Guard: ensure Extra is large enough to contain vanity + seal
			if len(h.Extra) < utils.ExtraVanity+utils.ExtraSeal {
				log.Warn("[getEpochSwitchInfo] genesis Extra too small, using empty masternodes",
					"extraLen", len(h.Extra),
					"needed", utils.ExtraVanity+utils.ExtraSeal)
				masternodes := []common.Address{}
				penalties := []common.Address{}
				standbynodes := []common.Address{}

				epochSwitchInfo := &types.EpochSwitchInfo{
					Penalties:      penalties,
					Standbynodes:   standbynodes,
					Masternodes:    masternodes,
					MasternodesLen: len(masternodes),
					EpochSwitchBlockInfo: &types.BlockInfo{
						Hash:   hash,
						Number: h.Number.ToBig(),
						Round:  0,
					},
				}
				x.epochSwitches.Add(hash, epochSwitchInfo)
				return epochSwitchInfo, nil
			}
			masternodes := utils.ExtractAddressFromBytes(h.Extra[utils.ExtraVanity : len(h.Extra)-utils.ExtraSeal])
			penalties := []common.Address{}
			standbynodes := []common.Address{}

			epochSwitchInfo := &types.EpochSwitchInfo{
				Penalties:      penalties,
				Standbynodes:   standbynodes,
				Masternodes:    masternodes,
				MasternodesLen: len(masternodes),
				EpochSwitchBlockInfo: &types.BlockInfo{
					Hash:   hash,
					Number: h.Number.ToBig(),
					Round:  0,
				},
			}
			x.epochSwitches.Add(hash, epochSwitchInfo)
			return epochSwitchInfo, nil
		}

		// V2 epoch-switch block: extract round, QC and masternodes from header.
		quorumCert, round, masternodes, err := x.GetExtraFields(h)
		if err != nil {
			log.Error("[getEpochSwitchInfo] get extra field error",
				"err", err,
				"number", h.Number.Uint64())
			return nil, err
		}

		// Phase-2 FIX: if masternodes are empty (Apothem V2 headers have empty Validators),
		// fall back to the gap-block snapshot seeded by Phase 1 (UpdateSnapshotBySigners).
		// Mirrors geth getEpochSwitchInfoInner:1792-1799.
		if len(masternodes) == 0 && x.config.V2 != nil && x.config.V2.SwitchBlock != nil &&
			h.Number.Uint64() > x.config.V2.SwitchBlock.Uint64() {
			if snap, snapErr := x.getSnapshot(chain, h.Number.Uint64(), false, nil); snapErr == nil && snap != nil && len(snap.NextEpochCandidates) > 0 {
				masternodes = snap.NextEpochCandidates
				log.Info("[getEpochSwitchInfo] masternodes recovered from gap-block snapshot",
					"number", h.Number.Uint64(), "hash", hash.Hex()[:16], "masternodes", len(masternodes))
			} else {
				log.Warn("[getEpochSwitchInfo] snapshot fallback empty or failed at epoch switch",
					"number", h.Number.Uint64(), "hash", hash.Hex()[:16], "snapErr", snapErr)
			}
		}

		// Walk-back fallback: snapshot unavailable (execution stage behind headers stage).
		// Find the most recent V2 epoch-switch header at or before this block that carries
		// non-empty header.Validators and use those masternodes directly.
		// Mirrors geth getEpochSwitchInfoInner → repairSnapshot → findEpochSwitchAtOrBefore
		// (engine.go:864-930, ~PR #536/#588). Required for Apothem bulk sync when execution
		// is far behind headers: gap-block snapshot not yet seeded → only the epoch-switch
		// header itself (already in the header DB) is the reliable source of truth.
		if len(masternodes) == 0 && x.config.V2 != nil && x.config.V2.SwitchBlock != nil &&
			h.Number.Uint64() > x.config.V2.SwitchBlock.Uint64() {
			esHeader := x.findEpochSwitchAtOrBefore(chain, h.Number.Uint64()-1, nil)
			if esHeader != nil && esHeader.Number.Uint64() > x.config.V2.SwitchBlock.Uint64() {
				walked := utils.ExtractAddressFromBytes(esHeader.Validators)
				if len(walked) > 0 {
					masternodes = walked
					log.Info("[getEpochSwitchInfo] masternodes recovered via DB walk-back to prior epoch switch",
						"number", h.Number.Uint64(), "hash", hash.Hex()[:16],
						"epochSwitchNumber", esHeader.Number.Uint64(), "masternodes", len(masternodes))
				}
			}
		}

		// v146 FIX: fail-fast if masternodes are still empty after all fallbacks.
		// Do NOT cache empty masternode data — permanently poisons the cache.
		// Mirrors geth getEpochSwitchInfoInner:1804-1806.
		if len(masternodes) == 0 {
			return nil, fmt.Errorf("[getEpochSwitchInfo] empty masternodes at epoch switch block %d (hash %s) — header.Validators empty and snapshot unavailable", h.Number.Uint64(), hash.Hex())
		}

		// Extract penalties from header.Penalties field (#59: use native XDPoS field)
		penalties := utils.ExtractAddressFromBytes(h.Penalties)

		standbynodes := []common.Address{}

		epochSwitchInfo := &types.EpochSwitchInfo{
			Penalties:      penalties,
			Standbynodes:   standbynodes,
			Masternodes:    masternodes,
			MasternodesLen: len(masternodes),
			EpochSwitchBlockInfo: &types.BlockInfo{
				Hash:   hash,
				Number: h.Number.ToBig(),
				Round:  round,
			},
		}

		// Set parent epoch info from QC
		if quorumCert != nil && quorumCert.ProposedBlockInfo != nil {
			epochSwitchInfo.EpochSwitchParentBlockInfo = quorumCert.ProposedBlockInfo
		}

		x.epochSwitches.Add(hash, epochSwitchInfo)
		// (#137) Track epoch switches
		metricEpochSwitches.Inc()
		metricMasternodes.Set(float64(len(masternodes)))
		log.Debug("[getEpochSwitchInfo] FOUND epoch switch",
			"number", h.Number.Uint64(), "hash", hash.Hex()[:16], "round", round, "masternodes", len(masternodes))
		return epochSwitchInfo, nil
	}

	// Not an epoch-switch block: recurse to parent.
	//
	// Phase-2 FIX: during bulk sync the parent header may not be in the DB yet.
	// When chain.GetHeaderByHash returns nil, synthesise epoch info from the current
	// header rather than failing with a confusing error (mirrors geth v155:1844-1891).
	parentHeader := chain.GetHeaderByHash(h.ParentHash)
	if parentHeader == nil {
		// Parent not in DB — likely during bulk sync.
		// Try to recover masternodes for this block's epoch:
		//   Source A: header.Validators via extractMasternodesV2 (inline validators).
		//   Source B: gap-block snapshot seeded by Phase 1 (UpdateSnapshotBySigners).
		// This mirrors geth getEpochSwitchInfoInner v155:1850-1889.
		if x.config.V2 != nil && x.config.V2.SwitchBlock != nil &&
			h.Number.Uint64() > x.config.V2.SwitchBlock.Uint64() {
			// Source A: inline validators in header.Validators.
			_, _, masternodes, extractErr := x.GetExtraFields(h)
			fromSnapshot := false
			// Source B: pre-seeded gap-block snapshot.
			if (extractErr != nil || len(masternodes) == 0) && x.db != nil {
				if snap, snapErr := x.getSnapshot(chain, h.Number.Uint64(), false, nil); snapErr == nil && snap != nil && len(snap.NextEpochCandidates) > 0 {
					masternodes = snap.NextEpochCandidates
					fromSnapshot = true
				}
			}
			if len(masternodes) > 0 {
				// Build a synthetic epoch-switch info using current header's QC/round.
				qc, round, _, qcErr := x.GetExtraFields(h)
				if qcErr == nil {
					info := &types.EpochSwitchInfo{
						Masternodes:    masternodes,
						MasternodesLen: len(masternodes),
						Penalties:      utils.ExtractAddressFromBytes(h.Penalties),
						EpochSwitchBlockInfo: &types.BlockInfo{
							Hash:   hash,
							Number: h.Number.ToBig(),
							Round:  round,
						},
					}
					if qc != nil && qc.ProposedBlockInfo != nil {
						info.EpochSwitchParentBlockInfo = qc.ProposedBlockInfo
					}
					if fromSnapshot {
						log.Info("[getEpochSwitchInfo] synthetic epoch info from gap-block snapshot (parent missing)",
							"number", h.Number.Uint64(), "hash", hash.Hex()[:16], "masternodes", len(masternodes), "round", round)
					} else {
						log.Info("[getEpochSwitchInfo] synthetic epoch info from header.Validators (parent missing)",
							"number", h.Number.Uint64(), "hash", hash.Hex()[:16], "masternodes", len(masternodes), "round", round)
					}
					x.epochSwitches.Add(hash, info)
					return info, nil
				}
			}
		}
		// Header-sync fallback: the ancestor chain isn't available (parent not in DB or
		// links), but if an epoch-switch header governing this block was already verified
		// (and its Validators seeded), resolve the masternode set from the index.
		if info := x.epochInfoFromIndex(h, hash); info != nil {
			x.epochSwitches.Add(hash, info)
			return info, nil
		}
		return nil, fmt.Errorf("[getEpochSwitchInfo] parent header %s not in DB (bulk sync?)", h.ParentHash.Hex())
	}

	epochSwitchInfo, err := x.GetEpochSwitchInfo(chain, parentHeader, h.ParentHash)
	if err != nil {
		// Ancestor walk failed (e.g. an intermediate header was evicted from the download
		// link tree before being persisted). Fall back to the seeded epoch-switch index.
		if info := x.epochInfoFromIndex(h, hash); info != nil {
			x.epochSwitches.Add(hash, info)
			return info, nil
		}
		log.Error("[getEpochSwitchInfo] recursive error",
			"err", err,
			"hash", hash.Hex()[:16],
			"number", h.Number.Uint64())
		return nil, err
	}

	log.Debug("[getEpochSwitchInfo] get epoch switch info recursively",
		"hash", hash.Hex()[:16],
		"number", h.Number.Uint64())

	// Cache the result for this hash too
	x.epochSwitches.Add(hash, epochSwitchInfo)
	return epochSwitchInfo, nil
}

// IsEpochSwitch checks if a header is an epoch switch block
func (x *XDPoS_v2) IsEpochSwitch(header *etypes.Header) (bool, uint64, error) {
	if header == nil {
		return false, 0, fmt.Errorf("invalid header")
	}

	number := header.Number.Uint64()
	switchBlock := x.config.V2.SwitchBlock

	// Genesis block is always an epoch switch
	if number == 0 {
		return true, 0, nil
	}

	// Check if this is the V2 switch block itself (last V1 block)
	if switchBlock != nil {
		var switchBlock256 uint256.Int
		switchBlock256.SetFromBig(switchBlock)
		if header.Number.Cmp(&switchBlock256) == 0 {
			log.Info("[IsEpochSwitch] examining last v1 block", "number", number)
			return true, number / x.config.Epoch, nil
		}
	}

	// For V1 blocks, check if block number is epoch boundary
	if switchBlock == nil || number < switchBlock.Uint64() {
		isEpoch := number%x.config.Epoch == 0
		return isEpoch, number / x.config.Epoch, nil
	}

	// V2 block - check based on round
	quorumCert, round, _, err := x.GetExtraFields(header)
	if err != nil {
		log.Error("[IsEpochSwitch] decode header error",
			"err", err,
			"number", number,
			"extraLen", len(header.Extra))
		return false, 0, err
	}

	if quorumCert == nil || quorumCert.ProposedBlockInfo == nil {
		return false, 0, fmt.Errorf("[IsEpochSwitch] missing quorum cert for block %d", number)
	}

	parentRound := quorumCert.ProposedBlockInfo.Round
	epochStartRound := round - round%types.Round(x.config.Epoch)
	switchEpoch := x.GetSwitchEpoch()
	epochNum := switchEpoch + uint64(round)/x.config.Epoch

	// If parent is last V1 block, this is first V2 block - epoch switch
	if quorumCert.ProposedBlockInfo.Number.Cmp(switchBlock) == 0 {
		log.Info("[IsEpochSwitch] true, parent equals V2.SwitchBlock",
			"round", round,
			"number", number,
			"hash", header.Hash().Hex()[:16])
		return true, epochNum, nil
	}

	// For V2 blocks, also check block number alignment: blockNumber % Epoch == 0 means epoch switch
	// This handles the case where round doesn't align with epoch boundary due to timeouts
	// (mirrors geth consensus/XDPoS/engines/engine_v2/epochSwitch.go:184-189)
	if switchBlock != nil && number > switchBlock.Uint64() && number%x.config.Epoch == 0 {
		log.Info("[IsEpochSwitch] true, block number aligned to epoch boundary",
			"round", round,
			"number", number,
			"epochNum", epochNum,
			"hash", header.Hash().Hex()[:16])
		return true, epochNum, nil
	}

	isEpochSwitch := parentRound < epochStartRound

	log.Debug("[IsEpochSwitch]",
		"is", isEpochSwitch,
		"parentRound", parentRound,
		"round", round,
		"epochStartRound", epochStartRound,
		"number", number,
		"epochNum", epochNum)

	// Diagnostic (env-gated, XDC_V2_EPOCH_DIAG=1): the V2 epoch-switch decision is
	// the SOLE gate for ApplyV2TieredRewards (xdpos.Finalize). A round-resolution
	// divergence at a timeout-shifted boundary (the documented round→epoch set-
	// resolution gap) silently relocates the reward window or fires the reward at a
	// block canonical treats as mid-epoch — diverging the state root with gasUsed=0
	// and no tx (e.g. net5050 block 15621). This log surfaces the exact inputs
	// (number, round, parentRound, epochStartRound) so the misclassified header can
	// be identified against the legacy producer on the next sync. Zero behaviour
	// change — pure observability.
	if epochDiagEnabled {
		log.Info("[IsEpochSwitch][DIAG]",
			"number", number,
			"is", isEpochSwitch,
			"round", uint64(round),
			"parentRound", uint64(parentRound),
			"epochStartRound", uint64(epochStartRound),
			"epoch", x.config.Epoch,
			"epochNum", epochNum,
			"parentNumber", quorumCert.ProposedBlockInfo.Number.String(),
			"hash", header.Hash().Hex()[:18])
	}

	// Cache epoch block info
	if isEpochSwitch {
		x.round2epochBlockInfo.Add(round, &types.BlockInfo{
			Hash:   header.Hash(),
			Number: header.Number.ToBig(),
			Round:  round,
		})
	}

	return isEpochSwitch, epochNum, nil
}

// IsEpochSwitchAtRound checks if a block at a given round would be an epoch switch
func (x *XDPoS_v2) IsEpochSwitchAtRound(round types.Round, parentHeader *etypes.Header) (bool, uint64, error) {
	switchEpoch := x.GetSwitchEpoch()
	epochNum := switchEpoch + uint64(round)/x.config.Epoch

	switchBlock := x.config.V2.SwitchBlock

	// If parent is last V1 block and this is first V2 block, this is epoch switch
	if switchBlock != nil {
		var switchBlock256 uint256.Int
		switchBlock256.SetFromBig(switchBlock)
		if parentHeader.Number.Cmp(&switchBlock256) == 0 {
			return true, epochNum, nil
		}
	}

	_, parentRound, _, err := x.GetExtraFields(parentHeader)
	if err != nil {
		log.Error("[isEpochSwitchAtRound] decode header error",
			"err", err,
			"number", parentHeader.Number.Uint64())
		return false, 0, err
	}

	if round <= parentRound {
		// This round is no larger than parentRound
		return false, epochNum, nil
	}

	epochStartRound := round - round%types.Round(x.config.Epoch)
	return parentRound < epochStartRound, epochNum, nil
}

// GetCurrentEpochSwitchBlock gets the current epoch switch block number and epoch number
func (x *XDPoS_v2) GetCurrentEpochSwitchBlock(chain rules.ChainHeaderReader, blockNum *big.Int) (uint64, uint64, error) {
	header := chain.GetHeaderByNumber(blockNum.Uint64())
	if header == nil {
		return 0, 0, fmt.Errorf("header not found for block %d", blockNum.Uint64())
	}

	epochSwitchInfo, err := x.GetEpochSwitchInfo(chain, header, header.Hash())
	if err != nil {
		log.Error("[GetCurrentEpochSwitchBlock] Fail to get epoch switch info",
			"Num", header.Number,
			"Hash", header.Hash().Hex()[:16])
		return 0, 0, err
	}

	currentCheckpointNumber := epochSwitchInfo.EpochSwitchBlockInfo.Number.Uint64()
	switchEpoch := x.GetSwitchEpoch()
	epochNum := switchEpoch + uint64(epochSwitchInfo.EpochSwitchBlockInfo.Round)/x.config.Epoch

	return currentCheckpointNumber, epochNum, nil
}

// GetPreviousEpochSwitchInfoByHash gets epoch switch info from previous epochs
func (x *XDPoS_v2) GetPreviousEpochSwitchInfoByHash(chain rules.ChainHeaderReader, hash common.Hash, limit int) (*types.EpochSwitchInfo, error) {
	epochSwitchInfo, err := x.GetEpochSwitchInfo(chain, nil, hash)
	if err != nil {
		log.Error("[getPreviousEpochSwitchInfoByHash] getEpochSwitchInfo error", "err", err)
		return nil, err
	}

	for i := 0; i < limit; i++ {
		if epochSwitchInfo.EpochSwitchParentBlockInfo == nil {
			return nil, fmt.Errorf("no parent epoch info available at iteration %d", i)
		}
		epochSwitchInfo, err = x.GetEpochSwitchInfo(chain, nil, epochSwitchInfo.EpochSwitchParentBlockInfo.Hash)
		if err != nil {
			log.Error("[getPreviousEpochSwitchInfoByHash] getEpochSwitchInfo error", "err", err)
			return nil, err
		}
	}

	return epochSwitchInfo, nil
}

// GetEpochSwitchInfoBetween gets epoch switch info between begin and end headers
func (x *XDPoS_v2) GetEpochSwitchInfoBetween(chain rules.ChainHeaderReader, begin, end *etypes.Header) ([]*types.EpochSwitchInfo, error) {
	infos := make([]*types.EpochSwitchInfo, 0)

	iteratorHeader := end
	iteratorHash := end.Hash()
	iteratorNum := end.Number.ToBig()
	beginNum := begin.Number.ToBig()

	// Search backwards from end to begin
	for iteratorNum.Cmp(beginNum) > 0 {
		epochSwitchInfo, err := x.GetEpochSwitchInfo(chain, iteratorHeader, iteratorHash)
		if err != nil {
			log.Error("[GetEpochSwitchInfoBetween] getEpochSwitchInfo error", "err", err)
			return nil, err
		}

		iteratorHeader = nil

		// V2 switch epoch switch info may have nil parent
		if epochSwitchInfo.EpochSwitchParentBlockInfo == nil {
			break
		}

		iteratorHash = epochSwitchInfo.EpochSwitchParentBlockInfo.Hash
		iteratorNum = epochSwitchInfo.EpochSwitchBlockInfo.Number

		if iteratorNum.Cmp(beginNum) >= 0 {
			infos = append(infos, epochSwitchInfo)
		}
	}

	// Reverse the array to get chronological order
	for i := 0; i < len(infos)/2; i++ {
		infos[i], infos[len(infos)-1-i] = infos[len(infos)-1-i], infos[i]
	}

	return infos, nil
}

// GetBlockByEpochNumber gets block info by epoch number
func (x *XDPoS_v2) GetBlockByEpochNumber(chain rules.ChainHeaderReader, epochNum uint64) (*types.BlockInfo, error) {
	switchEpoch := x.GetSwitchEpoch()

	// Check cache first
	startRound := types.Round((epochNum - switchEpoch) * x.config.Epoch)
	for r := startRound; r < startRound+types.Round(x.config.Epoch); r++ {
		if blockInfo, ok := x.round2epochBlockInfo.Get(r); ok {
			return blockInfo, nil
		}
	}

	// Binary search
	currentHeader := chain.CurrentHeader()
	if currentHeader == nil {
		return nil, fmt.Errorf("current header not available")
	}

	maxBlockNum := currentHeader.Number.Uint64()
	minBlockNum := uint64(0)
	if x.config.V2 != nil && x.config.V2.SwitchBlock != nil {
		minBlockNum = x.config.V2.SwitchBlock.Uint64()
	}

	// Estimate starting point
	estimatedBlockNum := minBlockNum + (epochNum-switchEpoch)*x.config.Epoch
	if estimatedBlockNum > maxBlockNum {
		estimatedBlockNum = maxBlockNum
	}

	blockInfo, _, err := x.binarySearchBlockByEpochNumber(chain, epochNum, minBlockNum, estimatedBlockNum)
	return blockInfo, err
}

// binarySearchBlockByEpochNumber binary searches for a block by epoch number
func (x *XDPoS_v2) binarySearchBlockByEpochNumber(chain rules.ChainHeaderReader, epochNum uint64, minBlockNum, maxBlockNum uint64) (*types.BlockInfo, *etypes.Header, error) {
	for minBlockNum <= maxBlockNum {
		midBlockNum := (minBlockNum + maxBlockNum) / 2
		header := chain.GetHeaderByNumber(midBlockNum)
		if header == nil {
			return nil, nil, fmt.Errorf("header not found at block %d", midBlockNum)
		}

		isEpochSwitch, headerEpochNum, err := x.IsEpochSwitch(header)
		if err != nil {
			return nil, nil, err
		}

		if isEpochSwitch && headerEpochNum == epochNum {
			_, round, _, err := x.GetExtraFields(header)
			if err != nil {
				// For V1 blocks, use 0 for round
				return &types.BlockInfo{
					Hash:   header.Hash(),
					Number: header.Number.ToBig(),
					Round:  0,
				}, header, nil
			}
			return &types.BlockInfo{
				Hash:   header.Hash(),
				Number: header.Number.ToBig(),
				Round:  round,
			}, header, nil
		}

		if headerEpochNum < epochNum {
			minBlockNum = midBlockNum + 1
		} else {
			if midBlockNum == 0 {
				break
			}
			maxBlockNum = midBlockNum - 1
		}
	}

	return nil, nil, fmt.Errorf("epoch switch block not found for epoch %d", epochNum)
}

// GetMasternodesByHash returns masternodes for the epoch containing the given hash
func (x *XDPoS_v2) GetMasternodesByHash(chain rules.ChainHeaderReader, hash common.Hash) []common.Address {
	epochSwitchInfo, err := x.GetEpochSwitchInfo(chain, nil, hash)
	if err != nil {
		log.Error("[GetMasternodesByHash] getEpochSwitchInfo error", "err", err)
		return []common.Address{}
	}
	return epochSwitchInfo.Masternodes
}

// GetPreviousPenaltyByHash returns the penalties from the epoch switch block that
// is `limit` epochs before the epoch containing `hash`.
//
// It walks back `limit` epochs by following the EpochSwitchParentBlockInfo chain,
// matching canonical geth-XDC engine_v2 getPreviousEpochSwitchInfoByHash. The
// previous implementation binary-searched block numbers for a target epoch with a
// floor of `Epoch*limit` blocks back — unsound in V2, where rounds (which define
// the epoch) advance faster than block numbers because timeouts bump the round
// without producing a block. Going back `Epoch*limit` *blocks* therefore lands
// short of `limit` *epochs* (and a skipped epoch has no block at all), so the
// search range excluded the target and returned "epoch switch block not found"
// — wedging header verification on apothem at 67,800,393 (epoch 75417). Walking
// the parent links is deterministic and immune to round/block skew.
func (x *XDPoS_v2) GetPreviousPenaltyByHash(chain rules.ChainHeaderReader, hash common.Hash, limit int) []common.Address {
	epochSwitchInfo, err := x.GetEpochSwitchInfo(chain, nil, hash)
	if err != nil {
		log.Error("[GetPreviousPenaltyByHash] getEpochSwitchInfo error", "err", err)
		return []common.Address{}
	}
	for i := 0; i < limit; i++ {
		if epochSwitchInfo.EpochSwitchParentBlockInfo == nil {
			break
		}
		epochSwitchInfo, err = x.GetEpochSwitchInfo(chain, nil, epochSwitchInfo.EpochSwitchParentBlockInfo.Hash)
		if err != nil {
			log.Error("[GetPreviousPenaltyByHash] recursive getEpochSwitchInfo error", "err", err, "iteration", i)
			return []common.Address{}
		}
	}

	// EpochSwitchInfo.Penalties is populated from the epoch-switch block's
	// header.Penalties when the info is built (every return path in
	// GetEpochSwitchInfo sets it via ExtractAddressFromBytes(h.Penalties)), so it
	// equals what canonical reads from the header. Return it directly instead of a
	// chain.GetHeaderByHash lookup, which is unreliable during bulk header sync —
	// the by-hash index lags behind the by-number header DB and synthesised epoch
	// infos carry hashes not yet retrievable by hash, yielding a spurious
	// "header not found" that drops the comeback penalties.
	return epochSwitchInfo.Penalties
}

// GetExtraFields parses V2 extra fields from header
func (x *XDPoS_v2) GetExtraFields(header *etypes.Header) (*types.QuorumCert, types.Round, []common.Address, error) {
	if header == nil {
		return nil, 0, nil, fmt.Errorf("nil header")
	}

	extra := header.Extra
	if len(extra) == 0 {
		return nil, 0, nil, fmt.Errorf("extra data too short: %d", len(extra))
	}

	// V2 header.Extra is [version=0x02][RLP(ExtraFields_v2)] (no vanity/seal); V1
	// Extra begins with the 32-byte vanity (first byte != 0x02 on XDC).
	if extra[0] != 2 {
		// V1 block - extract masternodes from extra
		masternodes := x.extractMasternodesV1(header)
		return nil, 0, masternodes, nil
	}

	// V2 block - decode extra fields (version byte at extra[0])
	var decodedExtraField types.ExtraFields_v2
	err := DecodeBytesExtraFields(extra, &decodedExtraField)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("failed to decode V2 extra fields: %w", err)
	}

	// Extract masternodes from V2 epoch block
	// In V2, masternodes are stored in a different format or retrieved from contract state
	masternodes := x.extractMasternodesV2(header, &decodedExtraField)

	return decodedExtraField.QuorumCert, decodedExtraField.Round, masternodes, nil
}

// extractMasternodesV1 extracts masternodes from V1 header extra data
func (x *XDPoS_v2) extractMasternodesV1(header *etypes.Header) []common.Address {
	if header == nil || len(header.Extra) < utils.ExtraVanity+utils.ExtraSeal {
		return []common.Address{}
	}

	// V1: masternodes are between vanity and seal
	mnData := header.Extra[utils.ExtraVanity : len(header.Extra)-utils.ExtraSeal]
	return utils.ExtractAddressFromBytes(mnData)
}

// extractMasternodesV2 extracts masternodes from V2 header.
// V2 epoch blocks store validators in header.Validators (native XDPoS field, #59).
// Falls back to extra data if Validators is empty.
func (x *XDPoS_v2) extractMasternodesV2(header *etypes.Header, extraFields *types.ExtraFields_v2) []common.Address {
	if header == nil {
		return []common.Address{}
	}

	// #59: Use native header.Validators field (20 bytes per address)
	if len(header.Validators) > 0 && len(header.Validators)%20 == 0 {
		return utils.ExtractAddressFromBytes(header.Validators)
	}

	// Fallback: try V1-style extraction from Extra (some cross-epoch blocks)
	if len(header.Extra) >= utils.ExtraVanity+utils.ExtraSeal {
		mnData := header.Extra[utils.ExtraVanity : len(header.Extra)-utils.ExtraSeal]
		if len(mnData) > 0 && len(mnData)%20 == 0 {
			return utils.ExtractAddressFromBytes(mnData)
		}
	}

	return []common.Address{}
}

// extractPenaltiesFromHeader extracts penalties using native header.Penalties field (#59).
func (x *XDPoS_v2) extractPenaltiesFromHeader(header *etypes.Header) []common.Address {
	if header == nil {
		return []common.Address{}
	}
	return utils.ExtractAddressFromBytes(header.Penalties)
}

// Utility functions for epoch calculations

// GetEpochCheckpointNumber calculates the epoch checkpoint block number
func GetEpochCheckpointNumber(blockNum, epoch uint64) uint64 {
	if blockNum < epoch {
		return 0 // Genesis epoch
	}
	return blockNum - (blockNum % epoch)
}

// CalculateGapNumber calculates the gap block number for an epoch
func CalculateGapNumber(epochSwitchNumber, epoch, gap uint64) uint64 {
	base := epochSwitchNumber - epochSwitchNumber%epoch
	if base < gap {
		return 0
	}
	return base - gap
}

// GetEpochNumber returns the epoch number for a given block and round
func GetEpochNumber(switchEpoch, round, epoch uint64) uint64 {
	return switchEpoch + round/epoch
}

// ==============================
// Initial — Issue #73
// ==============================

// Initial bootstraps the V2 engine state from the current chain head.
// Must be called once at node startup before any BFT messages are processed.
// Starts timeoutWorker (#74) and ForensicsMonitoring (#72) goroutines.
func (x *XDPoS_v2) Initial(chain rules.ChainHeaderReader) error {
	x.lock.Lock()
	defer x.lock.Unlock()

	if x.isInitialised {
		log.Info("[V2 Initial] Already initialised, skipping")
		return nil
	}

	log.Warn("[V2 Initial] Initialising V2 engine from chain head")

	// (#139) Try to load persisted V2 state first to skip chain re-scan on restart
	if persistedState, err := x.LoadV2State(x.db); err != nil {
		log.Warn("[V2 Initial] Failed to load persisted V2 state (will scan chain)", "err", err)
	} else if persistedState != nil {
		x.applyPersistedState(persistedState)
		log.Info("[V2 Initial] Restored V2 state from DB, skipping chain scan",
			"round", x.currentRound)
		x.isInitialised = true
		go x.timeoutWorker(chain)
		go x.forensics.ForensicsMonitoringDaemon(x.stopCh)
		return nil
	}

	currentHeader := chain.CurrentHeader()
	if currentHeader == nil {
		return fmt.Errorf("[V2 Initial] cannot get current header")
	}

	// Bootstrap from chain head
	if x.config.V2 != nil && x.config.V2.SwitchBlock != nil &&
		currentHeader.Number.Uint64() == x.config.V2.SwitchBlock.Uint64() {
		// Exactly at the V2 switch block — synthetic QC for round 0
		log.Info("[V2 Initial] At V2 switch block, creating genesis QC")
		blockInfo := &types.BlockInfo{
			Hash:   currentHeader.Hash(),
			Round:  types.Round(0),
			Number: currentHeader.Number.ToBig(),
		}
		gapNumber := currentHeader.Number.Uint64()
		if x.config.Gap <= gapNumber {
			gapNumber -= x.config.Gap
		} else {
			gapNumber = 0
		}
		x.highestQuorumCert = &types.QuorumCert{
			ProposedBlockInfo: blockInfo,
			Signatures:        nil,
			GapNumber:         gapNumber,
		}
		x.currentRound = 1
	} else {
		// Scan up to 10 recent blocks to find the highest QC
		log.Info("[V2 Initial] Scanning recent blocks for highest QC",
			"headNumber", currentHeader.Number.Uint64())

		scanHead := currentHeader
		for i := 0; i < 10 && scanHead != nil; i++ {
			// Only try to decode V2 blocks (version byte >= 2)
			if IsV2Block(scanHead.Extra) {
				qc, _, _, err := x.GetExtraFields(scanHead)
				if err == nil && qc != nil {
					if x.highestQuorumCert == nil ||
						qc.ProposedBlockInfo.Round > x.highestQuorumCert.ProposedBlockInfo.Round {
						x.highestQuorumCert = qc
						// Match canonical processQC: round = embeddedQC.Round + 1 (the QC
						// certifies the parent), not the head block's own round (overshoots +1).
						x.currentRound = qc.ProposedBlockInfo.Round + 1
						log.Debug("[V2 Initial] Found QC",
							"round", qc.ProposedBlockInfo.Round,
							"blockNum", qc.ProposedBlockInfo.Number)
					}
				}
			}
			if scanHead.Number.Uint64() == 0 {
				break
			}
			scanHead = chain.GetHeaderByHash(scanHead.ParentHash)
		}

		// If we still have nothing, bootstrap from epoch switch info
		if x.highestQuorumCert == nil {
			epochInfo, err := x.GetEpochSwitchInfo(chain, currentHeader, currentHeader.Hash())
			if err == nil && epochInfo != nil && epochInfo.EpochSwitchBlockInfo != nil {
				x.currentRound = epochInfo.EpochSwitchBlockInfo.Round + 1
				log.Info("[V2 Initial] Bootstrapped from epoch switch info",
					"round", x.currentRound)
			} else {
				x.currentRound = 1
				log.Warn("[V2 Initial] Could not determine round from chain, defaulting to 1")
			}
		}
	}

	x.isInitialised = true
	log.Warn("[V2 Initial] Bootstrap complete",
		"currentRound", x.currentRound,
		"highestQC", x.highestQuorumCert != nil)

	// Start timeout worker goroutine (#74)
	go x.timeoutWorker(chain)

	// Start forensics monitoring goroutine (#72)
	go x.forensics.ForensicsMonitoringDaemon(x.stopCh)

	return nil
}

// syncRoundStallMargin is the minimum number of rounds the chain head must be
// AHEAD of currentRound before SyncRoundFromHead will act. Below this margin,
// live BFT round advancement belongs solely to processQC/processTC (as
// canonical does) — SyncRoundFromHead firing on every timeout-timer tick
// (its only live caller, timeout_worker.go) made it a SECOND round-writer
// racing processQC/processTC during normal operation, which is what produced
// the every-other-turn proposer miss (round gets nudged out from under an
// in-flight QC-driven advance). A margin of a few rounds distinguishes a
// genuine post-bulk-sync stall (head far ahead, engine pinned at round 1)
// from ordinary live jitter, so this function keeps its one-shot
// un-sticking purpose (net5050 stuck-at-tip) without competing live.
const syncRoundStallMargin types.Round = 3

// SyncRoundFromHead advances the engine's round-state to match the chain head's
// QC round when the head is MATERIALLY ahead of currentRound (a real sync
// stall — see syncRoundStallMargin). This self-heals the V2 round after staged
// block-sync: Initial() runs once at startup with head=genesis (round 1,
// "could not determine round, defaulting to 1"), and the blocks the download
// stages bring in afterwards never feed the BFT engine — so the engine stays
// at round 1 while the chain head climbs to tens of thousands, firing useless
// round-1 timeouts forever (net5050 stuck-at-40561). Mirrors the head-QC scan
// in Initial(); read-only (no proposing). During live BFT (head within
// syncRoundStallMargin of currentRound) this intentionally returns false —
// round advancement in the live band comes solely from processQC/processTC.
// Returns true if the round advanced.
func (x *XDPoS_v2) SyncRoundFromHead(chain rules.ChainHeaderReader) bool {
	header := chain.CurrentHeader()
	if header == nil || !IsV2Block(header.Extra) {
		return false
	}
	// Key the round off the embedded QC's round, NOT the head block's own round.
	// The head block at round R carries a QC that certifies its PARENT (round
	// R-1); the round the network is actively voting on for this tip is
	// therefore (R-1)+1 = R. Using the head's own round R gave R+1 — one round
	// ahead of the whole network — and because this runs on every timeout tick
	// while advanceRound is monotonic-forward-only, the correct BFT path
	// (processQC(embeddedQC) -> advanceRound(R)) could never pull the clock back
	// down, permanently pinning erigon +1 ahead (it then discarded every valid
	// vote/proposed-block as "stale" and missed ~half its proposer slots).
	// Mirrors canonical processQC: currentRound = embeddedQC.Round + 1 (#347-followup).
	qc, _, _, err := x.GetExtraFields(header)
	if err != nil || qc == nil || qc.ProposedBlockInfo == nil {
		return false
	}
	x.lock.Lock()
	defer x.lock.Unlock()
	qcRound := qc.ProposedBlockInfo.Round
	if qcRound+1 <= x.currentRound+syncRoundStallMargin {
		// Within the live band — not a stall. Leave currentRound alone;
		// processQC/processTC own round advancement here.
		return false
	}
	x.currentRound = qcRound + 1
	if x.highestQuorumCert == nil ||
		qc.ProposedBlockInfo.Round > x.highestQuorumCert.ProposedBlockInfo.Round {
		x.highestQuorumCert = qc
	}
	log.Info("[V2] Round resynced from chain head",
		"round", x.currentRound, "headNumber", header.Number.Uint64())
	return true
}

// Stop signals all background goroutines to exit cleanly.
func (x *XDPoS_v2) Stop() {
	select {
	case <-x.stopCh:
		// already stopped
	default:
		close(x.stopCh)
		log.Info("[V2] Engine stopped")
	}
}

// GetEpochSwitchInfoWithParents is like GetEpochSwitchInfo but uses the provided
// parents slice to resolve ancestor headers that are not yet committed to the DB.
//
// This is required during bulk-sync VerifyHeaders: a batch of headers spanning an
// epoch boundary is submitted together; the epoch-switch block (e.g. 56,829,393)
// that carries header.Validators is only in the parents slice, not in the DB yet.
// GetEpochSwitchInfo's non-epoch recursion calls chain.GetHeaderByHash(parentHash)
// which returns nil during this window, causing the chain of NON-epoch blocks that
// follow (e.g. 56,829,394 … 56,829,600) to fail with "no masternodes found".
//
// Algorithm (mirrors geth getEpochSwitchInfoWithParents, engine.go ~line 1920):
//  1. Try GetEpochSwitchInfo(cache + DB) — fast path, returns immediately if hit.
//  2. If that fails and parents is non-empty, build a parentMap[hash → header] once
//     and call the internal parents-aware recursion helper.
//  3. The helper mirrors GetEpochSwitchInfo's non-epoch path exactly, but when
//     chain.GetHeaderByHash returns nil it consults parentMap before giving up.
//  4. Results are stored in the shared x.epochSwitches LRU, so subsequent blocks
//     in the same batch are O(1) cache hits — no per-block O(epoch) walk.
func (x *XDPoS_v2) GetEpochSwitchInfoWithParents(chain rules.ChainHeaderReader, header *etypes.Header, hash common.Hash, parents []*etypes.Header) (*types.EpochSwitchInfo, error) {
	// Fast path: try cache + DB (no parents needed).
	if info, err := x.GetEpochSwitchInfo(chain, header, hash); err == nil {
		return info, nil
	}
	if len(parents) == 0 {
		return x.GetEpochSwitchInfo(chain, header, hash)
	}
	// Build parentMap once per call (amortised O(1) per block because the result
	// is cached in x.epochSwitches).
	parentMap := make(map[common.Hash]*etypes.Header, len(parents))
	for _, p := range parents {
		if p != nil {
			parentMap[p.Hash()] = p
		}
	}
	return x.epochSwitchInfoWithParentMap(chain, header, hash, parentMap)
}

// epochSwitchInfoWithParentMap is the internal recursive helper for
// GetEpochSwitchInfoWithParents. It mirrors GetEpochSwitchInfo exactly but
// consults parentMap when chain.GetHeaderByHash returns nil.
func (x *XDPoS_v2) epochSwitchInfoWithParentMap(chain rules.ChainHeaderReader, header *etypes.Header, hash common.Hash, parentMap map[common.Hash]*etypes.Header) (*types.EpochSwitchInfo, error) {
	// Check cache first (same eviction logic as GetEpochSwitchInfo).
	if epochSwitchInfo, ok := x.epochSwitches.Get(hash); ok && epochSwitchInfo != nil {
		if len(epochSwitchInfo.Masternodes) > 0 {
			return epochSwitchInfo, nil
		}
		x.epochSwitches.Remove(hash)
	}

	h := header
	if h == nil {
		h = chain.GetHeaderByHash(hash)
		if h == nil {
			if p, ok := parentMap[hash]; ok {
				h = p
			} else {
				return nil, fmt.Errorf("[epochSwitchInfoWithParentMap] header %s not in DB or parents", hash.Hex())
			}
		}
	}

	isEpochSwitch, _, err := x.IsEpochSwitch(h)
	if err != nil {
		return nil, err
	}

	if isEpochSwitch {
		// Epoch-switch block: delegate to GetEpochSwitchInfo which already handles
		// all epoch-switch-path fallbacks (snapshot, walk-back, etc.).
		return x.GetEpochSwitchInfo(chain, h, hash)
	}

	// Non-epoch block: recurse to parent, consulting parentMap when DB misses.
	parentHeader := chain.GetHeaderByHash(h.ParentHash)
	if parentHeader == nil {
		parentHeader = parentMap[h.ParentHash]
	}
	if parentHeader == nil {
		return nil, fmt.Errorf("[epochSwitchInfoWithParentMap] parent %s not in DB or parents slice (bulk sync?)", h.ParentHash.Hex())
	}

	epochSwitchInfo, err := x.epochSwitchInfoWithParentMap(chain, parentHeader, h.ParentHash, parentMap)
	if err != nil {
		return nil, err
	}

	// Cache the result for this hash too (same as GetEpochSwitchInfo).
	x.epochSwitches.Add(hash, epochSwitchInfo)
	return epochSwitchInfo, nil
}

// findEpochSwitchAtOrBefore returns the most recent V2 epoch-switch header at or
// before targetNumber. It first scans the optional parents slice (newest→oldest)
// for in-batch ancestors not yet committed to the DB, then falls back to a DB
// walk-back bounded by 2*Epoch blocks.
//
// Mirrors geth consensus/XDPoS/engines/engine_v2/engine.go findEpochSwitchAtOrBefore
// (PR #536/#588). Required by the walk-back fallback in GetEpochSwitchInfo when
// header.Validators is empty and the gap-block snapshot has not yet been seeded
// (execution stage behind headers stage during bulk sync).
func (x *XDPoS_v2) findEpochSwitchAtOrBefore(chain rules.ChainHeaderReader, targetNumber uint64, parents []*etypes.Header) *etypes.Header {
	if x.config.V2 == nil || x.config.V2.SwitchBlock == nil {
		return nil
	}
	switchBlock := x.config.V2.SwitchBlock.Uint64()
	if targetNumber < switchBlock {
		return nil
	}

	// Parents-first scan (newest→oldest). Skip parents past targetNumber.
	for i := len(parents) - 1; i >= 0; i-- {
		p := parents[i]
		if p == nil {
			continue
		}
		pn := p.Number.Uint64()
		if pn > targetNumber {
			continue
		}
		isEpochSwitch, _, err := x.IsEpochSwitch(p)
		if err == nil && isEpochSwitch {
			return p
		}
	}

	// DB walk-back — bounded by 2*Epoch to cover timeout-stretched epochs.
	minNum := switchBlock
	if targetNumber > 2*x.config.Epoch && targetNumber-2*x.config.Epoch > switchBlock {
		minNum = targetNumber - 2*x.config.Epoch
	}
	for n := targetNumber; n >= minNum; n-- {
		hdr := chain.GetHeaderByNumber(n)
		if hdr == nil {
			if n == 0 {
				break
			}
			continue
		}
		isEpochSwitch, _, err := x.IsEpochSwitch(hdr)
		if err == nil && isEpochSwitch {
			return hdr
		}
		if n == 0 {
			break
		}
	}
	return nil
}
