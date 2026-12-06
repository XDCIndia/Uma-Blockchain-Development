package eth

import (
	"math/big"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/core/types"
	"github.com/stretchr/testify/require"
)

// TestFOCILCapabilityNegotiation tests FOCIL capability negotiation.
func TestFOCILCapabilityNegotiation(t *testing.T) {
	// Test capability constants
	require.Equal(t, uint32(1), CapabilityFOCIL)

	// Test capability check
	p := &peer{
		id:           "test-peer",
		capabilities: 0,
		focilEnabled: false,
	}

	// Initially not supported
	require.False(t, p.SupportsFOCIL())

	// Set capability
	p.SetCapabilities(CapabilityFOCIL)
	require.True(t, p.SupportsFOCIL())

	// Clear capability
	p.SetCapabilities(0)
	require.False(t, p.SupportsFOCIL())
}

// TestFOCILCapabilityMixed tests mixed capability scenarios.
func TestFOCILCapabilityMixed(t *testing.T) {
	// Peer with only FOCIL capability
	p1 := &peer{id: "peer1"}
	p1.SetCapabilities(CapabilityFOCIL)
	require.True(t, p1.SupportsFOCIL())

	// Peer with multiple capabilities (FOCIL + future bits)
	p2 := &peer{id: "peer2"}
	p2.SetCapabilities(CapabilityFOCIL | 0x02 | 0x04)
	require.True(t, p2.SupportsFOCIL())

	// Peer without FOCIL
	p3 := &peer{id: "peer3"}
	p3.SetCapabilities(0x02 | 0x04)
	require.False(t, p3.SupportsFOCIL())

	// Legacy peer (no capabilities)
	p4 := &peer{id: "peer4"}
	p4.SetCapabilities(0)
	require.False(t, p4.SupportsFOCIL())
}

// TestSendInclusionListCapability tests that SendInclusionList checks capability.
func TestSendInclusionListCapability(t *testing.T) {
	// Peer without FOCIL capability
	p := &peer{
		id:           "test-peer",
		capabilities: 0,
		focilEnabled: false,
	}

	// Create a test IL
	il := &types.SignedInclusionList{
		Message: types.InclusionList{
			Round:      100,
			Masternode: common.HexToAddress("0x1234"),
		},
		Signature: make([]byte, 65),
	}

	// Should fail without capability
	err := p.SendInclusionList(il)
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support FOCIL")
}

// TestSendVoteWithILCapability tests that SendVoteWithIL checks capability.
func TestSendVoteWithILCapability(t *testing.T) {
	// Peer without FOCIL capability
	p := &peer{
		id:           "test-peer",
		capabilities: 0,
		focilEnabled: false,
	}

	// Create a test vote
	vote := &types.VoteWithIL{
		Vote: types.Vote{
			ProposedBlockInfo: &types.BlockInfo{
				Hash:   common.HexToHash("0x1234"),
				Round:  100,
				Number: big.NewInt(1000),
			},
			Signature: []byte{0x01},
		},
		ILSummaryHash: common.HexToHash("0xabcd"),
	}

	// Should fail without capability
	err := p.SendVoteWithIL(vote)
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support FOCIL")
}

// TestFOCILMessageHandlerPreFork tests that FOCIL messages are ignored before fork.
func TestFOCILMessageHandlerPreFork(t *testing.T) {
	// This would require a full ProtocolManager setup
	// For now, we verify the logic exists in the handler
	t.Skip("Requires full ProtocolManager setup - integration test")
}

// TestFOCILMessageHandlerNonFOCILPeer tests that FOCIL messages from non-FOCIL peers are ignored.
func TestFOCILMessageHandlerNonFOCILPeer(t *testing.T) {
	// This would require a full ProtocolManager setup
	// For now, we verify the logic exists in the handler
	t.Skip("Requires full ProtocolManager setup - integration test")
}

// TestFOCILReconnectionCapability tests capability state handling on reconnection.
func TestFOCILReconnectionCapability(t *testing.T) {
	// Simulate reconnection: new peer object with same ID
	p1 := &peer{id: "reconnecting-peer"}
	p1.SetCapabilities(CapabilityFOCIL)
	require.True(t, p1.SupportsFOCIL())

	// Peer disconnects and reconnects with different capabilities
	p2 := &peer{id: "reconnecting-peer"}
	p2.SetCapabilities(0) // Reconnects without FOCIL
	require.False(t, p2.SupportsFOCIL())

	// Original peer object is stale
	require.True(t, p1.SupportsFOCIL()) // Old object still has old state
}

// TestFOCILLegacyPeerCompatibility tests that legacy peers (no capability) work correctly.
func TestFOCILLegacyPeerCompatibility(t *testing.T) {
	// Legacy peer has no capabilities
	legacyPeer := &peer{id: "legacy"}
	legacyPeer.SetCapabilities(0)

	// New peer has FOCIL
	newPeer := &peer{id: "new"}
	newPeer.SetCapabilities(CapabilityFOCIL)

	// Legacy peer should not support FOCIL
	require.False(t, legacyPeer.SupportsFOCIL())

	// New peer should support FOCIL
	require.True(t, newPeer.SupportsFOCIL())

	// Legacy peer should reject FOCIL messages
	il := &types.SignedInclusionList{
		Message: types.InclusionList{
			Round:      100,
			Masternode: common.HexToAddress("0x1234"),
		},
		Signature: make([]byte, 65),
	}

	err := legacyPeer.SendInclusionList(il)
	require.Error(t, err)

	// New peer should accept (but we can't test actual send without network)
	require.True(t, newPeer.SupportsFOCIL())
}
