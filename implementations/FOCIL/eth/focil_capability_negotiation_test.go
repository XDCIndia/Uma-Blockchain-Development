package eth

import (
	"testing"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/stretchr/testify/require"
)

// TestHandshakeCapabilityNegotiation tests the fork-aware capability negotiation
// in the Handshake function. Since we can't do a full network handshake in a unit
// test, we test the capability intersection logic directly.
func TestHandshakeCapabilityNegotiation(t *testing.T) {
	tests := []struct {
		name            string
		protocolVersion int
		ourCapabilities uint32
		expectedCaps    uint32
	}{
		{
			name:            "legacy peer (xdpos2) before activation",
			protocolVersion: xdpos2,
			ourCapabilities: 0,
			expectedCaps:    0,
		},
		{
			name:            "legacy peer (xdpos2) after activation",
			protocolVersion: xdpos2,
			ourCapabilities: CapabilityFOCIL,
			expectedCaps:    0, // Remote doesn't support xdpos3, so no FOCIL
		},
		{
			name:            "modern peer (xdpos3) before activation",
			protocolVersion: xdpos3,
			ourCapabilities: 0,
			expectedCaps:    0, // Local not past fork, so no FOCIL
		},
		{
			name:            "modern peer (xdpos3) after activation",
			protocolVersion: xdpos3,
			ourCapabilities: CapabilityFOCIL,
			expectedCaps:    CapabilityFOCIL, // Both support FOCIL
		},
		{
			name:            "modern peer (xdpos3) with no local caps",
			protocolVersion: xdpos3,
			ourCapabilities: 0,
			expectedCaps:    0,
		},
		{
			name:            "modern peer (xdpos3) with extra local caps",
			protocolVersion: xdpos3,
			ourCapabilities: CapabilityFOCIL | 0x02 | 0x04,
			expectedCaps:    CapabilityFOCIL, // Only intersect with remote's FOCIL
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Simulate the capability negotiation logic from Handshake
			var remoteCapabilities uint32
			if tt.protocolVersion == xdpos3 {
				remoteCapabilities |= CapabilityFOCIL
			}
			effectiveCaps := tt.ourCapabilities & remoteCapabilities

			require.Equal(t, tt.expectedCaps, effectiveCaps,
				"ourCapabilities=%b remoteCapabilities=%b effective=%b",
				tt.ourCapabilities, remoteCapabilities, effectiveCaps)

			// Verify FOCIL support based on effective capabilities
			p := &peer{id: "test", version: tt.protocolVersion}
			p.SetCapabilities(effectiveCaps)
			require.Equal(t, tt.expectedCaps&CapabilityFOCIL != 0, p.SupportsFOCIL())
		})
	}
}

// TestHandshakeCapabilityNegotiationEdgeCases tests edge cases in capability negotiation.
func TestHandshakeCapabilityNegotiationEdgeCases(t *testing.T) {
	// Case: Both sides have FOCIL but also have other incompatible caps
	var remoteCaps uint32 = CapabilityFOCIL
	var ourCaps uint32 = CapabilityFOCIL | 0x80 // Extra unknown cap
	effective := ourCaps & remoteCaps
	require.Equal(t, CapabilityFOCIL, effective)

	// Case: Neither side has FOCIL
	remoteCaps = 0
	ourCaps = 0
	effective = ourCaps & remoteCaps
	require.Equal(t, uint32(0), effective)

	// Case: Remote has extra caps we don't know about
	remoteCaps = CapabilityFOCIL | 0x40
	ourCaps = CapabilityFOCIL
	effective = ourCaps & remoteCaps
	require.Equal(t, CapabilityFOCIL, effective)
}

// TestPeerCapabilityStateIsolation tests that capability state is per-peer.
func TestPeerCapabilityStateIsolation(t *testing.T) {
	p1 := &peer{id: "peer1", version: xdpos3}
	p1.SetCapabilities(CapabilityFOCIL)

	p2 := &peer{id: "peer2", version: xdpos3}
	p2.SetCapabilities(0)

	// p1 and p2 should have independent capability state
	require.True(t, p1.SupportsFOCIL())
	require.False(t, p2.SupportsFOCIL())

	// Changing p2 should not affect p1
	p2.SetCapabilities(CapabilityFOCIL)
	require.True(t, p2.SupportsFOCIL())
	require.True(t, p1.SupportsFOCIL())

	// Clearing p1 should not affect p2
	p1.SetCapabilities(0)
	require.False(t, p1.SupportsFOCIL())
	require.True(t, p2.SupportsFOCIL())
}

// TestFOCILCapabilityWithKnownSets tests that known sets are properly initialized.
func TestFOCILCapabilityWithKnownSets(t *testing.T) {
	// Construct peer directly to avoid p2p.Peer dependency
	p := &peer{
		id:                  "test-peer",
		version:             xdpos3,
		knownInclusionLists: mapset.NewSet[common.Hash](),
		knownVoteWithILs:    mapset.NewSet[common.Hash](),
	}

	// Verify they start empty
	require.Equal(t, 0, p.knownInclusionLists.Cardinality())
	require.Equal(t, 0, p.knownVoteWithILs.Cardinality())

	// Mark some hashes
	hash1 := common.HexToHash("0x1234")
	hash2 := common.HexToHash("0x5678")

	p.MarkInclusionList(hash1)
	p.MarkVoteWithIL(hash2)

	require.Equal(t, 1, p.knownInclusionLists.Cardinality())
	require.Equal(t, 1, p.knownVoteWithILs.Cardinality())
	require.True(t, p.knownInclusionLists.Contains(hash1))
	require.True(t, p.knownVoteWithILs.Contains(hash2))
}

// TestPeerSetPeersWithoutIL tests the PeersWithoutInclusionList and PeersWithoutVoteWithIL helpers.
func TestPeerSetPeersWithoutIL(t *testing.T) {
	ps := newPeerSet()

	// Create peers with different known sets (constructed directly to avoid p2p dependency)
	p1 := &peer{
		id:                  "peer1",
		version:             xdpos3,
		knownInclusionLists: mapset.NewSet[common.Hash](),
		knownVoteWithILs:    mapset.NewSet[common.Hash](),
	}
	p2 := &peer{
		id:                  "peer2",
		version:             xdpos3,
		knownInclusionLists: mapset.NewSet[common.Hash](),
		knownVoteWithILs:    mapset.NewSet[common.Hash](),
	}
	p3 := &peer{
		id:                  "peer3",
		version:             xdpos3,
		knownInclusionLists: mapset.NewSet[common.Hash](),
		knownVoteWithILs:    mapset.NewSet[common.Hash](),
	}

	hash1 := common.HexToHash("0xaaaa")
	hash2 := common.HexToHash("0xbbbb")

	// p1 knows hash1, p2 knows hash2, p3 knows nothing
	p1.MarkInclusionList(hash1)
	p2.MarkVoteWithIL(hash2)

	ps.Register(p1)
	ps.Register(p2)
	ps.Register(p3)

	// Peers without hash1 should be p2 and p3
	withoutHash1 := ps.PeersWithoutInclusionList(hash1)
	require.Len(t, withoutHash1, 2)
	ids := make([]string, len(withoutHash1))
	for i, p := range withoutHash1 {
		ids[i] = p.id
	}
	require.Contains(t, ids, p2.id)
	require.Contains(t, ids, p3.id)

	// Peers without hash2 (VoteWithIL) should be p1 and p3
	withoutHash2 := ps.PeersWithoutVoteWithIL(hash2)
	require.Len(t, withoutHash2, 2)
	ids = make([]string, len(withoutHash2))
	for i, p := range withoutHash2 {
		ids[i] = p.id
	}
	require.Contains(t, ids, p1.id)
	require.Contains(t, ids, p3.id)
}
