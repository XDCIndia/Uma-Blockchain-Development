package eth

import (
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	mapset "github.com/deckarep/golang-set/v2"
)

func TestPeersWithoutVoteWithIL_FiltersNonFOCIL(t *testing.T) {
	// Create peer set
	ps := newPeerSet()

	// Create FOCIL-enabled peer
	focilPeer := &peer{
		id:               "focil-peer",
		knownVoteWithILs: mapset.NewSet[common.Hash](),
		focilEnabled:     true,
	}
	ps.peers["focil-peer"] = focilPeer

	// Create non-FOCIL peer
	nonFocilPeer := &peer{
		id:               "non-focil-peer",
		knownVoteWithILs: mapset.NewSet[common.Hash](),
		focilEnabled:     false,
	}
	ps.peers["non-focil-peer"] = nonFocilPeer

	// Test: hash not known by any peer
	hash := common.HexToHash("0x1234")
	peers := ps.PeersWithoutVoteWithIL(hash)

	// Should only return FOCIL-enabled peer
	if len(peers) != 1 {
		t.Errorf("Expected 1 peer, got %d", len(peers))
	}
	if peers[0].id != "focil-peer" {
		t.Errorf("Expected focil-peer, got %s", peers[0].id)
	}
}

func TestPeersWithoutVoteWithIL_FiltersKnownHash(t *testing.T) {
	// Create peer set
	ps := newPeerSet()

	// Create FOCIL-enabled peer that already knows the hash
	hash := common.HexToHash("0x1234")
	focilPeer := &peer{
		id:               "focil-peer",
		knownVoteWithILs: mapset.NewSet[common.Hash](),
		focilEnabled:     true,
	}
	focilPeer.knownVoteWithILs.Add(hash)
	ps.peers["focil-peer"] = focilPeer

	// Test: hash already known by peer
	peers := ps.PeersWithoutVoteWithIL(hash)

	// Should return no peers
	if len(peers) != 0 {
		t.Errorf("Expected 0 peers, got %d", len(peers))
	}
}

func TestPeersWithoutVoteWithIL_MixedPeers(t *testing.T) {
	// Create peer set
	ps := newPeerSet()

	// Create various peers
	hash := common.HexToHash("0x1234")

	// FOCIL peer that doesn't know hash (should be returned)
	focilPeer1 := &peer{
		id:               "focil-peer-1",
		knownVoteWithILs: mapset.NewSet[common.Hash](),
		focilEnabled:     true,
	}
	ps.peers["focil-peer-1"] = focilPeer1

	// FOCIL peer that knows hash (should NOT be returned)
	focilPeer2 := &peer{
		id:               "focil-peer-2",
		knownVoteWithILs: mapset.NewSet[common.Hash](),
		focilEnabled:     true,
	}
	focilPeer2.knownVoteWithILs.Add(hash)
	ps.peers["focil-peer-2"] = focilPeer2

	// Non-FOCIL peer that doesn't know hash (should NOT be returned)
	nonFocilPeer := &peer{
		id:               "non-focil-peer",
		knownVoteWithILs: mapset.NewSet[common.Hash](),
		focilEnabled:     false,
	}
	ps.peers["non-focil-peer"] = nonFocilPeer

	// Test
	peers := ps.PeersWithoutVoteWithIL(hash)

	// Should only return focil-peer-1
	if len(peers) != 1 {
		t.Errorf("Expected 1 peer, got %d", len(peers))
	}
	if peers[0].id != "focil-peer-1" {
		t.Errorf("Expected focil-peer-1, got %s", peers[0].id)
	}
}
