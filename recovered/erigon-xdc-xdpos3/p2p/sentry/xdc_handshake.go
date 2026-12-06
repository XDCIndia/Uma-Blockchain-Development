// Copyright 2024 XDC Network
// XDC-specific handshake support for Erigon

package sentry

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/big"
	"sync"
	"time"

	"github.com/erigontech/erigon/common"
	"github.com/erigontech/erigon/common/dbg"
	"github.com/erigontech/erigon/execution/rlp"
	"github.com/erigontech/erigon/node/gointerfaces"
	"github.com/erigontech/erigon/node/gointerfaces/sentryproto"
	"github.com/erigontech/erigon/p2p"
	"github.com/erigontech/erigon/p2p/forkid"
	"github.com/erigontech/erigon/p2p/protocols/eth"
)

// StatusPacket62 is the eth/62 status message without ForkID (XDC compatible)
type StatusPacket62 struct {
	ProtocolVersion uint32
	NetworkID       uint64
	TD              *big.Int
	Head            common.Hash
	Genesis         common.Hash
}

// StatusPacket66 is the eth/66 status message WITH ForkID
type StatusPacket66 struct {
	ProtocolVersion uint32
	NetworkID       uint64
	TD              *big.Int
	Head            common.Hash
	Genesis         common.Hash
	ForkID          forkid.ID
}

// encodeStatusPacket62 creates a status packet without ForkID for XDC compatibility.
//
// CONSENSUS/SYNC NOTE: XDC is pre-merge and does not use total difficulty meaningfully
// for gossip decisions. Legacy XDPoSChain and go-ethereum-XDC report Status.TD as the
// current block number, so peers use it to decide whom to gossip NewBlock to. If we
// report the real cumulative TD (which is > block number because of mixed in-turn/
// out-of-turn difficulty), legacy treats us as ahead/caught-up and stops sending
// NewBlock, causing the follower to stall after catch-up (#300/#131).
//
// Therefore, for XDC protocols (eth/62, eth/63, XDPOS2/100), advertise TD = block
// number, matching go-ethereum-XDC's estimateXDTDP(). Incoming peer TD is still the
// real cumulative TD; the catch-up fix in sentry_grpc_server.go seeds peer height at
// the genesis floor and relies on BFT votes/QC-sync for the true height.
func encodeStatusPacket62(status *sentryproto.StatusData, version uint) StatusPacket62 {
	genesisHash := gointerfaces.ConvertH256ToHash(status.ForkData.Genesis)
	return StatusPacket62{
		ProtocolVersion: uint32(version),
		NetworkID:       status.NetworkId,
		TD:              new(big.Int).SetUint64(status.MaxBlockHeight),
		Head:            gointerfaces.ConvertH256ToHash(status.BestHash),
		Genesis:         genesisHash,
	}
}

// compatStatusPacket62 validates an XDC status packet (no ForkID check)
func compatStatusPacket62(reply StatusPacket62, status *sentryproto.StatusData, version, minVersion uint) error {
	expectedNetworkID := status.NetworkId
	if reply.NetworkID != expectedNetworkID {
		return fmt.Errorf("network id does not match: theirs %d, ours %d", reply.NetworkID, expectedNetworkID)
	}
	if uint(reply.ProtocolVersion) > version {
		return fmt.Errorf("version is more than what this sentry supports: theirs %d, max %d", reply.ProtocolVersion, version)
	}
	if uint(reply.ProtocolVersion) < minVersion {
		return fmt.Errorf("version is less than allowed minimum: theirs %d, min %d", reply.ProtocolVersion, minVersion)
	}
	genesisHash := gointerfaces.ConvertH256ToHash(status.ForkData.Genesis)
	if reply.Genesis != genesisHash {
		return fmt.Errorf("genesis hash does not match: theirs %x, ours %x", reply.Genesis, genesisHash)
	}
	return nil
}

// decodeStatusFlexible tries to decode status as either StatusPacket62 (no ForkID) or StatusPacket66 (with ForkID)
// Returns StatusPacket62 format regardless of input format (ignores ForkID if present)
func decodeStatusFlexible(data []byte) (*StatusPacket62, error) {
	// First try decoding as StatusPacket62 (5 fields, no ForkID)
	var reply62 StatusPacket62
	if err := rlp.DecodeBytes(data, &reply62); err == nil {
		return &reply62, nil
	}

	// Try decoding as StatusPacket66 (6 fields, with ForkID)
	var reply66 StatusPacket66
	if err := rlp.DecodeBytes(data, &reply66); err == nil {
		// Convert to StatusPacket62 (ignore ForkID for XDC)
		return &StatusPacket62{
			ProtocolVersion: reply66.ProtocolVersion,
			NetworkID:       reply66.NetworkID,
			TD:              reply66.TD,
			Head:            reply66.Head,
			Genesis:         reply66.Genesis,
		}, nil
	}

	return nil, fmt.Errorf("failed to decode status packet (tried both 5-field and 6-field formats)")
}

// handShakeXDC performs handshake with XDC nodes using StatusPacket62 (no ForkID)
// For eth/66, we send without ForkID but accept responses with or without ForkID
func handShakeXDC(
	ctx context.Context,
	status *sentryproto.StatusData,
	rw p2p.MsgReadWriter,
	version uint,
	minVersion uint,
	timeout time.Duration,
) (*StatusPacket62, *p2p.PeerError) {
	errChan := make(chan *p2p.PeerError, 2)
	resultChan := make(chan StatusPacket62, 1)

	// Send our status (without ForkID for XDC compatibility)
	go func() {
		defer dbg.LogPanic()
		payload := encodeStatusPacket62(status, version)
		// fmt.Printf("[DEBUG] XDC handshake sending: version=%d, networkId=%d, genesis=%x\n",
		//	payload.ProtocolVersion, payload.NetworkID, payload.Genesis)
		if err := p2p.Send(rw, eth.StatusMsg, payload); err == nil {
			errChan <- nil
		} else {
			errChan <- p2p.NewPeerError(p2p.PeerErrorStatusSend, p2p.DiscNetworkError, err, "sentry.handShakeXDC failed to send eth Status")
		}
	}()

	// Read and validate peer status
	go func() {
		defer dbg.LogPanic()
		msg, err := rw.ReadMsg()
		if err != nil {
			errChan <- p2p.NewPeerError(p2p.PeerErrorStatusReceive, p2p.DiscNetworkError, err, "handShakeXDC rw.ReadMsg error")
			return
		}
		defer msg.Discard()
		if msg.Code != eth.StatusMsg {
			errChan <- p2p.NewPeerError(p2p.PeerErrorStatusDecode, p2p.DiscProtocolError, fmt.Errorf("first msg has code %x (!= %x)", msg.Code, eth.StatusMsg), "handShakeXDC wrong code")
			return
		}
		if msg.Size > eth.ProtocolMaxMsgSize {
			errChan <- p2p.NewPeerError(p2p.PeerErrorStatusDecode, p2p.DiscProtocolError, fmt.Errorf("message is too large %d, limit %d", msg.Size, eth.ProtocolMaxMsgSize), "handShakeXDC too large")
			return
		}

		// Read the raw message data
		data := make([]byte, msg.Size)
		if _, err := io.ReadFull(msg.Payload, data); err != nil {
			errChan <- p2p.NewPeerError(p2p.PeerErrorStatusReceive, p2p.DiscNetworkError, err, "handShakeXDC read payload error")
			return
		}

		// Try flexible decoding (handles both with and without ForkID)
		reply, err := decodeStatusFlexible(data)
		if err != nil {
			// fmt.Printf("[DEBUG] XDC handshake decode error: %v (data len=%d)\n", err, len(data))
			errChan <- p2p.NewPeerError(p2p.PeerErrorStatusDecode, p2p.DiscProtocolError, fmt.Errorf("decode message: %w", err), "handShakeXDC decode error")
			return
		}
		// fmt.Printf("[DEBUG] XDC handshake received: version=%d, networkId=%d, genesis=%x, head=%x\n",
		//	reply.ProtocolVersion, reply.NetworkID, reply.Genesis, reply.Head)

		if err := compatStatusPacket62(*reply, status, version, minVersion); err != nil {
			// fmt.Printf("[DEBUG] XDC handshake compat error: %v\n", err)
			errChan <- p2p.NewPeerError(p2p.PeerErrorStatusIncompatible, p2p.DiscUselessPeer, err, "handShakeXDC incompatible")
			return
		}

		resultChan <- *reply
		errChan <- nil
	}()

	t := time.NewTimer(timeout)
	defer t.Stop()
	for i := 0; i < 2; i++ {
		select {
		case err := <-errChan:
			if err != nil {
				return nil, err
			}
		case <-t.C:
			return nil, p2p.NewPeerError(p2p.PeerErrorStatusHandshakeTimeout, p2p.DiscReadTimeout, nil, "sentry.handShakeXDC timeout")
		case <-ctx.Done():
			return nil, p2p.NewPeerError(p2p.PeerErrorDiscReason, p2p.DiscQuitting, ctx.Err(), "sentry.handShakeXDC ctx.Done")
		}
	}
	t2 := time.NewTimer(timeout)
	defer t2.Stop()
	select {
	case reply := <-resultChan:
		return &reply, nil
	case <-t2.C:
		return nil, p2p.NewPeerError(p2p.PeerErrorStatusHandshakeTimeout, p2p.DiscReadTimeout, nil, "sentry.handShakeXDC timeout (awaiting result)")
	case <-ctx.Done():
		return nil, p2p.NewPeerError(p2p.PeerErrorDiscReason, p2p.DiscQuitting, ctx.Err(), "sentry.handShakeXDC ctx.Done (awaiting result)")
	}
}

// IsXDCProtocol checks if a protocol version is XDC-compatible
// XDC uses all eth protocols but WITHOUT ForkID in status messages
// Supports eth/62, eth/63, eth/66, eth/68, eth/100, and eth/101 for XDC mainnet peer connections
func IsXDCProtocol(version uint) bool {
	return version == 62 || version == 63 || version == 66 || version == 68 || version == 100 || version == 101
}

// IsXDCProtocol63 checks if a protocol version is XDC-compatible for eth/63
// This enables connection to XDC mainnet peers without requiring trusted peers
func IsXDCProtocol63(version uint) bool {
	return version == 62 || version == 63 || version == 100 || version == 101
}

// focilActiveFn reports whether FOCIL (EIP-7805) is active on the local chain.
// It is set once from the consensus engine at startup (SetFOCILActiveFunc) and
// consulted during every handshake to decide whether to negotiate the FOCIL
// capability. Nil means FOCIL is not active — the safe default for a chain
// whose config has no FOCILRound.
//
// Mirrors geth eth/handler.go, which computes `ourCapabilities` from
// pm.chainconfig.IsFOCIL(head.Number) at handshake time.
var (
	focilActiveMu sync.RWMutex
	focilActiveFn func() bool
)

// SetFOCILActiveFunc installs the local-chain FOCIL activation probe used
// during handshake capability negotiation. Pass nil to disable FOCIL
// negotiation (e.g. on chains without a FOCIL fork configured). Must be
// called once at startup after the chain config is known.
func SetFOCILActiveFunc(fn func() bool) {
	focilActiveMu.Lock()
	defer focilActiveMu.Unlock()
	focilActiveFn = fn
}

// localFOCILActive reports whether the local chain's FOCIL fork is currently
// active, consulting the probe installed by SetFOCILActiveFunc. Fails closed:
// a nil probe reports false.
func localFOCILActive() bool {
	focilActiveMu.RLock()
	fn := focilActiveFn
	focilActiveMu.RUnlock()
	if fn == nil {
		return false
	}
	return fn()
}

// LocalFOCILActive exposes localFOCILActive for the protocol advertisement
// gate in node/eth/backend.go. Both the xdpos3/101 advertisement decision and
// the per-handshake capability negotiation route through the same probe, so
// they can never disagree.
func LocalFOCILActive() bool {
	return localFOCILActive()
}

// NegotiateCapabilities computes the capability bitmap to store for a peer,
// mirroring geth eth/peer.go Handshake:
//
//	remoteCapabilities = CapabilityFOCIL if negotiatedVersion == xdpos3 (101)
//	peerCapabilities   = ourCapabilities & remoteCapabilities
//
// The 5-field statusData packet carries NO capability field (legacy
// compatibility), so the remote side's FOCIL support is inferred from the
// protocol version negotiated on the wire — xdpos3/101 is defined to carry
// FOCIL message support. The effective capability is the intersection with
// the local chain's FOCIL activation.
func NegotiateCapabilities(negotiatedVersion uint) uint32 {
	var remote uint32
	if negotiatedVersion == eth.XDPOS3 {
		remote = eth.CapabilityFOCIL
	}
	if !localFOCILActive() {
		return 0
	}
	return eth.CapabilityFOCIL & remote
}

// Ensure bytes import is used
var _ = bytes.NewReader
