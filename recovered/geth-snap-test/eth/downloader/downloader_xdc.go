// Copyright 2024 XDC Network
// XDC pre-merge sync implementation for go-ethereum compatibility

package downloader

import (
	"errors"
	"fmt"
	"math/big"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/eth/ethconfig"
	"github.com/ethereum/go-ethereum/log"
	"github.com/ethereum/go-ethereum/trie"
)

var (
	errUnknownPeer      = errors.New("peer is unknown or unhealthy")
	errEmptyHeaderSet   = errors.New("empty header set")
	errInvalidAncestor  = errors.New("invalid ancestor")
	errPeersUnavailable = errors.New("no peers available for sync")
	errStallingPeer     = errors.New("peer is stalling")
	errTooOld           = errors.New("peer is too old")
	MaxForkAncestry     = uint64(3600 * 24 * 7 / 2) // ~1 week at 2s blocks
)

// XDCSyncEnabled indicates this build supports XDC sync
var XDCSyncEnabled atomic.Bool

func init() {
	XDCSyncEnabled.Store(true)
}

// Separate channels for ancestor (single header) vs batch header responses
// This fixes the race condition where batch responses were received by ancestor lookups
var xdcAncestorCh = make(chan xdcHeaderResponse, 16) // For single-header requests (ancestor, head fetch)
var xdcBatchCh = make(chan xdcHeaderResponse, 16)    // For batch requests (64 headers at a time)

type xdcHeaderResponse struct {
	peerId  string
	headers []*types.Header
}

// Threshold to distinguish single vs batch responses
const xdcBatchThreshold = 2

// DeliverHeadersXDC delivers headers received from XDC peers (legacy format)
// Routes to appropriate channel based on response size to prevent race conditions
func (d *Downloader) DeliverHeadersXDC(peerId string, headers []*types.Header) {
	resp := xdcHeaderResponse{peerId: peerId, headers: headers}

	// Route based on response size:
	// - Single headers (1) go to ancestor channel (for head fetch, binary search)
	// - Batch headers (>1) go to batch channel (for bulk sync)
	if len(headers) < xdcBatchThreshold {
		select {
		case xdcAncestorCh <- resp:
			log.Trace("XDC header delivered to ancestor channel", "peer", peerId, "count", len(headers))
		default:
			log.Warn("XDC ancestor header channel full", "peer", peerId, "count", len(headers))
		}
	} else {
		select {
		case xdcBatchCh <- resp:
			log.Trace("XDC header delivered to batch channel", "peer", peerId, "count", len(headers))
		default:
			log.Warn("XDC batch header channel full", "peer", peerId, "count", len(headers))
		}
	}
}

// xdcBodyCh is used to receive bodies from the legacy (non-RequestId) handler
var xdcBodyCh = make(chan xdcBodyResponse, 16)

type xdcBodyResponse struct {
	peerId string
	txs    [][]*types.Transaction
	uncles [][]*types.Header
}

// DeliverBodiesXDC delivers bodies received from XDC peers (legacy format)
func (d *Downloader) DeliverBodiesXDC(peerId string, txs [][]*types.Transaction, uncles [][]*types.Header) {
	select {
	case xdcBodyCh <- xdcBodyResponse{peerId: peerId, txs: txs, uncles: uncles}:
	default:
		log.Warn("XDC body delivery channel full", "peer", peerId)
	}
}

// SynchroniseXDC starts a sync with the given peer (XDC pre-merge style)
func (d *Downloader) SynchroniseXDC(id string, head common.Hash, td *big.Int, mode SyncMode) error {
	err := d.synchroniseXDC(id, head, td, mode)

	switch err {
	case nil, errBusy, errCanceled:
		return err
	}

	if errors.Is(err, errInvalidChain) || errors.Is(err, errBadPeer) || errors.Is(err, errInvalidAncestor) {
		// Only drop peers for truly malicious behavior (bad data)
		log.Warn("XDC sync failed, dropping peer", "peer", id, "err", err)
		if d.dropPeer != nil {
			d.dropPeer(id)
		}
		return err
	}
	if errors.Is(err, errTimeout) || errors.Is(err, errStallingPeer) || errors.Is(err, errEmptyHeaderSet) ||
		errors.Is(err, errPeersUnavailable) || errors.Is(err, errTooOld) {
		// Timeouts and stalls — don't drop peer, just retry later
		log.Warn("XDC sync failed (will retry)", "peer", id, "err", err)
		return err
	}
	log.Warn("XDC sync failed, retrying", "err", err)
	return err
}

// synchroniseXDC performs the actual sync with the given peer
func (d *Downloader) synchroniseXDC(id string, hash common.Hash, td *big.Int, mode SyncMode) error {
	// Make sure only one goroutine is ever allowed past this point at once
	if !d.synchronising.CompareAndSwap(false, true) {
		return errBusy
	}
	defer d.synchronising.Store(false)

	// Post a user notification of the sync (only once per session)
	if d.notified.CompareAndSwap(false, true) {
		log.Info("XDC block synchronisation started")
	}

	// Reset the queue and peer state
	d.queue.Reset(blockCacheMaxItems, blockCacheInitialItems)
	d.peers.Reset()

	// Drain channels
	for _, ch := range []chan bool{d.queue.blockWakeCh, d.queue.receiptWakeCh} {
		select {
		case <-ch:
		default:
		}
	}
	for empty := false; !empty; {
		select {
		case <-d.headerProcCh:
		default:
			empty = true
		}
	}
	// Drain XDC header channels (both ancestor and batch)
	for {
		select {
		case <-xdcAncestorCh:
		default:
			goto drainBatch
		}
	}
drainBatch:
	for {
		select {
		case <-xdcBatchCh:
		default:
			goto done
		}
	}
done:

	// Create cancel channel for aborting mid-flight
	d.cancelLock.Lock()
	d.cancelCh = make(chan struct{})
	d.cancelLock.Unlock()

	defer d.Cancel()

	// Set the sync mode
	d.mode.Store(uint32(mode))
	defer d.mode.Store(0)

	// Get the peer
	peer := d.peers.Peer(id)
	if peer == nil {
		return errUnknownPeer
	}

	return d.syncWithPeerXDC(peer, hash, td)
}

// syncWithPeerXDC starts sync with a specific peer
func (d *Downloader) syncWithPeerXDC(p *peerConnection, hash common.Hash, td *big.Int) (err error) {
	d.mux.Post(StartEvent{})
	defer func() {
		if err != nil {
			d.mux.Post(FailedEvent{err})
		} else {
			latest := d.blockchain.CurrentHeader()
			d.mux.Post(DoneEvent{latest})
		}
	}()

	mode := d.getMode()
	log.Info("XDC sync: synchronising with peer", "peer", p.id, "head", hash.Hex()[:16], "td", td, "mode", mode)

	defer func(start time.Time) {
		log.Debug("XDC sync: terminated", "elapsed", time.Since(start))
	}(time.Now())

	// Fetch the peer's head header using legacy format
	latest, err := d.fetchHeightXDC(p, hash)
	if err != nil {
		return err
	}
	height := latest.Number.Uint64()
	log.Info("XDC sync: remote head identified", "number", height, "hash", latest.Hash().Hex()[:16])

	// Find common ancestor
	origin, err := d.findAncestorXDC(p, latest)
	if err != nil {
		return err
	}
	log.Info("XDC sync: common ancestor found", "number", origin)

	// For XDPoS: on FIRST sync only, adjust origin to include the most recent checkpoint.
	// This ensures we have masternode lists for validating subsequent blocks.
	// Skip adjustment on resume (when origin == local head) to avoid re-downloading.
	const xdposEpoch = uint64(900)
	localHead := d.blockchain.CurrentBlock().Number.Uint64()
	if origin > xdposEpoch && origin > localHead {
		// First sync or significant reorg — include checkpoint
		checkpoint := origin - (origin % xdposEpoch)
		if checkpoint > 0 && checkpoint < origin {
			log.Info("XDC sync: adjusting origin to include checkpoint", "original", origin, "checkpoint", checkpoint)
			origin = checkpoint
		}
	} else if origin <= localHead {
		log.Debug("XDC sync: resume sync, skipping checkpoint adjustment", "origin", origin, "localHead", localHead)
	}

	// Update sync stats
	d.syncStatsLock.Lock()
	if d.syncStatsChainHeight <= origin || d.syncStatsChainOrigin > origin {
		d.syncStatsChainOrigin = origin
	}
	d.syncStatsChainHeight = height
	d.syncStatsLock.Unlock()

	// Calculate pivot for snap sync
	pivot := uint64(0)
	if mode == ethconfig.SnapSync {
		if height <= uint64(fsMinFullBlocks) {
			origin = 0
		} else {
			pivot = height - uint64(fsMinFullBlocks)
			if pivot <= origin {
				origin = pivot - 1
			}
		}
	}

	// Snap sync requires the pivot header before processSnapSyncContent starts.
	if mode == ethconfig.SnapSync && pivot != 0 {
		headers, err := d.requestHeadersByNumberXDC(p, pivot, 1, 0, false)
		if err != nil {
			return fmt.Errorf("failed to fetch snap pivot header %d: %w", pivot, err)
		}
		if len(headers) != 1 || headers[0].Number.Uint64() != pivot {
			return fmt.Errorf("invalid snap pivot header: requested %d, received %d headers", pivot, len(headers))
		}
		d.pivotLock.Lock()
		d.pivotHeader = headers[0]
		d.pivotLock.Unlock()
		log.Info("XDC snap pivot header initialized", "number", pivot, "root", headers[0].Root)
	}

	d.committed.Store(true)
	if mode == ethconfig.SnapSync && pivot != 0 {
		d.committed.Store(false)
	}

	// Prepare the queue
	d.queue.Prepare(origin+1, mode)

	// Run the sync fetchers
	fetchers := []func() error{
		func() error { return d.fetchHeadersXDC(p, origin+1, pivot, height) },
		func() error { return d.fetchBodiesXDC(p, origin+1) },
	}
	if mode == ethconfig.SnapSync {
		fetchers = append(fetchers, func() error { return d.fetchReceipts(origin + 1) })
	}
	fetchers = append(fetchers, func() error { return d.processHeaders(origin + 1) })

	if mode == ethconfig.SnapSync {
		fetchers = append(fetchers, d.processSnapSyncContent)
	} else {
		fetchers = append(fetchers, d.processFullSyncContent)
	}

	return d.spawnSync(fetchers)
}

// fetchHeightXDC gets the header for the given hash from the peer using legacy format
func (d *Downloader) fetchHeightXDC(p *peerConnection, hash common.Hash) (*types.Header, error) {
	log.Debug("XDC sync: fetching head header (legacy)", "hash", hash.Hex()[:16])

	// Use legacy request (no RequestId wrapper)
	if err := p.peer.RequestHeadersByHashLegacy(hash, 1, 0, false); err != nil {
		return nil, fmt.Errorf("failed to request header: %w", err)
	}

	// Wait for response on the XDC header channel
	timeout := time.NewTimer(30 * time.Second)
	defer timeout.Stop()

	for {
		select {
		case resp := <-xdcAncestorCh:
			if resp.peerId != p.id {
				// Response from different peer, put it back and continue
				select {
				case xdcAncestorCh <- resp:
				default:
				}
				continue
			}
			if len(resp.headers) != 1 {
				return nil, fmt.Errorf("expected 1 header, got %d", len(resp.headers))
			}
			return resp.headers[0], nil

		case <-timeout.C:
			return nil, errTimeout

		case <-d.cancelCh:
			return nil, errCanceled
		}
	}
}

// drainHeaderChannels removes any stale responses from both header channels
func drainHeaderChannels() {
	// Drain ancestor channel
	for {
		select {
		case <-xdcAncestorCh:
			// Discard stale response
		default:
			goto drainBatch
		}
	}
drainBatch:
	// Drain batch channel
	for {
		select {
		case <-xdcBatchCh:
			// Discard stale response
		default:
			return
		}
	}
}

// requestHeadersByNumberXDC requests headers with timeout handling using legacy format
// Uses appropriate channel based on expected response size to avoid race conditions
func (d *Downloader) requestHeadersByNumberXDC(p *peerConnection, from uint64, count, skip int, reverse bool) ([]*types.Header, error) {
	// Determine which channel to use based on request count
	isSingleRequest := count < xdcBatchThreshold
	var headerCh chan xdcHeaderResponse
	if isSingleRequest {
		headerCh = xdcAncestorCh
	} else {
		headerCh = xdcBatchCh
	}

	// Drain any stale responses before making new request
	drainHeaderChannels()

	// Use legacy request (no RequestId wrapper)
	if err := p.peer.RequestHeadersByNumberLegacy(from, count, skip, reverse); err != nil {
		return nil, fmt.Errorf("failed to request headers: %w", err)
	}

	timeout := time.NewTimer(30 * time.Second)
	defer timeout.Stop()

	for {
		select {
		case resp := <-headerCh:
			if resp.peerId != p.id {
				// Response from different peer, put it back
				select {
				case headerCh <- resp:
				default:
				}
				continue
			}
			// Match by first header number (most reliable)
			if len(resp.headers) > 0 {
				firstNum := resp.headers[0].Number.Uint64()
				// For binary search (count=1), check exact match
				if count == 1 && firstNum != from {
					log.Debug("XDC sync: skipping response (wrong first header)", "expected", from, "got", firstNum)
					continue
				}
				// For span search, check approximate match
				if count > 1 && len(resp.headers) != count {
					// Different count - might be from different request
					// But accept if first header matches our range
					if firstNum < from || firstNum > from+uint64(count*skip) {
						log.Debug("XDC sync: skipping response (out of range)", "from", from, "firstNum", firstNum)
						continue
					}
				}
			}
			return resp.headers, nil

		case <-timeout.C:
			return nil, errTimeout

		case <-d.cancelCh:
			return nil, errCanceled
		}
	}
}

// findAncestorXDC finds common ancestor using span search then binary search
func (d *Downloader) findAncestorXDC(p *peerConnection, remoteHeader *types.Header) (uint64, error) {
	var (
		floor        = int64(-1)
		localHeight  = d.blockchain.CurrentBlock().Number.Uint64()
		remoteHeight = remoteHeader.Number.Uint64()
	)

	log.Debug("XDC sync: finding ancestor", "local", localHeight, "remote", remoteHeight)

	if localHeight >= MaxForkAncestry {
		floor = int64(localHeight - MaxForkAncestry)
	}

	// If we're starting from scratch, ancestor is 0
	if localHeight == 0 {
		log.Info("XDC sync: starting from genesis, ancestor is 0")
		return 0, nil
	}

	// Calculate span parameters
	from, count, skip, max := calculateRequestSpanXDC(remoteHeight, localHeight)
	log.Debug("XDC sync: span search", "from", from, "count", count, "skip", skip, "max", max)

	// Request headers for span search
	headers, err := d.requestHeadersByNumberXDC(p, uint64(from), count, skip, false)
	if err != nil {
		return 0, err
	}

	if len(headers) == 0 {
		log.Warn("XDC sync: empty header set in ancestor search")
		return 0, errEmptyHeaderSet
	}

	// Find the highest known block in the response
	number, hash := uint64(0), common.Hash{}
	for i := len(headers) - 1; i >= 0; i-- {
		if headers[i].Number.Int64() < from || headers[i].Number.Uint64() > max {
			continue
		}
		h := headers[i].Hash()
		n := headers[i].Number.Uint64()

		if d.blockchain.HasBlock(h, n) {
			number, hash = n, h
			break
		}
	}

	// If we found an ancestor, return it
	if hash != (common.Hash{}) {
		if int64(number) <= floor {
			log.Warn("XDC sync: ancestor below floor", "number", number, "floor", floor)
			return 0, errInvalidAncestor
		}
		log.Info("XDC sync: found ancestor in span", "number", number)
		return number, nil
	}

	// Binary search for ancestor
	log.Debug("XDC sync: binary searching for ancestor")
	start, end := uint64(0), remoteHeight
	if floor > 0 {
		start = uint64(floor)
	}

	for start+1 < end {
		check := (start + end) / 2

		headers, err := d.requestHeadersByNumberXDC(p, check, 1, 0, false)
		if err != nil {
			return 0, err
		}
		if len(headers) != 1 {
			return 0, fmt.Errorf("expected 1 header, got %d", len(headers))
		}

		h := headers[0].Hash()
		n := headers[0].Number.Uint64()

		if d.blockchain.HasBlock(h, n) {
			start = check
			hash = h
		} else {
			end = check
		}
	}

	if int64(start) <= floor {
		return 0, errInvalidAncestor
	}

	log.Info("XDC sync: found ancestor via binary search", "number", start)
	return start, nil
}

// fetchHeadersXDC downloads headers from the peer and feeds them to the processor
func (d *Downloader) fetchHeadersXDC(p *peerConnection, from uint64, pivot uint64, targetHeight uint64) error {
	log.Info("XDC sync: downloading headers", "from", from, "pivot", pivot, "target", targetHeight)

	batchSize := 1 // Temporary single historical-header test

	for from <= targetHeight {
		select {
		case <-d.cancelCh:
			return errCanceled
		default:
		}

		count := batchSize
		if from+uint64(count) > targetHeight {
			count = int(targetHeight - from + 1)
		}

		log.Debug("XDC sync: requesting headers", "from", from, "count", count)

		headers, err := d.requestHeadersByNumberXDC(p, from, count, 0, false)
		if err != nil {
			return err
		}

		if len(headers) == 0 {
			log.Warn("XDC sync: no headers received")
			return errEmptyHeaderSet
		}

		log.Debug("XDC sync: received headers", "count", len(headers), "first", headers[0].Number, "last", headers[len(headers)-1].Number)

		// Compute hashes for the headers
		hashes := make([]common.Hash, len(headers))
		for i, h := range headers {
			hashes[i] = h.Hash()
		}

		// Feed to the header processor
		select {
		case d.headerProcCh <- &headerTask{headers: headers, hashes: hashes}:
		case <-d.cancelCh:
			return errCanceled
		}

		// Update from for next batch
		from = headers[len(headers)-1].Number.Uint64() + 1

		// Check if we've reached the target
		if headers[len(headers)-1].Number.Uint64() >= targetHeight {
			log.Info("XDC sync: header download complete", "target", targetHeight)
			break
		}

		// Small delay to avoid hammering peer
		time.Sleep(10 * time.Millisecond)
	}

	// Signal header processor that all headers have been sent.
	// processHeaders will then send false on blockWakeCh, telling
	// fetchBodiesXDC that no more bodies will be queued.
	select {
	case d.headerProcCh <- &headerTask{}:
		log.Debug("XDC sync: sent header completion signal")
	case <-d.cancelCh:
		return errCanceled
	}

	return nil
}

// fetchBodiesXDC downloads block bodies using legacy XDC format.
// Uses ALL available peers (not just the sync trigger peer) and listens to
// blockWakeCh for proper completion signaling from the header processor.
func (d *Downloader) fetchBodiesXDC(p *peerConnection, from uint64) error {
	log.Info("XDC sync: downloading bodies (multi-peer)", "from", from)

	// Track in-flight requests per peer: peerId -> request headers
	inFlight := make(map[string][]*types.Header)

	// Track peers that have timed out consecutively (for backoff)
	peerTimeouts := make(map[string]int)

	// Whether the header processor has signaled completion
	headersComplete := false

	// Stall detection
	lastProgress := time.Now()
	const stallTimeout = 120 * time.Second // 2 min with no progress = stall

	for {
		select {
		case <-d.cancelCh:
			return errCanceled
		default:
		}

		// Check for header completion signal (non-blocking)
		select {
		case cont := <-d.queue.blockWakeCh:
			if !cont {
				headersComplete = true
				log.Info("XDC sync: header processing complete, draining remaining bodies")
			}
		default:
		}

		// Check if we're truly done: headers complete + no pending + no in-flight
		pending := d.queue.PendingBodies()
		flying := len(inFlight)
		if headersComplete && pending == 0 && flying == 0 {
			log.Info("XDC sync: body download complete", "elapsed", time.Since(lastProgress))
			return nil
		}

		// Stall detection: if we have work but no progress for stallTimeout
		if pending > 0 || flying > 0 {
			if time.Since(lastProgress) > stallTimeout {
				log.Warn("XDC sync: body download stalled", "pending", pending, "inFlight", flying,
					"elapsed", time.Since(lastProgress))
				return errTimeout
			}
		}

		// Dispatch work to idle peers
		dispatched := 0
		if pending > 0 {
			// Get all connected peers, prefer ones that haven't timed out
			allPeers := d.peers.AllPeers()
			for _, peer := range allPeers {
				if pending <= 0 {
					break
				}
				// Skip peers with in-flight requests
				if _, ok := inFlight[peer.id]; ok {
					continue
				}
				// Skip peers with too many consecutive timeouts (backoff)
				if peerTimeouts[peer.id] >= 3 {
					continue
				}

				// Reserve a chunk of bodies for this peer
				batchSize := 64 // Conservative batch size
				if peerTimeouts[peer.id] > 0 {
					batchSize = 32 // Smaller batches for flaky peers
				}
				request, _, _ := d.queue.ReserveBodies(peer, batchSize)
				if request == nil {
					continue
				}

				// Build hash list
				hashes := make([]common.Hash, len(request.Headers))
				for i, header := range request.Headers {
					hashes[i] = header.Hash()
				}

				log.Debug("XDC sync: requesting bodies", "peer", peer.id[:8], "count", len(hashes),
					"first", request.Headers[0].Number)

				if err := peer.peer.RequestBodiesLegacy(hashes); err != nil {
					log.Debug("XDC sync: body request send failed", "peer", peer.id[:8], "err", err)
					d.queue.ExpireBodies(peer.id)
					continue
				}

				inFlight[peer.id] = request.Headers
				dispatched++
				pending = d.queue.PendingBodies() // Refresh count
			}
		}

		// If nothing is in-flight and nothing pending and headers not complete, wait for wake
		if len(inFlight) == 0 && pending == 0 && !headersComplete {
			select {
			case cont := <-d.queue.blockWakeCh:
				if !cont {
					headersComplete = true
					log.Info("XDC sync: header processing complete (waited)")
				}
				continue
			case <-d.cancelCh:
				return errCanceled
			case <-time.After(500 * time.Millisecond):
				// Periodic check
				continue
			}
		}

		// If nothing in-flight but still pending, short sleep and retry dispatch
		if len(inFlight) == 0 && pending > 0 {
			time.Sleep(50 * time.Millisecond)
			continue
		}

		// Wait for ANY response (from any peer) or timeout
		// Use shortest timeout: 20s per request
		timer := time.NewTimer(30 * time.Second)

		select {
		case resp := <-xdcBodyCh:
			timer.Stop()

			// Find which peer this response is from
			reqHeaders, ok := inFlight[resp.peerId]
			if !ok {
				// Response from peer we didn't request from (late response, etc.)
				// Try to deliver anyway if possible
				log.Debug("XDC sync: body response from unexpected peer", "peer", resp.peerId[:8])
			}
			delete(inFlight, resp.peerId)

			bodyCount := len(resp.txs)
			if bodyCount == 0 {
				log.Debug("XDC sync: empty body response", "peer", resp.peerId[:8])
				// Put headers back in queue
				if ok {
					_ = d.queue.ExpireBodies(resp.peerId)
				}
				peerTimeouts[resp.peerId]++
				continue
			}

			if len(resp.uncles) != bodyCount {
				log.Warn("XDC sync: tx/uncle count mismatch", "peer", resp.peerId[:8],
					"txs", bodyCount, "uncles", len(resp.uncles))
				if ok {
					_ = d.queue.ExpireBodies(resp.peerId)
				}
				peerTimeouts[resp.peerId]++
				continue
			}

			// Compute hashes for delivery validation
			hasher := trie.NewStackTrie(nil)
			txHashes := make([]common.Hash, bodyCount)
			uncleHashes := make([]common.Hash, bodyCount)
			withdrawals := make([][]*types.Withdrawal, bodyCount)
			withdrawalHashes := make([]common.Hash, bodyCount)

			for i := 0; i < bodyCount; i++ {
				txHashes[i] = types.DeriveSha(types.Transactions(resp.txs[i]), hasher)
				uncleHashes[i] = types.CalcUncleHash(resp.uncles[i])
			}

			accepted, err := d.queue.DeliverBodies(resp.peerId, resp.txs, txHashes,
				resp.uncles, uncleHashes, withdrawals, withdrawalHashes)
			if err != nil {
				log.Warn("XDC sync: body delivery failed", "peer", resp.peerId[:8], "err", err)
				peerTimeouts[resp.peerId]++
			} else {
				log.Debug("XDC sync: bodies delivered", "peer", resp.peerId[:8],
					"accepted", accepted, "requested", len(reqHeaders))
				if accepted > 0 {
					lastProgress = time.Now()
					peerTimeouts[resp.peerId] = 0 // Reset timeout counter on success
				}
			}

		case cont := <-d.queue.blockWakeCh:
			timer.Stop()
			if !cont {
				headersComplete = true
				log.Info("XDC sync: header processing complete (during body fetch)")
			}

		case <-timer.C:
			// Timeout waiting for any response — expire ALL in-flight requests
			// and put their headers back in the queue for reassignment
			for peerId := range inFlight {
				d.queue.ExpireBodies(peerId)
				peerTimeouts[peerId]++
				log.Debug("XDC sync: body request timed out", "peer", peerId[:8],
					"consecutive", peerTimeouts[peerId])

				// Drop peers that consistently timeout
				if peerTimeouts[peerId] >= 5 {
					log.Warn("XDC sync: dropping consistently slow peer", "peer", peerId[:8])
					if d.dropPeer != nil {
						d.dropPeer(peerId)
					}
					delete(peerTimeouts, peerId)
				}
			}
			inFlight = make(map[string][]*types.Header) // Clear all in-flight

		case <-d.cancelCh:
			timer.Stop()
			return errCanceled
		}
	}
}

// calculateRequestSpanXDC calculates header request parameters
func calculateRequestSpanXDC(remoteHeight, localHeight uint64) (int64, int, int, uint64) {
	var (
		from     int
		count    int
		MaxCount = MaxHeaderFetch / 16
	)

	requestHead := int(remoteHeight) - 1
	if requestHead < 0 {
		requestHead = 0
	}

	requestBottom := int(localHeight - 1)
	if requestBottom < 0 {
		requestBottom = 0
	}

	totalSpan := requestHead - requestBottom
	span := 1 + totalSpan/MaxCount
	if span < 2 {
		span = 2
	}
	if span > 16 {
		span = 16
	}

	count = 1 + totalSpan/span
	if count > MaxCount {
		count = MaxCount
	}
	if count < 2 {
		count = 2
	}

	from = requestHead - (count-1)*span
	if from < 0 {
		from = 0
	}

	max := from + (count-1)*span
	return int64(from), count, span - 1, uint64(max)
}

// XDCHeaderDeliveryLock protects concurrent header delivery
var XDCHeaderDeliveryLock sync.Mutex
