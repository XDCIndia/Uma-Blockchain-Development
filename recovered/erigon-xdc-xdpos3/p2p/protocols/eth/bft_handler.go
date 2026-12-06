// Copyright 2024 XDC Network
// BFT Handler — Issue #60: Route Vote/Timeout/SyncInfo between P2P and Consensus
// Issue #144: DoS protection — rate limiting and peer reputation
// Mirrors eth/bft/bft_handler.go from XDPoSChain v2.6.8

package eth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"sync"
	"time"

	"github.com/erigontech/erigon/common"
	"github.com/erigontech/erigon/common/log/v3"
	"github.com/erigontech/erigon/execution/rlp"
)

// BFT rate limiting constants (#144)
const (
	// maxBFTMsgPerPeerPerSec is the maximum number of BFT messages per peer per second
	maxBFTMsgPerPeerPerSec = 10
	// maxInvalidMsgsBeforeBan is the number of invalid BFT messages before banning peer
	maxInvalidMsgsBeforeBan = 5
	// peerReputationDecayInterval is how often peer reputation resets
	peerReputationDecayInterval = time.Minute
)

// PeerRateTracker tracks BFT message rate and reputation per peer. (#144)
type PeerRateTracker struct {
	mu           sync.Mutex
	msgCount     map[string]int       // peer → msg count in current window
	invalidCount map[string]int       // peer → invalid msg count
	windowStart  map[string]time.Time // peer → window start time
	banned       map[string]time.Time // peer → ban expiry time
}

// NewPeerRateTracker creates a new peer rate tracker.
func NewPeerRateTracker() *PeerRateTracker {
	return &PeerRateTracker{
		msgCount:     make(map[string]int),
		invalidCount: make(map[string]int),
		windowStart:  make(map[string]time.Time),
		banned:       make(map[string]time.Time),
	}
}

// Allow returns true if the peer is allowed to send a BFT message.
// Rate limits to maxBFTMsgPerPeerPerSec.
func (t *PeerRateTracker) Allow(peerID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := time.Now()

	// Check if banned
	if banExpiry, isBanned := t.banned[peerID]; isBanned {
		if now.Before(banExpiry) {
			return false
		}
		delete(t.banned, peerID)
	}

	// Reset window if expired
	if start, ok := t.windowStart[peerID]; !ok || now.Sub(start) > time.Second {
		t.windowStart[peerID] = now
		t.msgCount[peerID] = 0
	}

	t.msgCount[peerID]++
	return t.msgCount[peerID] <= maxBFTMsgPerPeerPerSec
}

// MarkInvalid records an invalid message from a peer.
// After maxInvalidMsgsBeforeBan, the peer is banned for 5 minutes.
func (t *PeerRateTracker) MarkInvalid(peerID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.invalidCount[peerID]++
	if t.invalidCount[peerID] >= maxInvalidMsgsBeforeBan {
		t.banned[peerID] = time.Now().Add(5 * time.Minute)
		t.invalidCount[peerID] = 0
		log.Warn("[BFTHandler] Peer banned for excessive invalid messages",
			"peer", peerID,
			"until", t.banned[peerID])
	}
}

// BFTEngine is the interface XDPoS_v2 must implement for BFT message handling.
// This decouples the P2P layer from the consensus package.
//
// FOCIL (EIP-7805) methods return ErrFOCILNotActive when the local chain has
// not activated FOCIL for the current round. The P2P layer treats this as a
// protocol-version gap (quiet drop, no peer ban), matching the behavior for
// undecodable legacy messages.
type BFTEngine interface {
	// HandleVote processes an incoming vote message from a peer
	HandleVote(vote *BFTVote) error
	// HandleTimeout processes an incoming timeout message from a peer
	HandleTimeout(timeout *BFTTimeout) error
	// HandleSyncInfo processes an incoming sync info message from a peer
	HandleSyncInfo(syncInfo *BFTSyncInfo) error
	// GetSyncInfoBytes returns the current SyncInfo serialized for broadcast
	GetSyncInfoBytes() ([]byte, error)

	// FOCIL (EIP-7805) — XDPoS 3.0 / xdpos3 protocol (version 101).
	//
	// HandleInclusionList processes an incoming SignedInclusionList from a
	// committee member for the current round.
	HandleInclusionList(il *BFTSignedInclusionList) error
	// HandleVoteWithIL processes an incoming VoteWithIL — a Vote bundled
	// with the canonical ILSummaryHash for the round.
	HandleVoteWithIL(vote *BFTVoteWithIL) error
	// IsFOCILActive reports whether FOCIL is active for the given round.
	// The P2P layer uses this to gate FOCIL message acceptance and to
	// decide whether to advertise xdpos3/101 capability.
	IsFOCILActive(round uint64) bool
}

// ErrFOCILNotActive is returned by BFTEngine.FOCIL handlers when the local
// chain has not activated FOCIL for the relevant round. Callers must treat
// this as a protocol-version gap (quiet drop), NOT as an invalid message,
// to avoid banning peers on chains where FOCIL is not yet live.
var ErrFOCILNotActive = fmt.Errorf("FOCIL not active for current round")

// BFTVote is the wire format for XDPoS2 vote messages.
//
// WIRE-PARITY (#300/#301): the RLP encoding MUST match legacy XDPoSChain's
// consensus_v2.go Vote exactly — [ ProposedBlockInfo{Hash,Round,Number},
// Signature, GapNumber ] (the unexported `signer` is skipped by RLP) — so legacy
// + geth masternodes can decode and signature-verify erigon's votes and vice
// versa. The previous flat shape [Round,Hash,Gap,Sig] failed to RLP-decode legacy
// votes ('ø' errors) and was undecodable BY legacy, so no cross-client vote-QC
// could ever form (block production stalled). ProposedBlockNumber is carried so
// the verifier can reconstruct VoteForSign{BlockInfo,Gap} (BlockInfo includes
// Number) and recover the same sig the signer produced. Custom EncodeRLP/DecodeRLP
// (below) own the wire shape; the JSON tags remain only for the debug fallback.
type BFTVote struct {
	Round               uint64      `json:"round"`
	ProposedBlock       common.Hash `json:"proposedBlock"`
	ProposedBlockNumber *big.Int    `json:"proposedBlockNumber"`
	GapNumber           uint64      `json:"gapNumber"`
	Signature           []byte      `json:"signature"`
}

// EncodeRLP emits the legacy XDPoSChain Vote wire shape:
// [ [Hash, Round, Number], Signature, GapNumber ].
func (v *BFTVote) EncodeRLP(w io.Writer) error {
	num := v.ProposedBlockNumber
	if num == nil {
		num = new(big.Int)
	}
	return rlp.Encode(w, []interface{}{
		[]interface{}{v.ProposedBlock, v.Round, num},
		v.Signature,
		v.GapNumber,
	})
}

// DecodeRLP parses the legacy XDPoSChain Vote wire shape (see EncodeRLP).
func (v *BFTVote) DecodeRLP(s *rlp.Stream) error {
	var dec struct {
		BlockInfo struct {
			Hash   common.Hash
			Round  uint64
			Number *big.Int
		}
		Signature []byte
		GapNumber uint64
	}
	if err := s.Decode(&dec); err != nil {
		return err
	}
	v.ProposedBlock = dec.BlockInfo.Hash
	v.Round = dec.BlockInfo.Round
	v.ProposedBlockNumber = dec.BlockInfo.Number
	v.Signature = dec.Signature
	v.GapNumber = dec.GapNumber
	return nil
}

// BFTTimeout is the wire format for XDPoS2 timeout messages.
//
// WIRE-PARITY (#300/#301): RLP MUST match legacy Timeout — [Round, Signature,
// GapNumber] (unexported `signer` skipped). The default field-order RLP would be
// [Round, GapNumber, Signature], which legacy cannot decode; custom RLP fixes it.
type BFTTimeout struct {
	Round     uint64 `json:"round"`
	GapNumber uint64 `json:"gapNumber"`
	Signature []byte `json:"signature"`
}

// EncodeRLP emits the legacy XDPoSChain Timeout wire shape: [Round, Signature, GapNumber].
func (t *BFTTimeout) EncodeRLP(w io.Writer) error {
	return rlp.Encode(w, []interface{}{t.Round, t.Signature, t.GapNumber})
}

// DecodeRLP parses the legacy XDPoSChain Timeout wire shape (see EncodeRLP).
func (t *BFTTimeout) DecodeRLP(s *rlp.Stream) error {
	var dec struct {
		Round     uint64
		Signature []byte
		GapNumber uint64
	}
	if err := s.Decode(&dec); err != nil {
		return err
	}
	t.Round = dec.Round
	t.Signature = dec.Signature
	t.GapNumber = dec.GapNumber
	return nil
}

// BFTSyncInfo is the wire format for XDPoS2 sync info messages
type BFTSyncInfo struct {
	HighestQCBytes []byte `json:"highestQC"`
	HighestTCBytes []byte `json:"highestTC"`
}

// BFTHandler routes BFT messages between the P2P layer and the consensus engine.
// It is the Erigon equivalent of eth/bft/bft_handler.go from XDPoSChain v2.6.8.
// Also implements DoS protection via per-peer rate limiting (#144).
type BFTHandler struct {
	engine BFTEngine // The XDPoS_v2 engine (set after engine creation)
	// broadcastFn sends a message to all connected XDC peers
	broadcastFn func(msgCode uint64, data []byte) error
	// rateTracker tracks per-peer message rates for DoS protection (#144)
	rateTracker *PeerRateTracker
	// syncFn is invoked for each inbound vote with the proposed block's
	// (peerID, hash, number) so the sync layer can download blocks the BFT
	// messages reference (#131). On xdpos2/100 chains that carry no block
	// gossip, this is how a follower learns which blocks to fetch.
	syncFn func(peerID string, hash common.Hash, number uint64)
}

// NewBFTHandler creates a new BFT handler
func NewBFTHandler(broadcastFn func(msgCode uint64, data []byte) error) *BFTHandler {
	return &BFTHandler{
		broadcastFn: broadcastFn,
		rateTracker: NewPeerRateTracker(),
	}
}

// SetSyncFn wires the block-sync callback invoked per inbound vote (#131).
func (h *BFTHandler) SetSyncFn(fn func(peerID string, hash common.Hash, number uint64)) {
	h.syncFn = fn
}

// SetEngine sets the consensus engine (called after engine initialization)
func (h *BFTHandler) SetEngine(engine BFTEngine) {
	h.engine = engine
}

// HandleVote handles an incoming vote message from a P2P peer.
// Decodes the message and forwards to the consensus engine.
// peerID is used for DoS rate limiting (#144); use "" to skip rate limiting.
func (h *BFTHandler) HandleVote(data []byte, peerID string) error {
	if h.engine == nil {
		return nil // Engine not set — V1 mode or not yet initialized
	}

	// (#144) Rate limit per peer
	if peerID != "" && !h.rateTracker.Allow(peerID) {
		log.Debug("[BFTHandler] Vote rate limit exceeded", "peer", peerID)
		return fmt.Errorf("rate limit: too many BFT messages from peer %s", peerID)
	}

	vote := new(BFTVote)
	if err := decodeRLPOrJSON(data, vote); err != nil {
		// A peer speaking a BFT vote wire-format we do not yet decode (legacy
		// XDPoSChain's nested Vote RLP [[Hash,Round,Number],Sig,Gap] vs our flat
		// layout) is a protocol-version gap, NOT malice. Drop quietly; do NOT
		// MarkInvalid. Banning isolates the node from the very peers it needs for
		// eth block-download, which wedged net5050 erigon at the chain tip.
		log.Debug("[BFTHandler] Dropping undecodable vote message", "err", err, "peer", peerID)
		return nil
	}

	log.Debug("[BFTHandler] Received vote",
		"round", vote.Round,
		"block", vote.ProposedBlock.Hex()[:16],
		"gap", vote.GapNumber,
		"peer", peerID)

	// QC-driven block sync (#131): the vote names a proposed block the sync layer
	// may not have yet (xdpos2/100 carries no block gossip). Trigger a download
	// BEFORE engine.HandleVote so it fires even when the engine rejects the vote
	// (e.g. stale round) — the block can still be a real one we must fetch.
	if h.syncFn != nil && vote.ProposedBlockNumber != nil {
		h.syncFn(peerID, vote.ProposedBlock, vote.ProposedBlockNumber.Uint64())
	}

	if err := h.engine.HandleVote(vote); err != nil {
		if peerID != "" {
			h.rateTracker.MarkInvalid(peerID)
		}
		return err
	}
	return nil
}

// HandleTimeout handles an incoming timeout message from a P2P peer.
// peerID is used for DoS rate limiting (#144); use "" to skip rate limiting.
func (h *BFTHandler) HandleTimeout(data []byte, peerID string) error {
	if h.engine == nil {
		return nil
	}

	// (#144) Rate limit per peer
	if peerID != "" && !h.rateTracker.Allow(peerID) {
		log.Debug("[BFTHandler] Timeout rate limit exceeded", "peer", peerID)
		return fmt.Errorf("rate limit: too many BFT messages from peer %s", peerID)
	}

	timeout := new(BFTTimeout)
	if err := decodeRLPOrJSON(data, timeout); err != nil {
		// Undecodable timeout = protocol-version gap (legacy Timeout RLP
		// [Round,Sig,Gap] vs ours), not malice. Drop quietly; do NOT MarkInvalid
		// (banning the peer breaks eth block-download — see HandleVote).
		log.Debug("[BFTHandler] Dropping undecodable timeout message", "err", err, "peer", peerID)
		return nil
	}

	log.Debug("[BFTHandler] Received timeout", "round", timeout.Round, "gap", timeout.GapNumber, "peer", peerID)

	if err := h.engine.HandleTimeout(timeout); err != nil {
		if peerID != "" {
			h.rateTracker.MarkInvalid(peerID)
		}
		return err
	}
	return nil
}

// HandleSyncInfo handles an incoming SyncInfo message from a P2P peer.
// peerID is used for DoS rate limiting (#144); use "" to skip rate limiting.
func (h *BFTHandler) HandleSyncInfo(data []byte, peerID string) error {
	if h.engine == nil {
		return nil
	}

	// (#144) Rate limit per peer
	if peerID != "" && !h.rateTracker.Allow(peerID) {
		log.Debug("[BFTHandler] SyncInfo rate limit exceeded", "peer", peerID)
		return fmt.Errorf("rate limit: too many BFT messages from peer %s", peerID)
	}

	syncInfo := new(BFTSyncInfo)
	if err := decodeRLPOrJSON(data, syncInfo); err != nil {
		// Undecodable SyncInfo = protocol-version gap (legacy SyncInfo RLP
		// [QC,TC] shapes vs ours), not malice. Drop quietly; do NOT MarkInvalid
		// (banning the peer breaks eth block-download — see HandleVote).
		log.Debug("[BFTHandler] Dropping undecodable SyncInfo message", "err", err, "peer", peerID)
		return nil
	}

	log.Debug("[BFTHandler] Received SyncInfo",
		"hasQC", len(syncInfo.HighestQCBytes) > 0,
		"hasTC", len(syncInfo.HighestTCBytes) > 0,
		"peer", peerID)

	if err := h.engine.HandleSyncInfo(syncInfo); err != nil {
		if peerID != "" {
			h.rateTracker.MarkInvalid(peerID)
		}
		return err
	}
	return nil
}

// HandleInclusionList handles an incoming FOCIL SignedInclusionList message.
// peerID is used for DoS rate limiting (#144); use "" to skip rate limiting.
func (h *BFTHandler) HandleInclusionList(data []byte, peerID string) error {
	if h.engine == nil {
		return nil
	}

	// (#144) Rate limit per peer
	if peerID != "" && !h.rateTracker.Allow(peerID) {
		log.Debug("[BFTHandler] InclusionList rate limit exceeded", "peer", peerID)
		return fmt.Errorf("rate limit: too many BFT messages from peer %s", peerID)
	}

	il := new(BFTSignedInclusionList)
	if err := decodeRLPOrJSON(data, il); err != nil {
		// Undecodable IL = protocol-version gap (legacy peers don't know FOCIL),
		// not malice. Drop quietly; do NOT MarkInvalid.
		log.Debug("[BFTHandler] Dropping undecodable InclusionList message", "err", err, "peer", peerID)
		return nil
	}

	log.Debug("[BFTHandler] Received InclusionList",
		"round", il.Message.Round,
		"parent", il.Message.ParentHash.Hex()[:16],
		"txCount", len(il.Message.Transactions),
		"peer", peerID)

	if err := h.engine.HandleInclusionList(il); err != nil {
		// FOCIL-not-active is a protocol-version gap, not malice — quiet drop.
		if errors.Is(err, ErrFOCILNotActive) {
			log.Debug("[BFTHandler] Dropping InclusionList: FOCIL not active", "peer", peerID)
			return nil
		}
		if peerID != "" {
			h.rateTracker.MarkInvalid(peerID)
		}
		return err
	}
	return nil
}

// HandleVoteWithIL handles an incoming FOCIL VoteWithIL message.
// peerID is used for DoS rate limiting (#144); use "" to skip rate limiting.
func (h *BFTHandler) HandleVoteWithIL(data []byte, peerID string) error {
	if h.engine == nil {
		return nil
	}

	// (#144) Rate limit per peer
	if peerID != "" && !h.rateTracker.Allow(peerID) {
		log.Debug("[BFTHandler] VoteWithIL rate limit exceeded", "peer", peerID)
		return fmt.Errorf("rate limit: too many BFT messages from peer %s", peerID)
	}

	vote := new(BFTVoteWithIL)
	if err := decodeRLPOrJSON(data, vote); err != nil {
		// Undecodable VoteWithIL = protocol-version gap, not malice.
		// Drop quietly; do NOT MarkInvalid.
		log.Debug("[BFTHandler] Dropping undecodable VoteWithIL message", "err", err, "peer", peerID)
		return nil
	}

	log.Debug("[BFTHandler] Received VoteWithIL",
		"round", vote.Vote.Round,
		"block", vote.Vote.ProposedBlock.Hex()[:16],
		"ilHash", vote.ILSummaryHash.Hex()[:16],
		"peer", peerID)

	if err := h.engine.HandleVoteWithIL(vote); err != nil {
		// FOCIL-not-active is a protocol-version gap, not malice — quiet drop.
		if errors.Is(err, ErrFOCILNotActive) {
			log.Debug("[BFTHandler] Dropping VoteWithIL: FOCIL not active", "peer", peerID)
			return nil
		}
		if peerID != "" {
			h.rateTracker.MarkInvalid(peerID)
		}
		return err
	}
	return nil
}

// BroadcastVote broadcasts a vote to all XDC peers.
func (h *BFTHandler) BroadcastVote(vote *BFTVote) error {
	if h.broadcastFn == nil {
		return nil
	}
	data, err := rlp.EncodeToBytes(vote)
	if err != nil {
		return fmt.Errorf("encode vote: %w", err)
	}
	log.Debug("[BFTHandler] Broadcasting vote", "round", vote.Round)
	return h.broadcastFn(XDPoS2VoteMsg, data)
}

// BroadcastTimeout broadcasts a timeout message to all XDC peers.
func (h *BFTHandler) BroadcastTimeout(timeout *BFTTimeout) error {
	if h.broadcastFn == nil {
		return nil
	}
	data, err := rlp.EncodeToBytes(timeout)
	if err != nil {
		return fmt.Errorf("encode timeout: %w", err)
	}
	log.Debug("[BFTHandler] Broadcasting timeout", "round", timeout.Round)
	return h.broadcastFn(XDPoS2TimeoutMsg, data)
}

// BroadcastSyncInfo broadcasts SyncInfo to all XDC peers.
// SyncInfo is sent to newly connected peers to bring them up to speed.
func (h *BFTHandler) BroadcastSyncInfo() error {
	if h.broadcastFn == nil || h.engine == nil {
		return nil
	}
	data, err := h.engine.GetSyncInfoBytes()
	if err != nil || len(data) == 0 {
		return nil
	}
	log.Debug("[BFTHandler] Broadcasting SyncInfo")
	return h.broadcastFn(XDPoS2SyncInfoMsg, data)
}

// decodeRLPOrJSON tries RLP first, then JSON as fallback.
// XDPoSChain uses RLP for wire encoding.
func decodeRLPOrJSON(data []byte, v interface{}) error {
	if err := rlp.DecodeBytes(data, v); err == nil {
		return nil
	}
	// Fallback to JSON (for testing/debugging)
	return json.Unmarshal(data, v)
}

// GlobalBFTHandler is the package-level BFT handler instance.
// Set during node initialization after the consensus engine is created.
var GlobalBFTHandler *BFTHandler

// InitBFTHandler initializes the global BFT handler.
// Called from the node setup when the XDPoS engine is available.
func InitBFTHandler(broadcastFn func(msgCode uint64, data []byte) error) *BFTHandler {
	GlobalBFTHandler = NewBFTHandler(broadcastFn)
	return GlobalBFTHandler
}
