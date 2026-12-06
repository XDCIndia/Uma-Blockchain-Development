// Copyright 2024 XDC Network
// XDC Protocol Extensions for Erigon
//
// XDC Network uses legacy Ethereum protocols (eth/62, eth/63) without ForkID
// validation, plus a custom XDPoS2 protocol (version 100) for consensus messages.

package eth

import (
	"fmt"
	"io"
	"math/big"

	"github.com/erigontech/erigon/common"
	"github.com/erigontech/erigon/execution/rlp"
	"github.com/erigontech/erigon/node/gointerfaces/sentryproto"
)

// XDC Protocol versions - defined locally since they're not in the standard direct package
const (
	ETH62  = 62  // XDC legacy - basic block/tx sync
	ETH63  = 63  // XDC legacy - adds GetNodeData
	ETH66  = 66  // eth/66 - adds request-id to messages (NOT used for XDC mainnet)
	ETH68  = 68  // eth/68 - modern Ethereum protocol
	XDPOS2 = 100 // XDPoS 2.0 consensus protocol
	XDPOS3 = 101 // XDPoS 3.0 FOCIL-enabled consensus protocol
)

// XDC Protocol name for capability negotiation
const XDCProtocolName = "xdc"

// XDCProtocolVersions are the supported versions for XDC Network.
//
// XDC nodes advertise [eth/63, eth/62, xdpos2/100] per XDPoSChain v2.6.8.
// - eth/62 and eth/63 are used for block sync (GetBlockHeaders, GetBlockBodies)
// - xdpos2/100 is used for V2 BFT consensus messages (Vote, Timeout, SyncInfo)
//
// Block sync always negotiates eth/63 or eth/62 (not xdpos2/100) since
// both sides prefer the highest common eth version.
// V2 BFT peers that support xdpos2/100 will use that sub-protocol for
// consensus message exchange.
//
// Note: XDCProtocolVersions is ordered highest-first so that eth/63 is
// preferred over eth/62 in capability negotiation, matching geth behavior.
var XDCProtocolVersions = []uint{XDPOS2, ETH63, ETH62}

// XDCBlockSyncVersions are the protocol versions used for block sync only.
// When a peer negotiates xdpos2/100, block sync falls back to eth/63 if
// an eth/63 connection to that peer also exists (or eth/62 otherwise).
var XDCBlockSyncVersions = []uint{ETH63, ETH62}

// XDCProtocolLengths maps protocol versions to message counts
var XDCProtocolLengths = map[uint]uint64{
	ETH62:  8,   // Basic messages (0x00-0x07)
	ETH63:  17,  // + state sync messages
	ETH66:  17,  // eth/66 with request-id
	XDPOS2: 227, // + XDPoS consensus messages
	XDPOS3: 229, // + FOCIL messages (InclusionList, VoteWithIL)
}

// XDCProtocolToString maps XDC protocol versions to names
var XDCProtocolToString = map[uint]string{
	ETH62:  "eth62",
	ETH63:  "eth63",
	XDPOS2: "xdpos2",
	XDPOS3: "xdpos3",
}

// XDC-specific message types
const (
	// Note: 0x08 and 0x09 were previously used for OrderTx/LendingTx but conflicted
	// with ETH66+ protocol messages. These are now unused to maintain compatibility.

	// XDPoS2 consensus messages - MUST match go-ethereum-xdc values!
	// These are at 0xe0-0xe2 to match the official XDPoSChain implementation
	XDPoS2VoteMsg     = 0xe0 // XDPoS2 vote message (224)
	XDPoS2TimeoutMsg  = 0xe1 // XDPoS2 timeout message (225)
	XDPoS2SyncInfoMsg = 0xe2 // XDPoS2 sync info message (226)

	// FOCIL (EIP-7805) messages - xdpos3 only
	XDPoS3InclusionListMsg = 0xe3 // FOCIL inclusion list
	XDPoS3VoteWithILMsg    = 0xe4 // FOCIL vote with IL summary
)

// FOCIL (EIP-7805) peer capability bit.
//
// Mirrors Geth XDPoSChain eth/protocol.go:CapabilityFOCIL. Negotiated per-peer
// during the DevP2P handshake: a peer is FOCIL-capable iff the negotiated
// protocol version is xdpos3/101 (FOCIL is implicit in the version; there is
// no extra status field — see XDPoSChain eth/peer.go Handshake).
const (
	// CapabilityFOCIL is bit 0 of the per-peer capability bitmask. A peer
	// with this bit set understands InclusionListMsg (0xe3) and
	// VoteWithILMsg (0xe4).
	CapabilityFOCIL uint32 = 1 << 0
)

// CapabilityString renders a capability bitmask for logging/debugging.
// Only bits defined in this package are named; unknown bits render as
// "0x<hex>" so future capability additions do not silently disappear.
func CapabilityString(caps uint32) string {
	if caps == 0 {
		return "none"
	}
	s := ""
	if caps&CapabilityFOCIL != 0 {
		s += "focil"
	}
	unknown := caps &^ CapabilityFOCIL
	if unknown != 0 {
		if s != "" {
			s += "|"
		}
		s += fmt.Sprintf("0x%x", unknown)
	}
	return s
}

// SupportsFOCIL reports whether a capability bitmask includes the FOCIL bit.
// Pure helper — does not consult chain config or fork state. Callers that
// need "is FOCIL active on this chain" must check the fork gate separately.
func SupportsFOCIL(caps uint32) bool {
	return caps&CapabilityFOCIL != 0
}

// PeerCapabilitiesForVersion returns the FOCIL capability bitmask implied by
// a negotiated protocol version. Mirrors Geth XDPoSChain eth/peer.go
// Handshake(): FOCIL is implicit in version == xdpos3/101.
//
// This is the canonical "what capabilities does this peer have?" helper —
// it does NOT consult chain config; the caller decides whether to act on
// the capability (e.g., only forward InclusionList if the local FOCIL fork
// is active).
func PeerCapabilitiesForVersion(version uint) uint32 {
	if version == XDPOS3 {
		return CapabilityFOCIL
	}
	return 0
}

// XDCToProto maps XDC protocol versions and message types to sentry MessageIds
// Uses legacy (eth/65) message IDs since XDC doesn't use request-id format
var XDCToProto = map[uint]map[uint64]sentryproto.MessageId{
	ETH62: {
		StatusMsg:          sentryproto.MessageId_STATUS_65,
		NewBlockHashesMsg:  sentryproto.MessageId_NEW_BLOCK_HASHES_65,
		TransactionsMsg:    sentryproto.MessageId_TRANSACTIONS_65,
		GetBlockHeadersMsg: sentryproto.MessageId_GET_BLOCK_HEADERS_65,
		BlockHeadersMsg:    sentryproto.MessageId_BLOCK_HEADERS_65,
		GetBlockBodiesMsg:  sentryproto.MessageId_GET_BLOCK_BODIES_65,
		BlockBodiesMsg:     sentryproto.MessageId_BLOCK_BODIES_65,
		NewBlockMsg:        sentryproto.MessageId_NEW_BLOCK_65,
	},
	ETH63: {
		StatusMsg:          sentryproto.MessageId_STATUS_65,
		NewBlockHashesMsg:  sentryproto.MessageId_NEW_BLOCK_HASHES_65,
		TransactionsMsg:    sentryproto.MessageId_TRANSACTIONS_65,
		GetBlockHeadersMsg: sentryproto.MessageId_GET_BLOCK_HEADERS_65,
		BlockHeadersMsg:    sentryproto.MessageId_BLOCK_HEADERS_65,
		GetBlockBodiesMsg:  sentryproto.MessageId_GET_BLOCK_BODIES_65,
		BlockBodiesMsg:     sentryproto.MessageId_BLOCK_BODIES_65,
		NewBlockMsg:        sentryproto.MessageId_NEW_BLOCK_65,
		GetReceiptsMsg:     sentryproto.MessageId_GET_RECEIPTS_65,
		ReceiptsMsg:        sentryproto.MessageId_RECEIPTS_65,
	},
	XDPOS2: {
		StatusMsg:          sentryproto.MessageId_STATUS_65,
		NewBlockHashesMsg:  sentryproto.MessageId_NEW_BLOCK_HASHES_65,
		TransactionsMsg:    sentryproto.MessageId_TRANSACTIONS_65,
		GetBlockHeadersMsg: sentryproto.MessageId_GET_BLOCK_HEADERS_65,
		BlockHeadersMsg:    sentryproto.MessageId_BLOCK_HEADERS_65,
		GetBlockBodiesMsg:  sentryproto.MessageId_GET_BLOCK_BODIES_65,
		BlockBodiesMsg:     sentryproto.MessageId_BLOCK_BODIES_65,
		NewBlockMsg:        sentryproto.MessageId_NEW_BLOCK_65,
		GetReceiptsMsg:     sentryproto.MessageId_GET_RECEIPTS_65,
		ReceiptsMsg:        sentryproto.MessageId_RECEIPTS_65,
	},
	XDPOS3: {
		StatusMsg:          sentryproto.MessageId_STATUS_65,
		NewBlockHashesMsg:  sentryproto.MessageId_NEW_BLOCK_HASHES_65,
		TransactionsMsg:    sentryproto.MessageId_TRANSACTIONS_65,
		GetBlockHeadersMsg: sentryproto.MessageId_GET_BLOCK_HEADERS_65,
		BlockHeadersMsg:    sentryproto.MessageId_BLOCK_HEADERS_65,
		GetBlockBodiesMsg:  sentryproto.MessageId_GET_BLOCK_BODIES_65,
		BlockBodiesMsg:     sentryproto.MessageId_BLOCK_BODIES_65,
		NewBlockMsg:        sentryproto.MessageId_NEW_BLOCK_65,
		GetReceiptsMsg:     sentryproto.MessageId_GET_RECEIPTS_65,
		ReceiptsMsg:        sentryproto.MessageId_RECEIPTS_65,
	},
}

// XDCFromProto maps sentry MessageIds back to XDC protocol message types
// Uses legacy (eth/65) message IDs since XDC doesn't use request-id format
var XDCFromProto = map[uint]map[sentryproto.MessageId]uint64{
	ETH62: {
		sentryproto.MessageId_STATUS_65:            StatusMsg,
		sentryproto.MessageId_NEW_BLOCK_HASHES_65:  NewBlockHashesMsg,
		sentryproto.MessageId_TRANSACTIONS_65:      TransactionsMsg,
		sentryproto.MessageId_GET_BLOCK_HEADERS_65: GetBlockHeadersMsg,
		sentryproto.MessageId_BLOCK_HEADERS_65:     BlockHeadersMsg,
		sentryproto.MessageId_GET_BLOCK_BODIES_65:  GetBlockBodiesMsg,
		sentryproto.MessageId_BLOCK_BODIES_65:      BlockBodiesMsg,
		sentryproto.MessageId_NEW_BLOCK_65:         NewBlockMsg,
	},
	ETH63: {
		sentryproto.MessageId_STATUS_65:            StatusMsg,
		sentryproto.MessageId_NEW_BLOCK_HASHES_65:  NewBlockHashesMsg,
		sentryproto.MessageId_TRANSACTIONS_65:      TransactionsMsg,
		sentryproto.MessageId_GET_BLOCK_HEADERS_65: GetBlockHeadersMsg,
		sentryproto.MessageId_BLOCK_HEADERS_65:     BlockHeadersMsg,
		sentryproto.MessageId_GET_BLOCK_BODIES_65:  GetBlockBodiesMsg,
		sentryproto.MessageId_BLOCK_BODIES_65:      BlockBodiesMsg,
		sentryproto.MessageId_NEW_BLOCK_65:         NewBlockMsg,
		sentryproto.MessageId_GET_RECEIPTS_65:      GetReceiptsMsg,
		sentryproto.MessageId_RECEIPTS_65:          ReceiptsMsg,
	},
	XDPOS2: {
		sentryproto.MessageId_STATUS_65:            StatusMsg,
		sentryproto.MessageId_NEW_BLOCK_HASHES_65:  NewBlockHashesMsg,
		sentryproto.MessageId_TRANSACTIONS_65:      TransactionsMsg,
		sentryproto.MessageId_GET_BLOCK_HEADERS_65: GetBlockHeadersMsg,
		sentryproto.MessageId_BLOCK_HEADERS_65:     BlockHeadersMsg,
		sentryproto.MessageId_GET_BLOCK_BODIES_65:  GetBlockBodiesMsg,
		sentryproto.MessageId_BLOCK_BODIES_65:      BlockBodiesMsg,
		sentryproto.MessageId_NEW_BLOCK_65:         NewBlockMsg,
		sentryproto.MessageId_GET_RECEIPTS_65:      GetReceiptsMsg,
		sentryproto.MessageId_RECEIPTS_65:          ReceiptsMsg,
	},
	XDPOS3: {
		sentryproto.MessageId_STATUS_65:            StatusMsg,
		sentryproto.MessageId_NEW_BLOCK_HASHES_65:  NewBlockHashesMsg,
		sentryproto.MessageId_TRANSACTIONS_65:      TransactionsMsg,
		sentryproto.MessageId_GET_BLOCK_HEADERS_65: GetBlockHeadersMsg,
		sentryproto.MessageId_BLOCK_HEADERS_65:     BlockHeadersMsg,
		sentryproto.MessageId_GET_BLOCK_BODIES_65:  GetBlockBodiesMsg,
		sentryproto.MessageId_BLOCK_BODIES_65:      BlockBodiesMsg,
		sentryproto.MessageId_NEW_BLOCK_65:         NewBlockMsg,
		sentryproto.MessageId_GET_RECEIPTS_65:      GetReceiptsMsg,
		sentryproto.MessageId_RECEIPTS_65:          ReceiptsMsg,
	},
}

// StatusPacket62 is the eth/62 status message without ForkID (XDC compatible)
type StatusPacket62 struct {
	ProtocolVersion uint32
	NetworkID       uint64
	TD              *big.Int
	Head            common.Hash
	Genesis         common.Hash
	// Note: No ForkID field for XDC compatibility
}

// StatusPacket63 is the same as StatusPacket62 (eth/63 has same status format)
type StatusPacket63 = StatusPacket62

// EncodeRLP implements rlp.Encoder for StatusPacket62
func (s *StatusPacket62) EncodeRLP(w io.Writer) error {
	return rlp.Encode(w, []interface{}{
		s.ProtocolVersion,
		s.NetworkID,
		s.TD,
		s.Head,
		s.Genesis,
	})
}

// DecodeRLP implements rlp.Decoder for StatusPacket62
func (s *StatusPacket62) DecodeRLP(stream *rlp.Stream) error {
	_, err := stream.List()
	if err != nil {
		return err
	}
	if err := stream.Decode(&s.ProtocolVersion); err != nil {
		return err
	}
	if err := stream.Decode(&s.NetworkID); err != nil {
		return err
	}
	s.TD = new(big.Int)
	if err := stream.Decode(&s.TD); err != nil {
		return err
	}
	if err := stream.Decode(&s.Head); err != nil {
		return err
	}
	if err := stream.Decode(&s.Genesis); err != nil {
		return err
	}
	return stream.ListEnd()
}

func (*StatusPacket62) Name() string { return "XDCStatus" }
func (*StatusPacket62) Kind() byte   { return StatusMsg }

// IsXDCProtocol checks if a protocol version is XDC-compatible
func IsXDCProtocol(version uint) bool {
	switch version {
	case ETH62, ETH63, ETH66, ETH68, XDPOS2, XDPOS3:
		return true
	default:
		return false
	}
}

// GetXDCProtocolLength returns the message count for a given XDC protocol version
func GetXDCProtocolLength(version uint) uint64 {
	if length, ok := XDCProtocolLengths[version]; ok {
		return length
	}
	return 0
}

// XDCChainConfig holds XDC-specific chain parameters
type XDCChainConfig struct {
	ChainID       *big.Int // Chain ID (50 for mainnet, 51 for Apothem)
	NetworkID     uint64   // Network ID (same as chain ID for XDC)
	GenesisHash   common.Hash
	V2SwitchBlock uint64 // Block number to switch to V2 consensus

	// XDPoS parameters
	Period uint64 // Block period in seconds
	Epoch  uint64 // Epoch length in blocks
	Gap    uint64 // Gap blocks before epoch switch
}

// MainnetConfig returns the XDC mainnet configuration
func MainnetConfig() *XDCChainConfig {
	return &XDCChainConfig{
		ChainID:       big.NewInt(50),
		NetworkID:     50,
		GenesisHash:   common.HexToHash("0x4a9d748bd78a8d0385b67788c2435dcdb914f98a96250b68863a1f8b7642d6b1"),
		V2SwitchBlock: 80370000,
		Period:        2,
		Epoch:         900,
		Gap:           450,
	}
}

// ApothemConfig returns the XDC Apothem testnet configuration
func ApothemConfig() *XDCChainConfig {
	return &XDCChainConfig{
		ChainID:       big.NewInt(51),
		NetworkID:     51,
		GenesisHash:   common.HexToHash("0xbdea512b4f12ff1135ec92c00dc047ffb93890c2ea1aa0eefe9b013d80640075"),
		V2SwitchBlock: 56828700, // V2 switches at block 56828700 on Apothem
		Period:        2,
		Epoch:         900,
		Gap:           450,
	}
}

// GetXDCConfig returns the appropriate config based on network ID
func GetXDCConfig(networkID uint64) *XDCChainConfig {
	switch networkID {
	case 50:
		return MainnetConfig()
	case 51:
		return ApothemConfig()
	default:
		return nil
	}
}

// XDPoS2VotePacket represents a vote message in XDPoS2 consensus
type XDPoS2VotePacket struct {
	Round     uint64      // Consensus round number
	BlockHash common.Hash // Block being voted for
	Signature []byte      // BLS signature
}

func (*XDPoS2VotePacket) Name() string { return "XDPoS2Vote" }
func (*XDPoS2VotePacket) Kind() byte   { return XDPoS2VoteMsg }

// XDPoS2TimeoutPacket represents a timeout message in XDPoS2 consensus
type XDPoS2TimeoutPacket struct {
	Round     uint64 // Consensus round number
	Signature []byte // BLS signature
}

func (*XDPoS2TimeoutPacket) Name() string { return "XDPoS2Timeout" }
func (*XDPoS2TimeoutPacket) Kind() byte   { return XDPoS2TimeoutMsg }

// XDPoS2SyncInfoPacket represents sync info in XDPoS2 consensus
type XDPoS2SyncInfoPacket struct {
	HighestQC     []byte // Highest quorum certificate
	HighestTC     []byte // Highest timeout certificate
	LatestBlockNo uint64 // Latest block number
}

func (*XDPoS2SyncInfoPacket) Name() string { return "XDPoS2SyncInfo" }
func (*XDPoS2SyncInfoPacket) Kind() byte   { return XDPoS2SyncInfoMsg }
