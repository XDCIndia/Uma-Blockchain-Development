// Copyright 2024 The Erigon Authors
// This file is part of Erigon.
//
// Erigon is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// Erigon is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with Erigon. If not, see <http://www.gnu.org/licenses/>.

package sentry

import (
	"bytes"
	"container/heap"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"slices"
	"sort"
	"sync"
	"syscall"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/erigontech/erigon/common"
	"github.com/erigontech/erigon/common/dir"
	"github.com/erigontech/erigon/common/log/v3"
	"github.com/erigontech/erigon/db/datadir"
	"github.com/erigontech/erigon/diagnostics/diaglib"
	"github.com/erigontech/erigon/execution/rlp"
	"github.com/erigontech/erigon/node/direct"
	"github.com/erigontech/erigon/node/gointerfaces"
	"github.com/erigontech/erigon/node/gointerfaces/grpcutil"
	"github.com/erigontech/erigon/node/gointerfaces/sentryproto"
	"github.com/erigontech/erigon/node/gointerfaces/typesproto"
	"github.com/erigontech/erigon/p2p"
	"github.com/erigontech/erigon/p2p/dnsdisc"
	"github.com/erigontech/erigon/p2p/enode"
	"github.com/erigontech/erigon/p2p/protocols/eth"
	"github.com/erigontech/erigon/p2p/protocols/wit"

	_ "github.com/erigontech/erigon/polygon/chain" // Register Polygon chains
)

const (
	// handshakeTimeout is the maximum allowed time for the `eth` handshake to
	// complete before dropping the connection.= as malicious.
	handshakeTimeout = 5 * time.Second
	// ethProtocolTimeout is the maximum allowed time for the ETH protocol to be ready
	// before dropping the connection. This prevents goroutine leaks and DOS attacks.
	ethProtocolTimeout = 30 * time.Second
	maxPermitsPerPeer  = 4 // How many outstanding requests per peer we may have
	// xdcMinBlockRouteTolerance is how far a peer's recorded Height() may lag a
	// body/header batch top (minBlock) and still be routed a request, on XDC
	// sentries only (#131). net5050 advances ~1 block/2s; a peer whose recorded
	// height trails the batch top by this many blocks has almost certainly already
	// received those bodies by the time the request lands. ~one epoch's worth of
	// slack absorbs the reactive-height race without admitting genuinely-behind peers.
	xdcMinBlockRouteTolerance = 256
)

// PeerInfo collects various extra bits of information about the peer,
// for example deadlines that is used for regulating requests sent to the peer
type PeerInfo struct {
	peer                  *p2p.Peer
	lock                  sync.RWMutex
	deadlines             []time.Time // Request deadlines
	latestDealine         time.Time
	minBlock, height      uint64
	rw                    p2p.MsgReadWriter
	protocol, witProtocol uint
	knownWitnesses        *wit.KnownCache // Set of witness hashes (`witness.Headers[0].Hash()`) known to be known by this peer
	ethReady              chan struct{}
	ethReadyOnce          sync.Once

	ctx       context.Context
	ctxCancel context.CancelFunc

	// this channel is closed on Remove()
	removed      chan struct{}
	removeReason *p2p.PeerError
	removeOnce   sync.Once

	// each peer has own worker (goroutine) - all funcs from this queue will execute on this worker
	// if this queue is full (means peer is slow) - old messages will be dropped
	// channel closed on peer remove
	tasks chan func()

	// XDC keepalive: track last activity to prevent 30s frameReadTimeout disconnects
	lastActivity time.Time

	// capabilities is the bitmap of peer capability bits negotiated during the
	// eth handshake (see eth.CapabilityFOCIL). Currently FOCIL (EIP-7805) is
	// the only negotiated bit. Guarded by lock.
	capabilities uint32
}

type PeerRef struct {
	pi     *PeerInfo
	height uint64
}

// WitnessRequest tracks when a witness request was initiated (for deduplication and cleanup)
type WitnessRequest struct {
	RequestedAt time.Time
}

// PeersByMinBlock is the priority queue of peers. Used to select certain number of peers considered to be "best available"
type PeersByMinBlock []PeerRef

// Len (part of heap.Interface) returns the current size of the best peers queue
func (bp PeersByMinBlock) Len() int {
	return len(bp)
}

// Less (part of heap.Interface) compares two peers
func (bp PeersByMinBlock) Less(i, j int) bool {
	return bp[i].height < bp[j].height
}

// Swap (part of heap.Interface) moves two peers in the queue into each other's places.
func (bp PeersByMinBlock) Swap(i, j int) {
	bp[i], bp[j] = bp[j], bp[i]
}

// Push (part of heap.Interface) places a new peer onto the end of queue.
func (bp *PeersByMinBlock) Push(x any) {
	// Push and Pop use pointer receivers because they modify the slice's length,
	// not just its contents.
	p := x.(PeerRef)
	*bp = append(*bp, p)
}

// Pop (part of heap.Interface) removes the first peer from the queue
func (bp *PeersByMinBlock) Pop() any {
	old := *bp
	n := len(old)
	x := old[n-1]
	old[n-1] = PeerRef{} // avoid memory leak
	*bp = old[0 : n-1]
	return x
}

func NewPeerInfo(peer *p2p.Peer, rw p2p.MsgReadWriter) *PeerInfo {
	ctx, cancel := context.WithCancel(context.Background())

	p := &PeerInfo{
		peer:           peer,
		rw:             rw,
		ethReady:       make(chan struct{}),
		knownWitnesses: wit.NewKnownCache(wit.MaxKnownWitnesses),
		removed:        make(chan struct{}),
		tasks:          make(chan func(), 32),
		ctx:            ctx,
		ctxCancel:      cancel,
		lastActivity:   time.Now(), // Initialize with current time
	}

	p.lock.RLock()
	t := p.tasks
	p.lock.RUnlock()

	go func() { // each peer has own worker, then slow
		for f := range t {
			f()
		}
	}()
	return p
}

func (pi *PeerInfo) Close() {
	pi.lock.Lock()
	defer pi.lock.Unlock()
	if pi.tasks != nil {
		close(pi.tasks)
		// Setting this to nil because other functions detect the closure of the channel by checking pi.tasks == nil
		pi.tasks = nil
	}
}

func (pi *PeerInfo) ID() [64]byte {
	return pi.peer.Pubkey()
}

// AddDeadline adds given deadline to the list of deadlines
// Deadlines must be added in the chronological order for the function
// ClearDeadlines to work correctly (it uses binary search)
func (pi *PeerInfo) AddDeadline(deadline time.Time) {
	pi.lock.Lock()
	defer pi.lock.Unlock()
	pi.deadlines = append(pi.deadlines, deadline)
	pi.latestDealine = deadline
}

func (pi *PeerInfo) Height() uint64 {
	pi.lock.RLock()
	defer pi.lock.RUnlock()
	return pi.height
}

// SetEthProtocol sets protocol version and marks the ETH protocol as ready
func (pi *PeerInfo) SetEthProtocol(version uint) {
	if version == 0 {
		return
	}

	pi.lock.Lock()
	pi.protocol = version
	pi.lock.Unlock()

	pi.ethReadyOnce.Do(func() { close(pi.ethReady) })
}

// SetCapabilities stores the capability bitmap negotiated with the peer
// during the eth handshake. See eth.CapabilityFOCIL.
func (pi *PeerInfo) SetCapabilities(caps uint32) {
	pi.lock.Lock()
	pi.capabilities = caps
	pi.lock.Unlock()
}

// Capabilities returns the capability bitmap negotiated with the peer.
func (pi *PeerInfo) Capabilities() uint32 {
	pi.lock.RLock()
	defer pi.lock.RUnlock()
	return pi.capabilities
}

// SupportsFOCIL reports whether FOCIL (EIP-7805) was negotiated with this
// peer. Mirrors geth eth/peer.go SupportsFOCIL.
func (pi *PeerInfo) SupportsFOCIL() bool {
	return eth.SupportsFOCIL(pi.Capabilities())
}

// WaitForEth blocks until the ETH handshake completes or returns a disconnect reason
func (pi *PeerInfo) WaitForEth(ctx context.Context) *p2p.PeerError {
	if !pi.peer.RunningProtocol(eth.ProtocolName) {
		return p2p.NewPeerError(p2p.PeerErrorDiscReason, p2p.DiscProtocolError, nil, "wit protocol requires eth capability")
	}

	pi.lock.RLock()
	ready := pi.protocol != 0
	readyCh := pi.ethReady
	pi.lock.RUnlock()

	if ready {
		return nil
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, ethProtocolTimeout)
	defer cancel()

	select {
	case <-readyCh:
		return nil
	case <-pi.removed:
		return pi.RemoveReason()
	case <-timeoutCtx.Done():
		return p2p.NewPeerError(p2p.PeerErrorDiscReason, p2p.DiscQuitting, timeoutCtx.Err(), "wit protocol waiting for eth handshake cancelled")
	}
}

// SetIncreasedHeight updates PeerInfo.height only if newHeight is higher (threadsafe)
func (pi *PeerInfo) SetIncreasedHeight(newHeight uint64) {
	pi.lock.Lock()
	if pi.height < newHeight {
		pi.height = newHeight
	}
	pi.lock.Unlock()
}

// MinBlock gets earliest block for eth/69 peers, falls back to height if not available
// We use this to select a peer, fallback behaviour is valid since it will give us potentially
// fewer peers but the peers will still be valid.
func (pi *PeerInfo) MinBlock() uint64 {
	pi.lock.RLock()
	defer pi.lock.RUnlock()

	if pi.minBlock != 0 {
		return pi.minBlock
	}
	return pi.height
}

// SetBlockRange updates minBlock and (monotonically) increases height under a single lock
func (pi *PeerInfo) SetBlockRange(newMinBlock, newHeight uint64) {
	pi.lock.Lock()
	defer pi.lock.Unlock()
	pi.minBlock = newMinBlock
	if pi.height < newHeight {
		pi.height = newHeight
	}
}

// SetMinimumBlock updates PeerInfo.minBlock from BlockRangeUpdate message
func (pi *PeerInfo) SetMinimumBlock(newMinBlock uint64) {
	pi.lock.Lock()
	pi.minBlock = newMinBlock
	pi.lock.Unlock()
}

// ClearDeadlines goes through the deadlines of
// given peers and removes the ones that have passed
// Optionally, it also clears one extra deadline - this is used when response is received
// It returns the number of deadlines left
func (pi *PeerInfo) ClearDeadlines(now time.Time, givePermit bool) int {
	pi.lock.Lock()
	defer pi.lock.Unlock()
	// Look for the first deadline which is not passed yet
	firstNotPassed := sort.Search(len(pi.deadlines), func(i int) bool {
		return pi.deadlines[i].After(now)
	})
	cutOff := firstNotPassed
	if cutOff < len(pi.deadlines) && givePermit {
		cutOff++
	}
	pi.deadlines = pi.deadlines[cutOff:]
	return len(pi.deadlines)
}

func (pi *PeerInfo) LatestDeadline() time.Time {
	pi.lock.RLock()
	defer pi.lock.RUnlock()
	return pi.latestDealine
}

func (pi *PeerInfo) Remove(reason *p2p.PeerError) {
	pi.removeOnce.Do(func() {
		pi.removeReason = reason
		close(pi.removed)
		pi.ctxCancel()
		pi.peer.Disconnect(reason)
	})
}

func (pi *PeerInfo) Async(f func(), logger log.Logger) {
	pi.lock.Lock()
	defer pi.lock.Unlock()
	if pi.tasks == nil {
		// Too late, the task channel has been closed
		return
	}
	select {
	case <-pi.removed: // noop if peer removed
	case <-pi.ctx.Done():
		if pi.tasks != nil {
			close(pi.tasks)
			// Setting this to nil because other functions detect the closure of the channel by checking pi.tasks == nil
			pi.tasks = nil
		}
	case pi.tasks <- f:
		if len(pi.tasks) == cap(pi.tasks) { // if channel full - discard old messages
			for i := 0; i < cap(pi.tasks)/2; i++ {
				select {
				case <-pi.tasks:
				default:
				}
			}
			logger.Trace("[sentry] slow peer or too many requests, dropping its old requests", "name", pi.peer.Name())
		}
	}
}

func (pi *PeerInfo) RemoveReason() *p2p.PeerError {
	select {
	case <-pi.removed:
		return pi.removeReason
	default:
		return nil
	}
}

func (pi *PeerInfo) AddKnownWitness(hash common.Hash) {
	pi.lock.Lock()
	defer pi.lock.Unlock()
	pi.knownWitnesses.Add(hash)
}

// UpdateLastActivity updates the last activity timestamp for keepalive tracking
func (pi *PeerInfo) UpdateLastActivity() {
	pi.lock.Lock()
	defer pi.lock.Unlock()
	pi.lastActivity = time.Now()
}

// LastActivity returns the last activity timestamp
func (pi *PeerInfo) LastActivity() time.Time {
	pi.lock.RLock()
	defer pi.lock.RUnlock()
	return pi.lastActivity
}

// IsIdle returns true if peer has been idle for longer than the given duration
func (pi *PeerInfo) IsIdle(idleDuration time.Duration) bool {
	pi.lock.RLock()
	defer pi.lock.RUnlock()
	if pi.lastActivity.IsZero() {
		return true // Never had activity, consider idle
	}
	return time.Since(pi.lastActivity) > idleDuration
}

// StartXDCKeepalive starts a goroutine that sends periodic GetBlockHeaders requests
// to keep the connection alive. XDC geth has a 30s frameReadTimeout, so we send
// keepalive every 20s if idle for more than 15s.
func (ss *GrpcServer) StartXDCKeepalive(peerInfo *PeerInfo, protocol uint, headHash common.Hash) {
	// Run for XDC protocols, OR for any peer when this is an XDC deployment
	// (ss.isXDC) — XDC nodes enforce the 30s frameReadTimeout on standard
	// eth/69+ connections too, so those need the keepalive as well (#260).
	if !IsXDCProtocol(protocol) && !ss.isXDC {
		return
	}

	logger := ss.logger
	peerID := peerInfo.ID()
	printablePeerID := hex.EncodeToString(peerID[:])

	go func() {
		// Send keepalive UNCONDITIONALLY every 10s. XDC peers have a read timeout
		// (frameReadTimeout) and even though DevP2P pings every 15s should keep
		// the TCP connection alive, sending protocol-level messages ensures the
		// peer's sub-protocol layer also considers us active. No idle check —
		// always send so the peer never sees a gap in protocol traffic.
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()

		logger.Debug("[XDC-KEEPALIVE] Started unconditional keepalive goroutine", "peerID", printablePeerID[:16], "protocol", protocol)

		for {
			select {
			case <-ticker.C:
				// Check if peer is still valid
				if peerInfo.RemoveReason() != nil {
					logger.Debug("[XDC-KEEPALIVE] Peer removed, stopping keepalive", "peerID", printablePeerID[:16])
					return
				}

				// Build GetBlockHeaders request (1 block) to keep connection alive
				var (
					msgCode uint64
					b       []byte
					err     error
				)

				msgCode = eth.GetBlockHeadersMsg
				if eth.IsXDCProtocol(protocol) || protocol <= 63 {
					// XDC protocols (100, 63, 62) use legacy format (no request-ID)
					b, err = rlp.EncodeToBytes(&eth.GetBlockHeadersPacket{
						Origin:  eth.HashOrNumber{Hash: headHash},
						Amount:  1,
						Skip:    0,
						Reverse: false,
					})
				} else {
					// eth/66+ uses request-ID format
					b, err = rlp.EncodeToBytes(&eth.GetBlockHeadersPacket66{
						RequestId: rand.Uint64(), // nolint: gosec
						GetBlockHeadersPacket: &eth.GetBlockHeadersPacket{
							Origin:  eth.HashOrNumber{Hash: headHash},
							Amount:  1,
							Skip:    0,
							Reverse: false,
						},
					})
				}

				if err != nil {
					logger.Warn("[XDC-KEEPALIVE] Failed to encode keepalive request", "peerID", printablePeerID[:16], "err", err)
					continue
				}

				// Write directly to the peer's MsgReadWriter via the Async task queue.
				// This is faster than going through gRPC SendMessageById.
				peerInfo.Async(func() {
					writeErr := peerInfo.rw.WriteMsg(p2p.Msg{
						Code:    msgCode,
						Size:    uint32(len(b)),
						Payload: bytes.NewReader(b),
					})
					if writeErr != nil {
						logger.Debug("[XDC-KEEPALIVE] Failed to write keepalive", "peerID", printablePeerID[:16], "err", writeErr)
					} else {
						peerInfo.UpdateLastActivity()
						logger.Trace("[XDC-KEEPALIVE] Sent keepalive GetBlockHeaders", "peerID", printablePeerID[:16])
					}
				}, logger)

			case <-peerInfo.removed:
				logger.Debug("[XDC-KEEPALIVE] Peer removed, stopping keepalive", "peerID", printablePeerID[:16])
				return
			case <-peerInfo.ctx.Done():
				logger.Debug("[XDC-KEEPALIVE] Context cancelled, stopping keepalive", "peerID", printablePeerID[:16])
				return
			}
		}
	}()
}

// ConvertH512ToPeerID ensures the return type is [64]byte
// so that short variable declarations will still be formatted as hex in logs
func ConvertH512ToPeerID(h512 *typesproto.H512) [64]byte {
	return gointerfaces.ConvertH512ToHash(h512)
}

func makeP2PServer(
	p2pConfig p2p.Config,
	bootnodes []string,
	protocols []p2p.Protocol,
) (*p2p.Server, error) {
	if len(p2pConfig.BootstrapNodes) == 0 && len(bootnodes) > 0 {
		bootstrapNodes, err := enode.ParseNodesFromURLs(bootnodes)
		if err != nil {
			return nil, fmt.Errorf("bad bootnodes option: %w", err)
		}
		p2pConfig.BootstrapNodes = bootstrapNodes
		p2pConfig.BootstrapNodesV5 = bootstrapNodes
	}
	p2pConfig.Protocols = protocols
	return &p2p.Server{Config: p2pConfig}, nil
}

func runPeer(
	ctx context.Context,
	peerID [64]byte,
	cap p2p.Cap,
	rw p2p.MsgReadWriter,
	peerInfo *PeerInfo,
	send func(msgId sentryproto.MessageId, peerID [64]byte, b []byte),
	hasSubscribers func(msgId sentryproto.MessageId) bool,
	logger log.Logger,
) *p2p.PeerError {
	protocol := cap.Version
	// Resolve the per-protocol message-id mapping once. XDC chains negotiate
	// legacy eth/62,63 (and xdpos2/100) which are absent from eth.ToProto;
	// they must be resolved via eth.XDCToProto instead. Without this, inbound
	// messages on protocol 63 (e.g. BlockHeadersMsg) map to MessageId 0 and get
	// discarded, so peers never promote to GoodPeer and headers never flow (#260).
	toProto := eth.ToProto[protocol]
	if eth.IsXDCProtocol(protocol) {
		if m, ok := eth.XDCToProto[protocol]; ok {
			toProto = m
		}
	}
	printTime := time.Now().Add(time.Minute)
	peerPrinted := false
	defer func() {
		select { // don't print logs if we stopping
		case <-ctx.Done():
			return
		default:
		}
		if peerPrinted {
			logger.Trace("Peer disconnected", "id", hex.EncodeToString(peerID[:]), "name", peerInfo.peer.Fullname())
		}
	}()

	for {
		if !peerPrinted {
			if time.Now().After(printTime) {
				logger.Trace("Peer stable", "id", hex.EncodeToString(peerID[:]), "name", peerInfo.peer.Fullname())
				peerPrinted = true
			}
		}
		if err := common.Stopped(ctx.Done()); err != nil {
			return p2p.NewPeerError(p2p.PeerErrorDiscReason, p2p.DiscQuitting, ctx.Err(), "sentry.runPeer: context stopped")
		}
		if err := peerInfo.RemoveReason(); err != nil {
			return err
		}

		msg, err := rw.ReadMsg()
		if err != nil {
			return p2p.NewPeerError(p2p.PeerErrorMessageReceive, p2p.DiscNetworkError, err, "sentry.runPeer: ReadMsg error")
		}

		if msg.Size > eth.ProtocolMaxMsgSize {
			msg.Discard()
			return p2p.NewPeerError(p2p.PeerErrorMessageSizeLimit, p2p.DiscSubprotocolError, nil, fmt.Sprintf("sentry.runPeer: message is too large %d, limit %d", msg.Size, eth.ProtocolMaxMsgSize))
		}

		givePermit := false
		switch msg.Code {
		case eth.StatusMsg:
			msg.Discard()
			// Status messages should never arrive after the handshake
			return p2p.NewPeerError(p2p.PeerErrorStatusUnexpected, p2p.DiscSubprotocolError, nil, "sentry.runPeer: unexpected status message")
		case eth.GetBlockHeadersMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}

			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(toProto[msg.Code], peerID, b)
		case eth.BlockHeadersMsg:
			msgID := toProto[msg.Code]
			if msgID == 0 {
				logger.Warn("[sentry] missing ToProto mapping", "protocol", protocol, "msgCode", msg.Code)
				msg.Discard()
				continue
			}
			if !hasSubscribers(msgID) {
				logger.Trace("[sentry] BlockHeadersMsg dropped (no subscribers)", "protocol", protocol, "msgID", msgID.String(), "size", msg.Size, "peer", fmt.Sprintf("%x", peerID)[:16])
				msg.Discard()
				continue
			}
			logger.Debug("[sentry] BlockHeadersMsg inbound", "protocol", protocol, "msgID", msgID.String(), "size", msg.Size, "peer", fmt.Sprintf("%x", peerID)[:16])
			givePermit = true
			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(msgID, peerID, b)
		case eth.GetBlockBodiesMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}
			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(toProto[msg.Code], peerID, b)
		case eth.BlockBodiesMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}
			givePermit = true
			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(toProto[msg.Code], peerID, b)
		case eth.GetReceiptsMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}
			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(toProto[msg.Code], peerID, b)
			//log.Info(fmt.Sprintf("[%s] GetReceiptsMsg", peerID))
		case eth.ReceiptsMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}
			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(toProto[msg.Code], peerID, b)
			//log.Info(fmt.Sprintf("[%s] ReceiptsMsg", peerID))
		case eth.NewBlockHashesMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}
			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			//log.Debug("NewBlockHashesMsg from", "peerId", fmt.Sprintf("%x", peerID)[:20], "name", peerInfo.peer.Name())
			send(toProto[msg.Code], peerID, b)
		case eth.NewBlockMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}
			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			//log.Debug("NewBlockMsg from", "peerId", fmt.Sprintf("%x", peerID)[:20], "name", peerInfo.peer.Name())
			send(toProto[msg.Code], peerID, b)
		case eth.NewPooledTransactionHashesMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}

			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(toProto[msg.Code], peerID, b)
		case eth.GetPooledTransactionsMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}

			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(toProto[msg.Code], peerID, b)
		case eth.TransactionsMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}

			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(toProto[msg.Code], peerID, b)
		case eth.PooledTransactionsMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}

			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(toProto[msg.Code], peerID, b)
		case eth.BlockRangeUpdateMsg:
			if !hasSubscribers(toProto[msg.Code]) {
				continue
			}

			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error("reading msg into bytes", "peerId", hex.EncodeToString(peerID[:]), "err", err)
			}
			send(toProto[msg.Code], peerID, b)
		case eth.XDPoS2VoteMsg, eth.XDPoS2TimeoutMsg, eth.XDPoS2SyncInfoMsg,
			eth.XDPoS3InclusionListMsg, eth.XDPoS3VoteWithILMsg:
			// XDPoS V2 BFT messages — route to GlobalBFTHandler (#153)
			// XDPoS3 FOCIL messages (0xe3/0xe4) are routed the same way; the
			// BFTHandler quietly drops them when FOCIL is not active on the
			// local chain (ErrFOCILNotActive → no MarkInvalid, no ban).
			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error("[p2p] XDPoS BFT read error", "peerId", hex.EncodeToString(peerID[:]), "err", err)
				msg.Discard()
				continue
			}
			if h := eth.GlobalBFTHandler; h != nil {
				peerStr := hex.EncodeToString(peerID[:])
				switch msg.Code {
				case eth.XDPoS2VoteMsg:
					if err := h.HandleVote(b, peerStr); err != nil {
						logger.Debug("[p2p] XDPoS BFT vote error", "peer", peerStr, "err", err)
					}
				case eth.XDPoS2TimeoutMsg:
					if err := h.HandleTimeout(b, peerStr); err != nil {
						logger.Debug("[p2p] XDPoS BFT timeout error", "peer", peerStr, "err", err)
					}
				case eth.XDPoS2SyncInfoMsg:
					if err := h.HandleSyncInfo(b, peerStr); err != nil {
						logger.Debug("[p2p] XDPoS BFT syncinfo error", "peer", peerStr, "err", err)
					}
				case eth.XDPoS3InclusionListMsg:
					if err := h.HandleInclusionList(b, peerStr); err != nil {
						logger.Debug("[p2p] XDPoS3 FOCIL inclusion-list error", "peer", peerStr, "err", err)
					}
				case eth.XDPoS3VoteWithILMsg:
					if err := h.HandleVoteWithIL(b, peerStr); err != nil {
						logger.Debug("[p2p] XDPoS3 FOCIL vote-with-IL error", "peer", peerStr, "err", err)
					}
				}
			}
		default:
			logger.Error(fmt.Sprintf("[p2p] Unknown message code: %d, peerID=%v", msg.Code, hex.EncodeToString(peerID[:])))
		}

		msgType := toProto[msg.Code]
		msgCap := cap.String()

		trackPeerStatistics(peerInfo.peer.Fullname(), peerInfo.peer.ID().String(), true, msgType.String(), msgCap, int(msg.Size))

		msg.Discard()
		peerInfo.ClearDeadlines(time.Now(), givePermit)
	}
}

func trackPeerStatistics(peerName string, peerID string, inbound bool, msgType string, msgCap string, bytes int) {
	isDiagEnabled := diaglib.TypeOf(diaglib.PeerStatisticMsgUpdate{}).Enabled()
	if isDiagEnabled {
		stats := diaglib.PeerStatisticMsgUpdate{
			PeerName: peerName,
			PeerID:   peerID,
			Inbound:  inbound,
			MsgType:  msgType,
			MsgCap:   msgCap,
			Bytes:    bytes,
			PeerType: "Sentry",
		}

		diaglib.Send(stats)
	}
}
func runWitPeer(
	ctx context.Context,
	peerID [64]byte,
	rw p2p.MsgReadWriter,
	peerInfo *PeerInfo,
	send func(msgId sentryproto.MessageId, peerID [64]byte, b []byte),
	hasSubscribers func(msgId sentryproto.MessageId) bool,
	getWitnessRequest func(hash common.Hash, peerID [64]byte) bool,
	logger log.Logger,
) *p2p.PeerError {
	if err := peerInfo.WaitForEth(ctx); err != nil {
		return err
	}

	protocol := uint(wit.WIT1)
	pubkey := peerInfo.peer.Pubkey()
	logger.Debug("[wit] wit protocol active", "peer", hex.EncodeToString(pubkey[:]), "version", protocol)
	for {
		if err := common.Stopped(ctx.Done()); err != nil {
			return p2p.NewPeerError(p2p.PeerErrorDiscReason, p2p.DiscQuitting, ctx.Err(), "sentry.runPeer: context stopped")
		}
		if err := peerInfo.RemoveReason(); err != nil {
			return err
		}

		msg, err := rw.ReadMsg()
		if err != nil {
			return p2p.NewPeerError(p2p.PeerErrorMessageReceive, p2p.DiscNetworkError, err, "sentry.runPeer: ReadMsg error")
		}

		if msg.Size > wit.MaxMessageSize {
			msg.Discard()
			return p2p.NewPeerError(p2p.PeerErrorMessageSizeLimit, p2p.DiscSubprotocolError, nil, fmt.Sprintf("sentry.runPeer: message is too large %d, limit %d", msg.Size, eth.ProtocolMaxMsgSize))
		}

		switch msg.Code {
		case wit.GetWitnessMsg, wit.WitnessMsg:
			if !hasSubscribers(wit.ToProto[protocol][msg.Code]) {
				continue
			}

			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}
			send(wit.ToProto[protocol][msg.Code], peerID, b)
		case wit.NewWitnessMsg:
			// add hashes to peer
			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}

			var query wit.NewWitnessPacket
			if err := rlp.DecodeBytes(b, &query); err != nil {
				logger.Error("decoding NewWitnessMsg: %w, data: %x", err, b)
				return p2p.NewPeerError(p2p.PeerErrorInvalidMessage, p2p.DiscSubprotocolError, err, "decoding NewWitnessMsg")
			}

			peerInfo.AddKnownWitness(query.Witness.Header().Hash())

			// send to client to add witness to db
			if !hasSubscribers(wit.ToProto[protocol][msg.Code]) {
				continue
			}
			send(wit.ToProto[protocol][msg.Code], peerID, b)
		case wit.NewWitnessHashesMsg:
			// add hashes to peer
			b := make([]byte, msg.Size)
			if _, err := io.ReadFull(msg.Payload, b); err != nil {
				logger.Error(fmt.Sprintf("%s: reading msg into bytes: %v", hex.EncodeToString(peerID[:]), err))
			}

			var query wit.NewWitnessHashesPacket
			if err := rlp.DecodeBytes(b, &query); err != nil {
				logger.Error("decoding NewWitnessHashesMsg: %w, data: %x", err, b)
				return p2p.NewPeerError(p2p.PeerErrorInvalidMessage, p2p.DiscSubprotocolError, err, "decoding NewWitnessHashesMsg")
			}

			for _, hash := range query.Hashes {
				peerInfo.AddKnownWitness(hash)
			}

			// process each announced block hash with deduplication
			for _, hash := range query.Hashes {
				shouldRequest := getWitnessRequest(hash, peerID)
				if !shouldRequest {
					continue // already being requested by another peer
				}

				// send GetWitnessMsg request starting from page 0
				getWitnessReq := wit.GetWitnessPacket{
					RequestId: rand.Uint64(),
					GetWitnessRequest: &wit.GetWitnessRequest{
						WitnessPages: []wit.WitnessPageRequest{
							{
								Hash: hash,
								Page: 0,
							},
						},
					},
				}

				reqData, err := rlp.EncodeToBytes(&getWitnessReq)
				if err != nil {
					logger.Error("encoding GetWitnessMsg request", "err", err, "hash", hash)
					continue
				}

				if err := rw.WriteMsg(p2p.Msg{
					Code:    wit.GetWitnessMsg,
					Size:    uint32(len(reqData)),
					Payload: bytes.NewReader(reqData),
				}); err != nil {
					logger.Debug("sending GetWitnessMsg request", "err", err, "hash", hash)
				} else {
					logger.Debug("sent GetWitnessMsg request", "hash", hash, "page", 0, "peer", hex.EncodeToString(peerID[:]))
				}
			}
		default:
			logger.Error(fmt.Sprintf("%s: unknown message code: %d", hex.EncodeToString(pubkey[:]), msg.Code))
		}
	}
}

func grpcSentryServer(ctx context.Context, sentryAddr string, ss *GrpcServer, healthCheck bool) (*grpc.Server, error) {
	// STARTING GRPC SERVER
	ss.logger.Info("Starting Sentry gRPC server", "on", sentryAddr)
	listenConfig := net.ListenConfig{
		Control: func(network, address string, _ syscall.RawConn) error {
			log.Info("[p2p] Sentry gRPC received connection", "via", network, "from", address)
			return nil
		},
	}
	lis, err := listenConfig.Listen(ctx, "tcp", sentryAddr)
	if err != nil {
		return nil, fmt.Errorf("could not create Sentry P2P listener: %w, addr=%s", err, sentryAddr)
	}
	grpcServer := grpcutil.NewServer(100, nil)
	sentryproto.RegisterSentryServer(grpcServer, ss)
	var healthServer *health.Server
	if healthCheck {
		healthServer = health.NewServer()
		grpc_health_v1.RegisterHealthServer(grpcServer, healthServer)
	}

	go func() {
		if healthCheck {
			defer healthServer.Shutdown()
		}
		if err1 := grpcServer.Serve(lis); err1 != nil {
			ss.logger.Error("Sentry gRPC server fail", "err", err1)
		}
	}()
	return grpcServer, nil
}

func NewGrpcServer(ctx context.Context, dialCandidates func() enode.Iterator, readNodeInfo func() *eth.NodeInfo, cfg *p2p.Config, protocols []uint, logger log.Logger, bootnodes []string, dnsNetwork string) *GrpcServer {
	ss := &GrpcServer{
		ctx:                   ctx,
		p2p:                   cfg,
		peersStreams:          NewPeersStreams(),
		logger:                logger,
		goodPeers:             make(map[[64]byte]*PeerInfo),
		activeWitnessRequests: make(map[common.Hash]*WitnessRequest),
		bootnodes:             bootnodes,
		dnsNetwork:            dnsNetwork,
	}

	// Detect an XDC deployment: if any advertised protocol is an XDC protocol
	// (eth/62, eth/63, xdpos2/100), every peer we talk to is an XDC node and
	// enforces a 30s frameReadTimeout — so keepalive must run on all of them,
	// even ones negotiated to standard eth/69+ (#260).
	//
	// In-process Erigon runs ONE GrpcServer per advertised protocol (this server
	// may carry only []uint{69}), so the per-server `protocols` arg alone can hide
	// the XDC capability. The authoritative signal is the node's full advertised
	// set in cfg.ProtocolVersion ([69,68,63] for XDC) — check both.
	for _, set := range [][]uint{protocols, cfg.ProtocolVersion} {
		for _, p := range set {
			if eth.IsXDCProtocol(p) {
				ss.isXDC = true
				break
			}
		}
	}

	var disc enode.Iterator
	if dialCandidates != nil {
		disc = dialCandidates()
	} else {
		disc, _ = setupDiscovery(ss.p2p.DiscoveryDNS)
	}

	// Register handlers for ALL supported protocol versions.
	// This allows the P2P server to advertise multiple capabilities (eth/62, eth/63, eth/66, xdpos2/100)
	// and negotiate the best common protocol with each peer.
	for _, protocol := range protocols {
		protocol := protocol // capture loop variable
		// Resolve the advertised capability Length. eth.ProtocolLengths only
		// has entries for the standard protocols (eth/68, eth/69); the XDC
		// legacy protocols (eth/62, eth/63, xdpos2/100) live in
		// eth.XDCProtocolLengths. Without this, an XDC protocol would advertise
		// Length 0, making the negotiated capability unusable (#260).
		capLength := eth.ProtocolLengths[protocol]
		if eth.IsXDCProtocol(protocol) {
			if l, ok := eth.XDCProtocolLengths[protocol]; ok {
				capLength = l
			}
		}
		ss.Protocols = append(ss.Protocols, p2p.Protocol{
			Name:           eth.ProtocolName,
			Version:        protocol,
			Length:         capLength,
			DialCandidates: disc,
			Run: func(peer *p2p.Peer, rw p2p.MsgReadWriter) *p2p.PeerError {
				peerID := peer.Pubkey()
				printablePeerID := hex.EncodeToString(peerID[:])
				logger.Trace("[p2p] start with peer", "peerId", printablePeerID)
				status := ss.GetStatus()
				if status == nil {
					return p2p.NewPeerError(p2p.PeerErrorLocalStatusNeeded, p2p.DiscProtocolError, nil, "could not get status message from core")
				}

				var minBlock, latestBlock uint64
				var xdcHeadHash common.Hash // Store XDC head hash for keepalive
			if IsXDCProtocol(protocol) {
				// XDC handshake (eth/62, eth/63, XDPOS2/100, XDPOS3/101 without ForkID).
				// MUST check before ETH69 because XDPOS2 (100) >= ETH69 (69).
					statusPacket62, err := handShakeXDC(ctx, status, rw, protocol, protocol, handshakeTimeout)
					if err != nil {
						return err
					}

					// CONSENSUS/SYNC FIX (#131): do NOT use the peer's TD as its block
					// height. erigon assumed XDC peers set Status.TD = block number, but
					// legacy XDPoSChain has mixed per-block difficulty (in-turn vs
					// out-of-turn), so TD > height (live: height 50917 / TD 59010, ratio
					// ~1.16). Seeding peer height with TD made the header-download skeleton
					// target an unreachable phantom block: the node caught up to the
					// tip-at-connect then stalled forever ("No block headers to write"),
					// and the monotonic SetBlockRange made the phantom sticky — it even
					// rejected the CORRECT height delivered by BFT votes (real < phantom TD).
					// Seed the height at the genesis floor instead; the real, advancing
					// height is supplied by the peer's BFT votes (OnBFTBlockSeen ->
					// SetPeerLatestBlock), which carry true block numbers and monotonically
					// track the live tip. eth/69 peers use Status.LatestBlock directly (below)
					// and are unaffected.
					if statusPacket62.TD != nil {
						minBlock = 1           // XDC peers always have at least genesis
						latestBlock = minBlock // NOT TD — real height comes from BFT votes (#131)
						xdcHeadHash = statusPacket62.Head
						logger.Info("[XDC-DEBUG] Peer handshake complete (height seeded at genesis floor; real height from BFT votes, NOT TD)", "peerID", printablePeerID[:16], "peerTD", statusPacket62.TD, "minBlock", minBlock, "head", statusPacket62.Head.Hex()[:18])
					} else {
						logger.Warn("[XDC-DEBUG] Peer TD is nil!", "peerID", printablePeerID[:16])
					}
				} else if protocol >= direct.ETH69 {
					statusPacket69, err := handShake[eth.StatusPacket69](ctx, status, rw, protocol, protocol, encodeStatusPacket69, compatStatusPacket69, handshakeTimeout)
					if err != nil {
						return err
					}

					minBlock = statusPacket69.MinimumBlock
					latestBlock = statusPacket69.LatestBlock
					// Capture the head hash so the XDC keepalive (below) can send a
					// valid 1-header request on this eth/69 connection (#260).
					xdcHeadHash = statusPacket69.LatestBlockHash
				} else {
					statusPacket, err := handShake[eth.StatusPacket](ctx, status, rw, protocol, protocol, encodeStatusPacket, compatStatusPacket, handshakeTimeout)
					if err != nil {
						return err
					}

					_ = statusPacket // statusPacket.Head can be used if needed
				}

				// handshake is successful - register peer FIRST before any message sending
				logger.Trace("[p2p] Received status message OK", "peerId", printablePeerID, "name", peer.Name(), "caps", peer.Caps())
				peerInfo, err := ss.getOrCreatePeer(peer, rw, eth.ProtocolName)
				if err != nil {
					return err
				}
				peerInfo.SetEthProtocol(protocol)
				// Negotiate FOCIL capability (EIP-7805), mirroring geth
				// eth/peer.go: effective capability = local fork activation AND
				// xdpos3/101 negotiated version. No-op (capabilities=0) on
				// pre-FOCIL chains — backward compatible with legacy peers.
				peerInfo.SetCapabilities(NegotiateCapabilities(protocol))

				if protocol >= direct.ETH69 || IsXDCProtocol(protocol) {
					// ETH69+ handshake or XDC handshake: set peer's block range for SendMessageByMinBlock routing
					peerInfo.SetBlockRange(minBlock, latestBlock)
				}

				// For XDC peers, start keepalive to prevent 30s frameReadTimeout disconnects.
				// XDC nodes (XDPoSChain) enforce frameReadTimeout on EVERY connection
				// regardless of the negotiated eth version, so when this is an XDC
				// deployment we must run the keepalive on standard eth/69+ peers too —
				// otherwise the peer drops us every ~30s, the in-flight header requests
				// are torn down, and the Headers stage stalls (#260).
				if IsXDCProtocol(protocol) || ss.isXDC {
					ss.StartXDCKeepalive(peerInfo, protocol, xdcHeadHash)
				}

				// CRITICAL: Peer is now registered in goodPeers, we can safely send messages.
				// Request headers from the peer to trigger the header download process.
				// This informs the downloader about the peer's best block.
				if IsXDCProtocol(protocol) || protocol < direct.ETH69 {
					var peerBestHash common.Hash
					if IsXDCProtocol(protocol) {
						// For XDC, we need to get the best hash from the handshake.
						// Use our own best hash as a known anchor.
						if s := ss.GetStatus(); s != nil {
							peerBestHash = gointerfaces.ConvertH256ToHash(s.BestHash)
						}
					}
					// Don't fail handshake if getBlockHeaders fails - it's informational
					if err := ss.getBlockHeaders(ctx, peerBestHash, peerID, protocol); err != nil {
						logger.Debug("[p2p] getBlockHeaders during handshake failed, continuing", "peerID", printablePeerID[:16], "err", err)
					}
				}

				peerInfo.protocol = protocol
				ss.sendNewPeerToClients(gointerfaces.ConvertHashToH512(peerID))
				defer ss.sendGonePeerToClients(gointerfaces.ConvertHashToH512(peerID))
				defer peerInfo.Close()
				// note for consistency we want to delete the peer before send the disconnect event via sendGonePeerToClients
				defer ss.deletePeer(peerID)

				cap := p2p.Cap{Name: eth.ProtocolName, Version: protocol}

				// DIAG REVERT-LATER (#131): capture eth/69 relay link connect/disconnect
				// with the disconnect reason, so a live drop's cause is in the logs.
				if protocol == direct.ETH69 {
					logger.Info("[XDC-ETH69-DIAG] relay peer connected", "peerID", printablePeerID[:16], "minBlock", minBlock, "latestBlock", latestBlock)
				}
				runErr := runPeer(
					ctx,
					peerID,
					cap,
					rw,
					peerInfo,
					ss.send,
					ss.hasSubscribers,
					logger,
				)
				if protocol == direct.ETH69 {
					logger.Info("[XDC-ETH69-DIAG] relay peer disconnected", "peerID", printablePeerID[:16], "reason", runErr)
				}
				return runErr
			},
			NodeInfo: func() any {
				return readNodeInfo()
			},
			PeerInfo: func(peerID [64]byte) any {
				// TODO: remember handshake reply per peer ID and return eth-related Status info (see ethPeerInfo in geth)
				return nil
			},
			//Attributes: []enr.Entry{eth.CurrentENREntry(chainConfig, genesisHash, headHeight)},
			FromProto: func() map[sentryproto.MessageId]uint64 {
				// Use XDC-specific message mappings for XDC protocols (legacy format without request IDs)
				if IsXDCProtocol(protocol) {
					return eth.XDCFromProto[protocol]
				}
				return eth.FromProto[protocol]
			}(),
			ToProto: func() map[uint64]sentryproto.MessageId {
				// Use XDC-specific message mappings for XDC protocols (legacy format without request IDs)
				if IsXDCProtocol(protocol) {
					return eth.XDCToProto[protocol]
				}
				return eth.ToProto[protocol]
			}(),
		})
	}

	// Add WIT protocol if enabled
	if cfg.EnableWitProtocol {
		log.Debug("[wit] running wit protocol")
		ss.Protocols = append(ss.Protocols, p2p.Protocol{
			Name:           wit.ProtocolName,
			Version:        wit.ProtocolVersions[0],
			Length:         wit.ProtocolLengths[wit.ProtocolVersions[0]],
			DialCandidates: nil,
			Run: func(peer *p2p.Peer, rw p2p.MsgReadWriter) *p2p.PeerError {
				peerID := peer.Pubkey()
				peerInfo, err := ss.getOrCreatePeer(peer, rw, wit.ProtocolName)
				if err != nil {
					return err
				}
				peerInfo.witProtocol = wit.ProtocolVersions[0]

				return runWitPeer(
					ctx,
					peerID,
					rw,
					peerInfo,
					ss.send,
					ss.hasSubscribers,
					ss.getWitnessRequest,
					logger,
				)
			},
			NodeInfo: func() any {
				return readNodeInfo()
			},
			PeerInfo: func(peerID [64]byte) any {
				return nil
			},
			FromProto: wit.FromProto[wit.ProtocolVersions[0]],
			ToProto:   wit.ToProto[wit.ProtocolVersions[0]],
		})
	}

	// start cleanup routine for stale witness requests
	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				ss.cleanupOldWitnessRequests()
			}
		}
	}()

	return ss
}

// InitXDCBFTBroadcast wires the GlobalBFTHandler broadcast function to this sentry server.
// Must be called after NewGrpcServer for XDC chains (#153).
// The broadcast function sends BFT messages to all connected XDC peers (protocol 100 / xdpos2).
func (ss *GrpcServer) InitXDCBFTBroadcast() {
	broadcastFn := func(msgCode uint64, data []byte) error {
		ss.rangePeers(func(peerInfo *PeerInfo) bool {
			// Only send to peers that support xdpos2/100 or xdpos3/101
			if peerInfo.protocol == eth.XDPOS2 || peerInfo.protocol == eth.XDPOS3 {
				ss.writePeer("[bft] broadcast", peerInfo, msgCode, data, 0)
			}
			return true
		})
		return nil
	}
	eth.InitBFTHandler(broadcastFn)
	ss.logger.Info("[XDC] BFT broadcast handler initialized (#153)")
}

// Sentry creates and runs standalone sentry
func Sentry(ctx context.Context, dirs datadir.Dirs, sentryAddr string, discoveryDNS []string, cfg *p2p.Config, protocolVersion uint, healthCheck bool, logger log.Logger) error {
	dir.MustExist(dirs.DataDir)

	discovery := func() enode.Iterator {
		d, err := setupDiscovery(discoveryDNS)
		if err != nil {
			panic(err)
		}
		return d
	}
	cfg.DiscoveryDNS = discoveryDNS

	// For standalone sentry, use all XDC protocols if this is an XDC protocol
	// Otherwise, use only the specified protocol for backward compatibility
	var protocols []uint
	if IsXDCProtocol(protocolVersion) {
		// Use all XDC protocols including xdpos3/101 if it's the requested version
		if protocolVersion == 101 {
			protocols = []uint{101, 100, 63, 62}
		} else {
			protocols = direct.XDCProtocolVersions // Use all XDC protocols
		}
		logger.Info("Standalone sentry using XDC protocol suite", "protocols", protocols)
	} else {
		protocols = []uint{protocolVersion} // Single protocol for non-XDC chains
	}

	sentryServer := NewGrpcServer(ctx, discovery, func() *eth.NodeInfo { return nil }, cfg, protocols, logger, nil, "")

	grpcServer, err := grpcSentryServer(ctx, sentryAddr, sentryServer, healthCheck)
	if err != nil {
		return err
	}

	<-ctx.Done()
	grpcServer.GracefulStop()
	sentryServer.Close()
	return nil
}

type GrpcServer struct {
	sentryproto.UnimplementedSentryServer
	ctx                  context.Context
	Protocols            []p2p.Protocol
	goodPeersMu          sync.RWMutex
	goodPeers            map[[64]byte]*PeerInfo
	p2pServer            *p2p.Server
	p2pServerLock        sync.RWMutex
	statusData           *sentryproto.StatusData
	statusDataLock       sync.RWMutex
	messageStreams       map[sentryproto.MessageId]map[uint64]chan *sentryproto.InboundMessage
	messagesSubscriberID uint64
	messageStreamsLock   sync.RWMutex
	peersStreams         *PeersStreams
	p2p                  *p2p.Config
	logger               log.Logger
	bootnodes            []string // chain-specific bootnodes, used if p2pConfig has none
	dnsNetwork           string   // chain-specific DNS discovery URL
	// isXDC is true when this node advertises any XDC protocol (eth/62,63,xdpos2).
	// XDC peers (XDPoSChain) enforce a 30s p2p frameReadTimeout regardless of the
	// negotiated eth version, so the keepalive must run on ALL connections to an XDC
	// node, including ones that negotiated standard eth/69+ (#260).
	isXDC bool
	// witness request tracking
	activeWitnessRequests map[common.Hash]*WitnessRequest
	witnessRequestMutex   sync.RWMutex
}

// cleanupOldWitnessRequests removes witness requests that have been active for too long
func (ss *GrpcServer) cleanupOldWitnessRequests() {
	ss.witnessRequestMutex.Lock()
	defer ss.witnessRequestMutex.Unlock()

	timeout := 1 * time.Minute
	now := time.Now()

	for hash, req := range ss.activeWitnessRequests {
		if now.Sub(req.RequestedAt) > timeout {
			ss.logger.Info("cleaning up stale witness request", "hash", hash, "age", now.Sub(req.RequestedAt))
			delete(ss.activeWitnessRequests, hash)
		}
	}
}

// getWitnessRequest checks if we should request a witness
func (ss *GrpcServer) getWitnessRequest(hash common.Hash, peerID [64]byte) bool {
	ss.witnessRequestMutex.Lock()
	defer ss.witnessRequestMutex.Unlock()

	if _, exists := ss.activeWitnessRequests[hash]; exists {
		return false
	}

	witnessReq := &WitnessRequest{
		RequestedAt: time.Now(),
	}
	ss.activeWitnessRequests[hash] = witnessReq

	ss.logger.Info("initiating new witness request", "hash", hash, "peer", hex.EncodeToString(peerID[:]))
	return true
}

func (ss *GrpcServer) rangePeers(f func(peerInfo *PeerInfo) bool) {
	ss.goodPeersMu.RLock()
	defer ss.goodPeersMu.RUnlock()
	for _, peerInfo := range ss.goodPeers {
		if peerInfo == nil {
			continue
		}
		cont := f(peerInfo)
		if !cont {
			break
		}
	}
}

func (ss *GrpcServer) getPeer(peerID [64]byte) (peerInfo *PeerInfo) {
	ss.goodPeersMu.RLock()
	peerInfo, ok := ss.goodPeers[peerID]
	ss.goodPeersMu.RUnlock()
	if ok && peerInfo == nil {
		go func() {
			ss.deletePeer(peerID)
		}()
	}
	return peerInfo
}

// getOrCreatePeer gets or creates PeerInfo
func (ss *GrpcServer) getOrCreatePeer(peer *p2p.Peer, rw p2p.MsgReadWriter, protocolName string) (*PeerInfo, *p2p.PeerError) {
	peerID := peer.Pubkey()

	ss.goodPeersMu.Lock()
	defer ss.goodPeersMu.Unlock()

	existingPeerInfo := ss.goodPeers[peerID]
	if existingPeerInfo == nil {
		peerInfo := NewPeerInfo(peer, rw)
		ss.goodPeers[peerID] = peerInfo
		return peerInfo, nil
	}

	// allow one connection per protocol
	if protocolName == eth.ProtocolName {
		existingVersion := existingPeerInfo.protocol
		if existingVersion != 0 {
			return nil, p2p.NewPeerError(p2p.PeerErrorDiscReason, p2p.DiscAlreadyConnected, nil, "peer already has connection")
		}

		return existingPeerInfo, nil
	}

	if protocolName == wit.ProtocolName {
		existingVersion := existingPeerInfo.witProtocol
		if existingVersion != 0 {
			return nil, p2p.NewPeerError(p2p.PeerErrorDiscReason, p2p.DiscAlreadyConnected, nil, "peer already has connection")
		}

		return existingPeerInfo, nil
	}

	return existingPeerInfo, nil
}

func (ss *GrpcServer) removePeer(peerID [64]byte, reason *p2p.PeerError) {
	if peerInfo, ok := ss.loadAndDeletePeer(peerID); ok {
		if peerInfo != nil {
			peerInfo.Remove(reason)
		}
	}
}

func (ss *GrpcServer) loadAndDeletePeer(peerID [64]byte) (*PeerInfo, bool) {
	ss.goodPeersMu.Lock()
	defer ss.goodPeersMu.Unlock()
	peerInfo, ok := ss.goodPeers[peerID]
	if ok {
		delete(ss.goodPeers, peerID)
	}
	return peerInfo, ok
}

func (ss *GrpcServer) deletePeer(peerID [64]byte) {
	ss.goodPeersMu.Lock()
	defer ss.goodPeersMu.Unlock()
	delete(ss.goodPeers, peerID)
}

func (ss *GrpcServer) writePeer(logPrefix string, peerInfo *PeerInfo, msgcode uint64, data []byte, ttl time.Duration) {
	peerInfo.Async(func() {
		msgType, protocolName, protocolVersion := ss.protoMessageID(msgcode)
		trackPeerStatistics(peerInfo.peer.Fullname(), peerInfo.peer.ID().String(), false, msgType.String(), fmt.Sprintf("%s/%d", protocolName, protocolVersion), len(data))

		err := peerInfo.rw.WriteMsg(p2p.Msg{Code: msgcode, Size: uint32(len(data)), Payload: bytes.NewReader(data)})
		if err != nil {
			ss.removePeer(peerInfo.ID(), p2p.NewPeerError(p2p.PeerErrorMessageSend, p2p.DiscNetworkError, err, fmt.Sprintf("%s writePeer msgcode=%d", logPrefix, msgcode)))
		} else {
			if ttl > 0 {
				peerInfo.AddDeadline(time.Now().Add(ttl))
			}
			// Track activity for XDC keepalive
			if IsXDCProtocol(peerInfo.protocol) {
				peerInfo.UpdateLastActivity()
			}
		}
	}, ss.logger)
}

func (ss *GrpcServer) getBlockHeaders(ctx context.Context, bestHash common.Hash, peerID [64]byte, protocol uint) error {
	// Default to legacy (<= eth/65) for XDC peers (eth/62, eth/63, xdpos2).
	// Use the passed protocol since peerInfo might not exist yet during handshake.
	useLegacy := IsXDCProtocol(protocol)

	var (
		msgId sentryproto.MessageId
		b     []byte
		err   error
	)

	if useLegacy {
		msgId = sentryproto.MessageId_GET_BLOCK_HEADERS_65
		b, err = rlp.EncodeToBytes(&eth.GetBlockHeadersPacket{
			Origin:  eth.HashOrNumber{Hash: bestHash},
			Amount:  1,
			Skip:    0,
			Reverse: false,
		})
	} else {
		msgId = sentryproto.MessageId_GET_BLOCK_HEADERS_66
		b, err = rlp.EncodeToBytes(&eth.GetBlockHeadersPacket66{
			RequestId: rand.Uint64(), // nolint: gosec
			GetBlockHeadersPacket: &eth.GetBlockHeadersPacket{
				Amount:  1,
				Reverse: false,
				Skip:    0,
				Origin:  eth.HashOrNumber{Hash: bestHash},
			},
		})
	}
	if err != nil {
		return fmt.Errorf("GrpcServer.getBlockHeaders encode packet failed: %w", err)
	}
	if _, err := ss.SendMessageById(ctx, &sentryproto.SendMessageByIdRequest{
		PeerId: gointerfaces.ConvertHashToH512(peerID),
		Data: &sentryproto.OutboundMessageData{
			Id:   msgId,
			Data: b,
		},
	}); err != nil {
		return err
	}
	return nil
}

func (ss *GrpcServer) PenalizePeer(_ context.Context, req *sentryproto.PenalizePeerRequest) (*emptypb.Empty, error) {
	//log.Warn("Received penalty", "kind", req.GetPenalty().Descriptor().FullName, "from", fmt.Sprintf("%s", req.GetPeerId()))
	peerID := ConvertH512ToPeerID(req.PeerId)
	peerInfo := ss.getPeer(peerID)
	if ss.statusData != nil && peerInfo != nil && !peerInfo.peer.Info().Network.Static && !peerInfo.peer.Info().Network.Trusted {
		ss.removePeer(peerID, p2p.NewPeerError(p2p.PeerErrorDiscReason, p2p.DiscRequested, nil, "penalized peer"))
	}
	return &emptypb.Empty{}, nil
}

func (ss *GrpcServer) SetPeerLatestBlock(_ context.Context, req *sentryproto.SetPeerLatestBlockRequest) (*emptypb.Empty, error) {
	peerID := ConvertH512ToPeerID(req.PeerId)
	if peerInfo := ss.getPeer(peerID); peerInfo != nil {
		peerInfo.SetIncreasedHeight(req.LatestBlockHeight)
	}
	return &emptypb.Empty{}, nil
}

func (ss *GrpcServer) SetPeerMinimumBlock(_ context.Context, req *sentryproto.SetPeerMinimumBlockRequest) (*emptypb.Empty, error) {
	peerID := ConvertH512ToPeerID(req.PeerId)
	if peerInfo := ss.getPeer(peerID); peerInfo != nil {
		peerInfo.SetMinimumBlock(req.MinBlockHeight)
	}
	return &emptypb.Empty{}, nil
}

func (ss *GrpcServer) SetPeerBlockRange(_ context.Context, req *sentryproto.SetPeerBlockRangeRequest) (*emptypb.Empty, error) {
	peerID := ConvertH512ToPeerID(req.PeerId)
	if peerInfo := ss.getPeer(peerID); peerInfo != nil {
		peerInfo.SetBlockRange(req.MinBlockHeight, req.LatestBlockHeight)
	}
	return &emptypb.Empty{}, nil
}

func (ss *GrpcServer) findBestPeersWithPermit(peerCount int) []*PeerInfo {
	// Choose peer(s) that we can send this request to, with maximum number of permits
	now := time.Now()
	byMinBlock := make(PeersByMinBlock, 0, peerCount)
	var pokePeer *PeerInfo // Peer with the earliest dealine, to be "poked" by the request
	var pokeDeadline time.Time
	ss.rangePeers(func(peerInfo *PeerInfo) bool {
		deadlines := peerInfo.ClearDeadlines(now, false /* givePermit */)
		height := peerInfo.Height()
		//fmt.Printf("%d deadlines for peer %s\n", deadlines, peerID)
		if deadlines < maxPermitsPerPeer {
			heap.Push(&byMinBlock, PeerRef{pi: peerInfo, height: height})
			if byMinBlock.Len() > peerCount {
				// RemoveFile the worst peer
				peerRef := heap.Pop(&byMinBlock).(PeerRef)
				latestDeadline := peerRef.pi.LatestDeadline()
				if pokePeer == nil || latestDeadline.Before(pokeDeadline) {
					pokeDeadline = latestDeadline
					pokePeer = peerInfo
				}
			}
		}
		return true
	})
	var foundPeers []*PeerInfo
	if peerCount == 1 || pokePeer == nil {
		foundPeers = make([]*PeerInfo, len(byMinBlock))
	} else {
		foundPeers = make([]*PeerInfo, len(byMinBlock)+1)
		foundPeers[len(foundPeers)-1] = pokePeer
	}
	for i, peerRef := range byMinBlock {
		foundPeers[i] = peerRef.pi
	}
	return foundPeers
}

func (ss *GrpcServer) findPeerByMinBlock(minBlock uint64) (*PeerInfo, bool) {
	// Choose a peer that we can send this request to, with maximum number of permits
	var foundPeerInfo *PeerInfo
	var maxPermits int
	var peerCount int
	now := time.Now()
	ss.rangePeers(func(peerInfo *PeerInfo) bool {
		peerCount++
		// XDC FIX: Check both MinBlock and Height.
		// Original logic: peerInfo.MinBlock() >= minBlock
		// This fails for XDC where minBlock=1 (genesis) but we request high blocks.
		// A peer with minBlock=1 and height=471800 can serve requests for block 1021.
		// Fix: peer can serve if it has the block we need (height >= minBlock).
		peerHeight := peerInfo.Height()
		peerMinBlock := peerInfo.MinBlock()
		canServe := peerHeight >= minBlock && peerMinBlock <= minBlock
		if !canServe {
			// Fallback to original logic for compatibility
			canServe = peerMinBlock >= minBlock
		}
		// XDC routing tolerance (#131): on net5050 the chain advances ~1 block/2s
		// and a body batch top (minBlock) is only a handful of blocks ahead of the
		// live tip. A tip-following peer (notably modern-geth on the eth/69 relay
		// sentry) records its Height() reactively (handshake / BlockRangeUpdate /
		// header responses), so its recorded height momentarily LAGS the batch top
		// even though it already holds those bodies. The strict peerHeight>=minBlock
		// check then EXCLUDES the one peer that can actually serve quickly, leaving
		// only the slow legacy peers and starving the bodies stage (gap saws).
		// Admit a peer that is within a small window of the request so the race
		// can't park it. Guarded by ss.isXDC, so mainnet/standard erigon (isXDC=false)
		// keeps the exact upstream behaviour.
		if !canServe && ss.isXDC && peerHeight+xdcMinBlockRouteTolerance >= minBlock {
			canServe = true
		}
		if canServe {
			deadlines := peerInfo.ClearDeadlines(now, false /* givePermit */)
			//fmt.Printf("%d deadlines for peer %s\n", deadlines, peerID)
			if deadlines < maxPermitsPerPeer {
				permits := maxPermitsPerPeer - deadlines
				if permits > maxPermits {
					maxPermits = permits
					foundPeerInfo = peerInfo
				}
			}
		}
		return true
	})
	if foundPeerInfo != nil {
		ss.logger.Info("[XDC-DEBUG] findPeerByMinBlock found peer", "minBlock", minBlock, "peerCount", peerCount)
	} else {
		ss.logger.Warn("[XDC-DEBUG] findPeerByMinBlock NO peer found!", "minBlock", minBlock, "peerCount", peerCount)
	}
	return foundPeerInfo, maxPermits > 0
}

func (ss *GrpcServer) SendMessageByMinBlock(_ context.Context, inreq *sentryproto.SendMessageByMinBlockRequest) (*sentryproto.SentPeers, error) {
	reply := &sentryproto.SentPeers{}

	msgcode, protocolVersions := ss.messageCode(inreq.Data.Id)
	if protocolVersions.Cardinality() == 0 ||
		(msgcode != eth.GetBlockHeadersMsg &&
			msgcode != eth.GetBlockBodiesMsg &&
			msgcode != eth.GetPooledTransactionsMsg) {
		return reply, fmt.Errorf("sendMessageByMinBlock not implemented for message Id: %s", inreq.Data.Id)
	}

	// Prefer a peer that actually supports this protocol+message.
	pick := func(peerInfos []*PeerInfo) (out []*PeerInfo) {
		out = out[:0]
		for _, p := range peerInfos {
			if protocolVersions.Contains(p.protocol) {
				out = append(out, p)
			}
		}
		return out
	}

	if inreq.MaxPeers == 1 {
		peerInfo, found := ss.findPeerByMinBlock(inreq.MinBlock)
		if found && protocolVersions.Contains(peerInfo.protocol) {
			ss.writePeer("[sentry] sendMessageByMinBlock", peerInfo, msgcode, inreq.Data.Data, 30*time.Second)
			reply.Peers = []*typesproto.H512{gointerfaces.ConvertHashToH512(peerInfo.ID())}
			return reply, nil
		}
	}

	peerInfos := pick(ss.findBestPeersWithPermit(int(inreq.MaxPeers)))
	reply.Peers = make([]*typesproto.H512, len(peerInfos))
	for i, peerInfo := range peerInfos {
		ss.writePeer("[sentry] sendMessageByMinBlock", peerInfo, msgcode, inreq.Data.Data, 15*time.Second)
		reply.Peers[i] = gointerfaces.ConvertHashToH512(peerInfo.ID())
	}
	return reply, nil
}

func (ss *GrpcServer) SendMessageById(_ context.Context, inreq *sentryproto.SendMessageByIdRequest) (*sentryproto.SentPeers, error) {
	reply := &sentryproto.SentPeers{}

	peerID := ConvertH512ToPeerID(inreq.PeerId)
	peerInfo := ss.getPeer(peerID)
	if peerInfo == nil {
		//TODO: enable after support peer to sentry mapping
		//return reply, fmt.Errorf("peer not found: %s", peerID)
		return reply, nil
	}

	msgcode, protocolVersions := ss.messageCode(inreq.Data.Id)
	if protocolVersions.Cardinality() == 0 {
		return reply, fmt.Errorf("msgcode not found for message Id: %s (peer protocol %d)", inreq.Data.Id, peerInfo.protocol)
	}

	ss.writePeer("[sentry] sendMessageById", peerInfo, msgcode, inreq.Data.Data, 0)
	reply.Peers = []*typesproto.H512{inreq.PeerId}
	return reply, nil
}

func (ss *GrpcServer) messageCode(id sentryproto.MessageId) (code uint64, protocolVersions mapset.Set[uint]) {
	protocolVersions = mapset.NewSet[uint]()
	for i := 0; i < len(ss.Protocols); i++ {
		version := ss.Protocols[i].Version
		if val, ok := ss.Protocols[i].FromProto[id]; ok {
			code = val // assuming that the code doesn't change between protocol versions
			protocolVersions.Add(version)
		}
	}
	return
}

func (ss *GrpcServer) protoMessageID(code uint64) (id sentryproto.MessageId, protocolName string, protocolVersion uint) {
	for i := 0; i < len(ss.Protocols); i++ {
		if val, ok := ss.Protocols[i].ToProto[code]; ok {
			return val, ss.Protocols[i].Name, ss.Protocols[i].Version
		}
	}
	return
}

func (ss *GrpcServer) SendMessageToRandomPeers(ctx context.Context, req *sentryproto.SendMessageToRandomPeersRequest) (*sentryproto.SentPeers, error) {
	reply := &sentryproto.SentPeers{}

	msgcode, protocolVersions := ss.messageCode(req.Data.Id)
	if protocolVersions.Cardinality() == 0 ||
		(msgcode != eth.NewBlockMsg &&
			msgcode != eth.NewBlockHashesMsg &&
			msgcode != eth.NewPooledTransactionHashesMsg &&
			msgcode != eth.TransactionsMsg) {
		return reply, fmt.Errorf("sendMessageToRandomPeers not implemented for message Id: %s", req.Data.Id)
	}

	peerInfos := make([]*PeerInfo, 0, 100)
	ss.rangePeers(func(peerInfo *PeerInfo) bool {
		if protocolVersions.Contains(peerInfo.protocol) {
			peerInfos = append(peerInfos, peerInfo)
		}
		return true
	})
	rand.Shuffle(len(peerInfos), func(i int, j int) {
		peerInfos[i], peerInfos[j] = peerInfos[j], peerInfos[i]
	})

	var peersToSendCount int
	if req.MaxPeers > 0 {
		peersToSendCount = int(math.Min(float64(req.MaxPeers), float64(len(peerInfos))))
	} else {
		// MaxPeers == 0 means send to all
		peersToSendCount = len(peerInfos)
	}

	// Send the block to a subset of our peers at random
	for _, peerInfo := range peerInfos[:peersToSendCount] {
		ss.writePeer("[sentry] sendMessageToRandomPeers", peerInfo, msgcode, req.Data.Data, 0)
		reply.Peers = append(reply.Peers, gointerfaces.ConvertHashToH512(peerInfo.ID()))
	}
	return reply, nil
}

func (ss *GrpcServer) SendMessageToAll(ctx context.Context, req *sentryproto.OutboundMessageData) (*sentryproto.SentPeers, error) {
	reply := &sentryproto.SentPeers{}

	allowedMsgCodes := []uint64{
		eth.NewBlockMsg,
		eth.NewPooledTransactionHashesMsg, // to broadcast new local transactions
		eth.NewBlockHashesMsg,
		eth.BlockRangeUpdateMsg,
	}

	msgcode, protocolVersions := ss.messageCode(req.Id)
	if protocolVersions.Cardinality() == 0 || !slices.Contains(allowedMsgCodes, msgcode) { // this message is not enabled for this protocol, do nothing
		return reply, fmt.Errorf("sendMessageToAll not implemented for message Id: %s", req.Id)
	}

	var lastErr error
	ss.rangePeers(func(peerInfo *PeerInfo) bool {
		if protocolVersions.Contains(peerInfo.protocol) {
			ss.writePeer("[sentry] SendMessageToAll", peerInfo, msgcode, req.Data, 0)
			reply.Peers = append(reply.Peers, gointerfaces.ConvertHashToH512(peerInfo.ID()))
		}
		return true
	})
	return reply, lastErr
}

func (ss *GrpcServer) HandShake(context.Context, *emptypb.Empty) (*sentryproto.HandShakeReply, error) {
	reply := &sentryproto.HandShakeReply{}
	reply.Protocol = direct.UintToProtocolMap[ss.Protocols[0].Version]

	for _, protocol := range ss.Protocols[1:] { // noop if no extra protocols
		v, ok := direct.UintToSideProtocolMap[protocol.Version]
		if !ok {
			continue
		}

		if _, ok = direct.SupportedSideProtocols[v]; ok {
			reply.SideProtocols = append(reply.SideProtocols, v)
		}
	}

	return reply, nil
}

func (ss *GrpcServer) startP2PServer() (*p2p.Server, error) {
	if !ss.p2p.NoDiscovery {
		if len(ss.p2p.DiscoveryDNS) == 0 {
			if url := ss.dnsNetwork; url != "" {
				ss.p2p.DiscoveryDNS = []string{url}
			}

			for i := range ss.Protocols {
				dialCandidates, err := setupDiscovery(ss.p2p.DiscoveryDNS)
				if err != nil {
					return nil, err
				}
				ss.Protocols[i].DialCandidates = dialCandidates
			}
		}
	}

	srv, err := makeP2PServer(*ss.p2p, ss.bootnodes, ss.Protocols)
	if err != nil {
		return nil, err
	}

	if err = srv.Start(ss.ctx, ss.logger); err != nil {
		srv.Stop()
		return nil, fmt.Errorf("could not start server: %w", err)
	}

	return srv, nil
}

func (ss *GrpcServer) getP2PServer() *p2p.Server {
	ss.p2pServerLock.RLock()
	defer ss.p2pServerLock.RUnlock()
	return ss.p2pServer
}

func (ss *GrpcServer) SetStatus(ctx context.Context, statusData *sentryproto.StatusData) (*sentryproto.SetStatusReply, error) {
	genesisHash := gointerfaces.ConvertH256ToHash(statusData.ForkData.Genesis)

	reply := &sentryproto.SetStatusReply{}

	ss.p2pServerLock.Lock()
	defer ss.p2pServerLock.Unlock()
	if ss.p2pServer == nil {
		srv, err := ss.startP2PServer()
		if err != nil {
			return reply, err
		}
		ss.p2pServer = srv
	}

	ss.statusDataLock.Lock()
	defer ss.statusDataLock.Unlock()

	ss.p2pServer.LocalNode().Set(eth.CurrentENREntryFromForks(statusData.ForkData.HeightForks, statusData.ForkData.TimeForks, genesisHash, statusData.MaxBlockHeight, statusData.MaxBlockTime))
	if ss.statusData == nil || statusData.MaxBlockHeight != 0 {
		// Not overwrite statusData if the message contains zero MaxBlock (comes from standalone transaction pool)
		ss.statusData = statusData
	}
	return reply, nil
}

func (ss *GrpcServer) Peers(_ context.Context, _ *emptypb.Empty) (*sentryproto.PeersReply, error) {
	p2pServer := ss.getP2PServer()
	if p2pServer == nil {
		return nil, errors.New("p2p server was not started")
	}

	peers := p2pServer.PeersInfo()

	var reply sentryproto.PeersReply
	reply.Peers = make([]*typesproto.PeerInfo, 0, len(peers))

	for _, peer := range peers {
		rpcPeer := typesproto.PeerInfo{
			Id:             peer.ID,
			Name:           peer.Name,
			Enode:          peer.Enode,
			Enr:            peer.ENR,
			Caps:           peer.Caps,
			ConnLocalAddr:  peer.Network.LocalAddress,
			ConnRemoteAddr: peer.Network.RemoteAddress,
			ConnIsInbound:  peer.Network.Inbound,
			ConnIsTrusted:  peer.Network.Trusted,
			ConnIsStatic:   peer.Network.Static,
		}
		reply.Peers = append(reply.Peers, &rpcPeer)
	}

	return &reply, nil
}

func (ss *GrpcServer) SimplePeerCount() map[uint]int {
	counts := map[uint]int{}
	ss.rangePeers(func(peerInfo *PeerInfo) bool {
		counts[peerInfo.protocol]++
		return true
	})
	return counts
}

func (ss *GrpcServer) PeerCount(_ context.Context, req *sentryproto.PeerCountRequest) (*sentryproto.PeerCountReply, error) {
	counts := ss.SimplePeerCount()
	reply := &sentryproto.PeerCountReply{}
	for protocol, count := range counts {
		reply.Count += uint64(count)
		reply.CountsPerProtocol = append(reply.CountsPerProtocol, &sentryproto.PeerCountPerProtocol{Protocol: sentryproto.Protocol(protocol), Count: uint64(count)})
	}
	return reply, nil
}

func (ss *GrpcServer) PeerById(_ context.Context, req *sentryproto.PeerByIdRequest) (*sentryproto.PeerByIdReply, error) {
	peerID := ConvertH512ToPeerID(req.PeerId)

	var rpcPeer *typesproto.PeerInfo
	sentryPeer := ss.getPeer(peerID)

	if sentryPeer != nil {
		peer := sentryPeer.peer.Info()
		rpcPeer = &typesproto.PeerInfo{
			Id:             peer.ID,
			Name:           peer.Name,
			Enode:          peer.Enode,
			Enr:            peer.ENR,
			Caps:           peer.Caps,
			ConnLocalAddr:  peer.Network.LocalAddress,
			ConnRemoteAddr: peer.Network.RemoteAddress,
			ConnIsInbound:  peer.Network.Inbound,
			ConnIsTrusted:  peer.Network.Trusted,
			ConnIsStatic:   peer.Network.Static,
		}
	}

	return &sentryproto.PeerByIdReply{Peer: rpcPeer}, nil
}

// setupDiscovery creates the node discovery source for the `eth` protocol.
func setupDiscovery(urls []string) (enode.Iterator, error) {
	if len(urls) == 0 {
		return nil, nil
	}
	client := dnsdisc.NewClient(dnsdisc.Config{})
	return client.NewIterator(urls...)
}

func (ss *GrpcServer) GetStatus() *sentryproto.StatusData {
	ss.statusDataLock.RLock()
	defer ss.statusDataLock.RUnlock()
	return ss.statusData
}

func (ss *GrpcServer) send(msgID sentryproto.MessageId, peerID [64]byte, b []byte) {
	ss.messageStreamsLock.RLock()
	defer ss.messageStreamsLock.RUnlock()
	req := &sentryproto.InboundMessage{
		PeerId: gointerfaces.ConvertHashToH512(peerID),
		Id:     msgID,
		Data:   b,
	}
	for i := range ss.messageStreams[msgID] {
		ch := ss.messageStreams[msgID][i]
		ch <- req
		if len(ch) > MessagesQueueSize/2 {
			ss.logger.Info("[sentry] consuming is slow, drop 50% of old messages", "msgID", msgID.String())
			// evict old messages from channel
			for j := 0; j < MessagesQueueSize/4; j++ {
				select {
				case <-ch:
				default:
				}
			}
		}
	}
}

func (ss *GrpcServer) hasSubscribers(msgID sentryproto.MessageId) bool {
	ss.messageStreamsLock.RLock()
	defer ss.messageStreamsLock.RUnlock()
	return ss.messageStreams[msgID] != nil && len(ss.messageStreams[msgID]) > 0
	//	log.Error("Sending msg to core P2P failed", "msg", sentryproto.MessageId_name[int32(streamMsg.msgId)], "err", err)
}

func (ss *GrpcServer) addMessagesStream(ids []sentryproto.MessageId, ch chan *sentryproto.InboundMessage) func() {
	ss.messageStreamsLock.Lock()
	defer ss.messageStreamsLock.Unlock()
	if ss.messageStreams == nil {
		ss.messageStreams = map[sentryproto.MessageId]map[uint64]chan *sentryproto.InboundMessage{}
	}

	ss.messagesSubscriberID++
	for _, id := range ids {
		m, ok := ss.messageStreams[id]
		if !ok {
			m = map[uint64]chan *sentryproto.InboundMessage{}
			ss.messageStreams[id] = m
		}
		m[ss.messagesSubscriberID] = ch
	}

	sID := ss.messagesSubscriberID
	return func() {
		ss.messageStreamsLock.Lock()
		defer ss.messageStreamsLock.Unlock()
		for _, id := range ids {
			delete(ss.messageStreams[id], sID)
		}
	}
}

const MessagesQueueSize = 1024 // one such queue per client of .Messages stream
func (ss *GrpcServer) Messages(req *sentryproto.MessagesRequest, server sentryproto.Sentry_MessagesServer) error {
	ss.logger.Trace("[Messages] new subscriber", "to", req.Ids)
	ch := make(chan *sentryproto.InboundMessage, MessagesQueueSize)
	defer close(ch)
	clean := ss.addMessagesStream(req.Ids, ch)
	defer clean()

	for {
		select {
		case <-ss.ctx.Done():
			return nil
		case <-server.Context().Done():
			return nil
		case in := <-ch:
			if err := server.Send(in); err != nil {
				ss.logger.Warn("Sending msg to core P2P failed", "msg", in.Id.String(), "err", err)
				return err
			}
		}
	}
}

// Close performs cleanup operations for the sentry
func (ss *GrpcServer) Close() {
	p2pServer := ss.getP2PServer()
	if p2pServer != nil {
		p2pServer.Stop()
	}
}

func (ss *GrpcServer) sendNewPeerToClients(peerID *typesproto.H512) {
	if err := ss.peersStreams.Broadcast(&sentryproto.PeerEvent{PeerId: peerID, EventId: sentryproto.PeerEvent_Connect}); err != nil {
		ss.logger.Warn("Sending new peer notice to core P2P failed", "err", err)
	}
}

func (ss *GrpcServer) sendGonePeerToClients(peerID *typesproto.H512) {
	if err := ss.peersStreams.Broadcast(&sentryproto.PeerEvent{PeerId: peerID, EventId: sentryproto.PeerEvent_Disconnect}); err != nil {
		ss.logger.Warn("Sending gone peer notice to core P2P failed", "err", err)
	}
}

func (ss *GrpcServer) PeerEvents(req *sentryproto.PeerEventsRequest, server sentryproto.Sentry_PeerEventsServer) error {
	clean := ss.peersStreams.Add(server)
	defer clean()
	// replay currently connected peers
	eg, ctx := errgroup.WithContext(server.Context())
	ss.rangePeers(func(peerInfo *PeerInfo) bool {
		eg.Go(func() error {
			return server.Send(&sentryproto.PeerEvent{
				PeerId:  gointerfaces.ConvertHashToH512(peerInfo.ID()),
				EventId: sentryproto.PeerEvent_Connect,
			})
		})
		select {
		case <-ctx.Done():
			return false
		default:
			return true
		}
	})
	if err := eg.Wait(); err != nil {
		return err
	}
	select {
	case <-ss.ctx.Done():
		return nil
	case <-server.Context().Done():
		return nil
	}
}

func (ss *GrpcServer) AddPeer(_ context.Context, req *sentryproto.AddPeerRequest) (*sentryproto.AddPeerReply, error) {
	node, err := enode.Parse(enode.ValidSchemes, req.Url)
	if err != nil {
		return nil, err
	}

	p2pServer := ss.getP2PServer()
	if p2pServer == nil {
		return nil, errors.New("p2p server was not started")
	}
	p2pServer.AddPeer(node)

	return &sentryproto.AddPeerReply{Success: true}, nil
}

func (ss *GrpcServer) RemovePeer(_ context.Context, req *sentryproto.RemovePeerRequest) (*sentryproto.RemovePeerReply, error) {
	node, err := enode.Parse(enode.ValidSchemes, req.Url)
	if err != nil {
		return nil, err
	}

	p2pServer := ss.getP2PServer()
	if p2pServer == nil {
		return nil, errors.New("p2p server was not started")
	}
	p2pServer.RemovePeer(node)

	return &sentryproto.RemovePeerReply{Success: true}, nil
}

func (ss *GrpcServer) AddTrustedPeer(_ context.Context, req *sentryproto.AddPeerRequest) (*sentryproto.AddPeerReply, error) {
	node, err := enode.Parse(enode.ValidSchemes, req.Url)
	if err != nil {
		return nil, err
	}

	p2pServer := ss.getP2PServer()
	if p2pServer == nil {
		return nil, errors.New("p2p server was not started")
	}
	p2pServer.AddTrustedPeer(node)

	return &sentryproto.AddPeerReply{Success: true}, nil
}

func (ss *GrpcServer) RemoveTrustedPeer(_ context.Context, req *sentryproto.RemovePeerRequest) (*sentryproto.RemovePeerReply, error) {
	node, err := enode.Parse(enode.ValidSchemes, req.Url)
	if err != nil {
		return nil, err
	}

	p2pServer := ss.getP2PServer()
	if p2pServer == nil {
		return nil, errors.New("p2p server was not started")
	}
	p2pServer.RemoveTrustedPeer(node)

	return &sentryproto.RemovePeerReply{Success: true}, nil
}

func (ss *GrpcServer) NodeInfo(_ context.Context, _ *emptypb.Empty) (*typesproto.NodeInfoReply, error) {
	p2pServer := ss.getP2PServer()
	if p2pServer == nil {
		return nil, errors.New("p2p server was not started")
	}

	info := p2pServer.NodeInfo()
	ret := &typesproto.NodeInfoReply{
		Id:    info.ID,
		Name:  info.Name,
		Enode: info.Enode,
		Enr:   info.ENR,
		Ports: &typesproto.NodeInfoPorts{
			Discovery: uint32(info.Ports.Discovery),
			Listener:  uint32(info.Ports.Listener),
		},
		ListenerAddr: info.ListenAddr,
	}

	protos, err := json.Marshal(info.Protocols)
	if err != nil {
		return nil, fmt.Errorf("cannot encode protocols map: %w", err)
	}

	ret.Protocols = protos
	return ret, nil
}

// PeersStreams - it's safe to use this class as non-pointer
type PeersStreams struct {
	mu      sync.RWMutex
	id      uint
	streams map[uint]sentryproto.Sentry_PeerEventsServer
}

func NewPeersStreams() *PeersStreams {
	return &PeersStreams{}
}

func (s *PeersStreams) Add(stream sentryproto.Sentry_PeerEventsServer) (remove func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams == nil {
		s.streams = make(map[uint]sentryproto.Sentry_PeerEventsServer)
	}
	s.id++
	id := s.id
	s.streams[id] = stream
	return func() { s.remove(id) }
}

func (s *PeersStreams) doBroadcast(reply *sentryproto.PeerEvent) (ids []uint, errs []error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for id, stream := range s.streams {
		err := stream.Send(reply)
		if err != nil {
			select {
			case <-stream.Context().Done():
				ids = append(ids, id)
			default:
			}
			errs = append(errs, err)
		}
	}
	return
}

func (s *PeersStreams) Broadcast(reply *sentryproto.PeerEvent) (errs []error) {
	var ids []uint
	ids, errs = s.doBroadcast(reply)
	if len(ids) > 0 {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	for _, id := range ids {
		delete(s.streams, id)
	}
	return errs
}

func (s *PeersStreams) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.streams)
}

func (s *PeersStreams) remove(id uint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.streams[id]
	if !ok { // double-unsubscribe support
		return
	}
	delete(s.streams, id)
}
