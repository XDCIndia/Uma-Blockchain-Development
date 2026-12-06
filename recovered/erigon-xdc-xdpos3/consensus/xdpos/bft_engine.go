// Copyright 2024 XDC Network
// XDPoS BFTEngine interface implementation — Issue #153
// Implements eth.BFTEngine so GlobalBFTHandler can dispatch P2P BFT messages to XDPoS V2 engine.

package xdpos

import (
	"encoding/json"
	"math/big"
	"sync"

	"github.com/erigontech/erigon/common"
	"github.com/erigontech/erigon/common/log/v3"
	xdpostypes "github.com/erigontech/erigon/consensus/xdpos/types"
	"github.com/erigontech/erigon/execution/protocol/rules"
	ethproto "github.com/erigontech/erigon/p2p/protocols/eth"
)

// globalChain holds the chain reader for BFT message dispatch.
// Set once via SetBFTChain after staged sync is initialized. (#153)
var (
	globalBFTChainMu sync.RWMutex
	globalBFTChain   rules.ChainHeaderReader
)

// SetBFTChain stores a chain reader for BFT message dispatch. (#153)
// Must be called once after the chain reader is available (e.g., in backend.New).
func SetBFTChain(chain rules.ChainHeaderReader) {
	globalBFTChainMu.Lock()
	defer globalBFTChainMu.Unlock()
	globalBFTChain = chain
}

func getBFTChain() rules.ChainHeaderReader {
	globalBFTChainMu.RLock()
	defer globalBFTChainMu.RUnlock()
	return globalBFTChain
}

// GetBFTChain exposes the chain reader registered via SetBFTChain, or nil if
// none has been set yet. Used by the FOCIL capability-negotiation hook in
// node/eth/backend.go to probe the current head's round.
func GetBFTChain() rules.ChainHeaderReader {
	return getBFTChain()
}

// HandleVote implements eth.BFTEngine (#153).
// Converts from P2P wire format BFTVote to xdpostypes.Vote and dispatches to V2 engine.
func (c *XDPoS) HandleVote(vote *ethproto.BFTVote) error {
	if c.v2Engine == nil {
		return nil
	}
	chain := getBFTChain()
	if chain == nil {
		log.Debug("[BFT] HandleVote: chain reader not set yet")
		return nil
	}
	if vote == nil {
		return nil
	}

	// CONSENSUS-CRITICAL (#300): resolve the proposed block's NUMBER from its hash.
	// VoteSigHash signs over VoteForSign{ProposedBlockInfo, GapNumber}, and
	// BlockInfo includes Number — so the verifier MUST reconstruct the SAME Number
	// the signer used or the recovered signature won't match and the vote is
	// silently dropped (VoteHandler → VerifyMsgSignature → verified=false). The
	// wire BFTVote carries only the hash+round+gap (no number, matching geth-XDC's
	// vote wire shape), so look the number up from the header. Hardcoding 0 here
	// made every peer vote fail verification → no vote-QC ever formed → the V2
	// round only advanced via empty timeout-TCs and block production stalled.
	// Prefer the Number carried on the wire — that is the exact value the signer
	// placed into VoteForSign.BlockInfo, so reconstructing it reproduces the signed
	// payload and the recovered signature matches. Fall back to a header lookup only
	// when the wire omits it (pre-parity senders).
	number := big.NewInt(0)
	if vote.ProposedBlockNumber != nil && vote.ProposedBlockNumber.Sign() > 0 {
		number = new(big.Int).Set(vote.ProposedBlockNumber)
	} else if h := chain.GetHeaderByHash(vote.ProposedBlock); h != nil {
		number = new(big.Int).Set(h.Number.ToBig())
	}

	xVote := &xdpostypes.Vote{
		ProposedBlockInfo: &xdpostypes.BlockInfo{
			Hash:   vote.ProposedBlock,
			Round:  xdpostypes.Round(vote.Round),
			Number: number,
		},
		Signature: xdpostypes.Signature(vote.Signature),
		GapNumber: vote.GapNumber,
	}

	log.Trace("[BFT] HandleVote dispatched to V2 engine",
		"round", vote.Round,
		"block", vote.ProposedBlock.Hex()[:16],
		"gap", vote.GapNumber)

	return c.v2Engine.VoteHandler(chain, xVote)
}

// HandleTimeout implements eth.BFTEngine (#153).
func (c *XDPoS) HandleTimeout(timeout *ethproto.BFTTimeout) error {
	if c.v2Engine == nil {
		return nil
	}
	chain := getBFTChain()
	if chain == nil {
		log.Debug("[BFT] HandleTimeout: chain reader not set yet")
		return nil
	}
	if timeout == nil {
		return nil
	}

	xTimeout := &xdpostypes.Timeout{
		Round:     xdpostypes.Round(timeout.Round),
		Signature: xdpostypes.Signature(timeout.Signature),
		GapNumber: timeout.GapNumber,
	}

	log.Trace("[BFT] HandleTimeout dispatched to V2 engine",
		"round", timeout.Round,
		"gap", timeout.GapNumber)

	return c.v2Engine.TimeoutHandler(chain, xTimeout)
}

// HandleSyncInfo implements eth.BFTEngine (#153).
// Deserializes QC/TC from JSON bytes and dispatches to V2 engine.
func (c *XDPoS) HandleSyncInfo(syncInfo *ethproto.BFTSyncInfo) error {
	if c.v2Engine == nil {
		return nil
	}
	chain := getBFTChain()
	if chain == nil {
		log.Debug("[BFT] HandleSyncInfo: chain reader not set yet")
		return nil
	}
	if syncInfo == nil {
		return nil
	}

	xSyncInfo := &xdpostypes.SyncInfo{}

	if len(syncInfo.HighestQCBytes) > 0 {
		qc := &xdpostypes.QuorumCert{}
		if err := json.Unmarshal(syncInfo.HighestQCBytes, qc); err == nil {
			xSyncInfo.HighestQuorumCert = qc
		} else {
			log.Warn("[BFT] HandleSyncInfo: failed to decode QC", "err", err)
		}
	}
	if len(syncInfo.HighestTCBytes) > 0 {
		tc := &xdpostypes.TimeoutCert{}
		if err := json.Unmarshal(syncInfo.HighestTCBytes, tc); err == nil {
			xSyncInfo.HighestTimeoutCert = tc
		} else {
			log.Warn("[BFT] HandleSyncInfo: failed to decode TC", "err", err)
		}
	}

	log.Trace("[BFT] HandleSyncInfo dispatched to V2 engine",
		"hasQC", xSyncInfo.HighestQuorumCert != nil,
		"hasTC", xSyncInfo.HighestTimeoutCert != nil)

	return c.v2Engine.SyncInfoHandler(chain, xSyncInfo)
}

// GetSyncInfoBytes implements eth.BFTEngine (#153).
// Returns the current SyncInfo serialized with QC/TC as JSON bytes.
func (c *XDPoS) GetSyncInfoBytes() ([]byte, error) {
	if c.v2Engine == nil {
		return nil, nil
	}
	syncInfo := c.v2Engine.GetSyncInfo()
	if syncInfo == nil {
		return nil, nil
	}

	var qcBytes, tcBytes []byte
	var err error

	if syncInfo.HighestQuorumCert != nil {
		qcBytes, err = json.Marshal(syncInfo.HighestQuorumCert)
		if err != nil {
			return nil, err
		}
	}
	if syncInfo.HighestTimeoutCert != nil {
		tcBytes, err = json.Marshal(syncInfo.HighestTimeoutCert)
		if err != nil {
			return nil, err
		}
	}

	wire := &ethproto.BFTSyncInfo{
		HighestQCBytes: qcBytes,
		HighestTCBytes: tcBytes,
	}
	return json.Marshal(wire)
}

// IsFOCILActive implements eth.BFTEngine.
// Reports whether FOCIL (EIP-7805) is active for the given round, based on
// the chain config's FOCILRound. nil FOCILRound or FOCILRound == 0 means
// FOCIL is disabled.
//
// Delegates to the shared chain.Config.IsFOCIL so that the engine, the sentry
// handshake negotiation and the backend advertisement gate all consult the
// identical activation logic (fail-closed).
func (c *XDPoS) IsFOCILActive(round uint64) bool {
	if c == nil || c.config == nil {
		return false
	}
	return c.config.IsFOCIL(round)
}

// HandleInclusionList implements eth.BFTEngine.
// Converts the P2P wire format BFTSignedInclusionList to the consensus type
// and dispatches to the V2 engine. When FOCIL is not active for the IL's
// round, returns ErrFOCILNotActive so the P2P layer treats it as a
// protocol-version gap (quiet drop, no peer ban).
func (c *XDPoS) HandleInclusionList(il *ethproto.BFTSignedInclusionList) error {
	if c.v2Engine == nil {
		return nil
	}
	if il == nil {
		return nil
	}
	if !c.IsFOCILActive(il.Message.Round) {
		return ethproto.ErrFOCILNotActive
	}
	// TODO(FOCIL-Phase-3): When the V2 engine gains IL collection and
	// verification, dispatch here. For now the message is accepted at the
	// P2P layer but not yet acted on by consensus — this is intentional:
	// we do NOT silently discard (we return a clear not-active error when
	// the fork is off), and when the fork is on but the engine lacks IL
	// support we log loudly so operators know FOCIL messages are arriving
	// before full consensus integration is wired.
	log.Warn("[BFT] HandleInclusionList: FOCIL active but V2 engine IL handler not yet implemented",
		"round", il.Message.Round,
		"parent", il.Message.ParentHash.Hex()[:16],
		"txCount", len(il.Message.Transactions))
	return nil
}

// HandleVoteWithIL implements eth.BFTEngine.
// Converts the P2P wire format BFTVoteWithIL to the consensus type and
// dispatches to the V2 engine. When FOCIL is not active for the vote's
// round, returns ErrFOCILNotActive (quiet drop).
func (c *XDPoS) HandleVoteWithIL(vote *ethproto.BFTVoteWithIL) error {
	if c.v2Engine == nil {
		return nil
	}
	if vote == nil {
		return nil
	}
	if !c.IsFOCILActive(vote.Vote.Round) {
		return ethproto.ErrFOCILNotActive
	}
	// TODO(FOCIL-Phase-3): When the V2 engine gains VoteWithIL support,
	// dispatch here. For now, same honest-limitation pattern as
	// HandleInclusionList.
	log.Warn("[BFT] HandleVoteWithIL: FOCIL active but V2 engine VoteWithIL handler not yet implemented",
		"round", vote.Vote.Round,
		"block", vote.Vote.ProposedBlock.Hex()[:16],
		"ilHash", vote.ILSummaryHash.Hex()[:16])
	return nil
}

// Ensure XDPoS implements eth.BFTEngine at compile time (#153)
var _ ethproto.BFTEngine = (*XDPoS)(nil)

// NewBFTBroadcastFn builds the OUTBOUND BFT transport closure (#300) that the V2
// engine calls via SetBroadcastFn. It converts the engine's internal
// Vote/Timeout/SyncInfo into the eth wire format and broadcasts them to the
// xdpos2/100 peers through the supplied handler (eth.GlobalBFTHandler).
//
// This is the Erigon analogue of geth-XDC's bfter loop, which drains
// broadcastToBftChannel and calls handler.SendVote/SendTimeout/SendSyncInfo
// (eth/bft/bft_handler.go). Keeping the type conversion here (rather than in the
// node package) avoids the node layer importing consensus/xdpos/types.
//
// Returns nil when handler is nil (V2 not wired) so the caller can no-op safely.
func NewBFTBroadcastFn(handler *ethproto.BFTHandler) func(msg interface{}) {
	if handler == nil {
		return nil
	}
	return func(msg interface{}) {
		switch m := msg.(type) {
		case *xdpostypes.Vote:
			if m == nil || m.ProposedBlockInfo == nil {
				return
			}
			wire := &ethproto.BFTVote{
				Round:               uint64(m.ProposedBlockInfo.Round),
				ProposedBlock:       m.ProposedBlockInfo.Hash,
				ProposedBlockNumber: m.ProposedBlockInfo.Number,
				GapNumber:           m.GapNumber,
				Signature:           []byte(m.Signature),
			}
			if err := handler.BroadcastVote(wire); err != nil {
				log.Warn("[BFT] BroadcastVote failed", "round", wire.Round, "err", err)
			}
		case *xdpostypes.Timeout:
			if m == nil {
				return
			}
			wire := &ethproto.BFTTimeout{
				Round:     uint64(m.Round),
				GapNumber: m.GapNumber,
				Signature: []byte(m.Signature),
			}
			if err := handler.BroadcastTimeout(wire); err != nil {
				log.Warn("[BFT] BroadcastTimeout failed", "round", wire.Round, "err", err)
			}
		case *xdpostypes.SyncInfo:
			// SyncInfo is serialized by the engine adapter (GetSyncInfoBytes);
			// BroadcastSyncInfo pulls the current SyncInfo from the engine, so we
			// just trigger it here.
			if err := handler.BroadcastSyncInfo(); err != nil {
				log.Warn("[BFT] BroadcastSyncInfo failed", "err", err)
			}
		default:
			log.Debug("[BFT] NewBFTBroadcastFn: unknown message type", "type", msg)
		}
	}
}

// unusedBFTVarsForLint prevents "unused import" errors during partial wiring
var _ = common.Hash{}
