package eth

import (
	"fmt"
	"math/big"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/rlp"
	"github.com/stretchr/testify/require"
)

// TestStatusDataRLPCompatibility tests whether the FIXED statusData maintains RLP compatibility.
func TestStatusDataRLPCompatibility(t *testing.T) {
	// Create a legacy statusData (5 fields) - what old clients send
	type legacyStatusData struct {
		ProtocolVersion uint32
		NetworkId       uint64
		TD              *big.Int
		CurrentBlock    common.Hash
		GenesisBlock    common.Hash
	}

	legacy := legacyStatusData{
		ProtocolVersion: 101,
		NetworkId:       20250,
		TD:              big.NewInt(1000),
		CurrentBlock:    common.HexToHash("0xabc123"),
		GenesisBlock:    common.HexToHash("0xdef456"),
	}

	// Encode legacy
	legacyEncoded, err := rlp.EncodeToBytes(&legacy)
	require.NoError(t, err)

	// Create new statusData (5 fields only - Capabilities removed for compatibility)
	newStatus := statusData{
		ProtocolVersion: 101,
		NetworkId:       20250,
		TD:              big.NewInt(1000),
		CurrentBlock:    common.HexToHash("0xabc123"),
		GenesisBlock:    common.HexToHash("0xdef456"),
	}

	// Encode new
	newEncoded, err := rlp.EncodeToBytes(&newStatus)
	require.NoError(t, err)

	// Print encoded lengths
	t.Logf("Legacy statusData RLP length: %d bytes", len(legacyEncoded))
	t.Logf("New statusData RLP length: %d bytes", len(newEncoded))
	t.Logf("Legacy RLP: %x", legacyEncoded)
	t.Logf("New RLP: %x", newEncoded)

	// TEST 1: Can old client decode new client's 5-field statusData?
	t.Run("OldDecodesNew", func(t *testing.T) {
		var decodedLegacy legacyStatusData
		err := rlp.DecodeBytes(newEncoded, &decodedLegacy)
		require.NoError(t, err, "Old client should decode new 5-field statusData")

		t.Logf("Old client decoding NEW statusData: SUCCESS")
		t.Logf("  ProtocolVersion: %d", decodedLegacy.ProtocolVersion)
		t.Logf("  NetworkId: %d", decodedLegacy.NetworkId)
		t.Logf("  TD: %v", decodedLegacy.TD)
		t.Logf("  CurrentBlock: %x", decodedLegacy.CurrentBlock)
		t.Logf("  GenesisBlock: %x", decodedLegacy.GenesisBlock)

		// Verify fields match
		require.Equal(t, uint32(101), decodedLegacy.ProtocolVersion)
		require.Equal(t, uint64(20250), decodedLegacy.NetworkId)
		require.Equal(t, big.NewInt(1000), decodedLegacy.TD)
		require.Equal(t, common.HexToHash("0xabc123"), decodedLegacy.CurrentBlock)
		require.Equal(t, common.HexToHash("0xdef456"), decodedLegacy.GenesisBlock)
	})

	// TEST 2: Can new client decode old client's 5-field statusData?
	t.Run("NewDecodesOld", func(t *testing.T) {
		var decodedNew statusData
		err := rlp.DecodeBytes(legacyEncoded, &decodedNew)
		require.NoError(t, err, "New client should decode old 5-field statusData")

		t.Logf("New client decoding OLD statusData: SUCCESS")
		t.Logf("  ProtocolVersion: %d", decodedNew.ProtocolVersion)
		t.Logf("  NetworkId: %d", decodedNew.NetworkId)
		t.Logf("  TD: %v", decodedNew.TD)
		t.Logf("  CurrentBlock: %x", decodedNew.CurrentBlock)
		t.Logf("  GenesisBlock: %x", decodedNew.GenesisBlock)

		// Verify fields match
		require.Equal(t, uint32(101), decodedNew.ProtocolVersion)
		require.Equal(t, uint64(20250), decodedNew.NetworkId)
		require.Equal(t, big.NewInt(1000), decodedNew.TD)
		require.Equal(t, common.HexToHash("0xabc123"), decodedNew.CurrentBlock)
		require.Equal(t, common.HexToHash("0xdef456"), decodedNew.GenesisBlock)
	})

	// TEST 3: RLP list length comparison
	t.Run("ListLengthComparison", func(t *testing.T) {
		// Decode both as raw RLP to inspect list structure
		var legacyRaw, newRaw rlp.RawValue
		require.NoError(t, rlp.DecodeBytes(legacyEncoded, &legacyRaw))
		require.NoError(t, rlp.DecodeBytes(newEncoded, &newRaw))

		t.Logf("Legacy raw RLP: %x", legacyRaw)
		t.Logf("New raw RLP: %x", newRaw)

		// Count list elements
		legacyElems, err := countRLPListElements(legacyRaw)
		require.NoError(t, err)
		newElems, err := countRLPListElements(newRaw)
		require.NoError(t, err)

		t.Logf("Legacy statusData has %d RLP list elements", legacyElems)
		t.Logf("New statusData has %d RLP list elements", newElems)

		require.Equal(t, legacyElems, newElems, "RLP list element count must match")
		t.Logf("✓ RLP list element count matches: %d", legacyElems)
	})

	// TEST 4: Byte-for-byte encoding comparison
	t.Run("ByteIdentical", func(t *testing.T) {
		require.Equal(t, legacyEncoded, newEncoded, "Encoded statusData must be byte-identical")
		t.Logf("✓ Legacy and new statusData encode to identical bytes")
	})
}

// countRLPListElements counts the number of elements in an RLP list.
func countRLPListElements(raw rlp.RawValue) (int, error) {
	if len(raw) == 0 {
		return 0, fmt.Errorf("empty RLP data")
	}

	// Check if it's a list (0xc0-0xff)
	if raw[0] < 0xc0 {
		return 0, fmt.Errorf("not a list, first byte: 0x%x", raw[0])
	}

	// Parse list header
	var listLen int
	var headerLen int

	if raw[0] <= 0xf7 {
		// Short list
		listLen = int(raw[0] - 0xc0)
		headerLen = 1
	} else {
		// Long list
		lenOfLen := int(raw[0] - 0xf7)
		if len(raw) < 1+lenOfLen {
			return 0, fmt.Errorf("truncated RLP list header")
		}
		for i := 0; i < lenOfLen; i++ {
			listLen = listLen<<8 | int(raw[1+i])
		}
		headerLen = 1 + lenOfLen
	}

	// Count elements by iterating through content
	content := raw[headerLen : headerLen+listLen]
	count := 0
	for len(content) > 0 {
		if len(content) == 0 {
			break
		}

		firstByte := content[0]
		var elemSize int

		if firstByte < 0x80 {
			// Single byte
			elemSize = 1
		} else if firstByte < 0xb8 {
			// Short string
			elemSize = int(firstByte - 0x80) + 1
		} else if firstByte < 0xc0 {
			// Long string
			lenOfLen := int(firstByte - 0xb7)
			elemSize = 1 + lenOfLen
			for i := 0; i < lenOfLen && i+1 < len(content); i++ {
				elemSize += int(content[1+i]) << (8 * (lenOfLen - 1 - i))
			}
		} else if firstByte < 0xf8 {
			// Short list
			listLen := int(firstByte - 0xc0)
			elemSize = 1 + listLen
		} else {
			// Long list
			lenOfLen := int(firstByte - 0xf7)
			elemSize = 1 + lenOfLen
			for i := 0; i < lenOfLen && i+1 < len(content); i++ {
				elemSize += int(content[1+i]) << (8 * (lenOfLen - 1 - i))
			}
		}

		if elemSize > len(content) {
			return 0, fmt.Errorf("element %d size %d exceeds remaining %d", count, elemSize, len(content))
		}

		content = content[elemSize:]
		count++
	}

	return count, nil
}

// TestStatusDataWireCompatibility verifies wire compatibility after the fix.
func TestStatusDataWireCompatibility(t *testing.T) {
	t.Run("NewToOld", func(t *testing.T) {
		// Simulate NEW client sending 5-field statusData to OLD client expecting 5-field
		newStatus := statusData{
			ProtocolVersion: 101,
			NetworkId:       20250,
			TD:              big.NewInt(1000),
			CurrentBlock:    common.HexToHash("0xabc123"),
			GenesisBlock:    common.HexToHash("0xdef456"),
		}

		encoded, err := rlp.EncodeToBytes(&newStatus)
		require.NoError(t, err)

		// OLD client tries to decode as 5-field struct
		type oldStatusData struct {
			ProtocolVersion uint32
			NetworkId       uint64
			TD              *big.Int
			CurrentBlock    common.Hash
			GenesisBlock    common.Hash
		}

		var oldDecoded oldStatusData
		err = rlp.DecodeBytes(encoded, &oldDecoded)
		require.NoError(t, err, "New→Old handshake should succeed")

		t.Logf("✓ New→Old handshake SUCCEEDS")
		t.Logf("  Old client sees: ProtocolVersion=%d, NetworkId=%d",
			oldDecoded.ProtocolVersion, oldDecoded.NetworkId)
	})

	t.Run("OldToNew", func(t *testing.T) {
		// Simulate OLD client sending 5-field statusData to NEW client expecting 5-field
		type oldStatusData struct {
			ProtocolVersion uint32
			NetworkId       uint64
			TD              *big.Int
			CurrentBlock    common.Hash
			GenesisBlock    common.Hash
		}

		oldStatus := oldStatusData{
			ProtocolVersion: 101,
			NetworkId:       20250,
			TD:              big.NewInt(1000),
			CurrentBlock:    common.HexToHash("0xabc123"),
			GenesisBlock:    common.HexToHash("0xdef456"),
		}

		encoded, err := rlp.EncodeToBytes(&oldStatus)
		require.NoError(t, err)

		// NEW client tries to decode as 5-field struct
		var newDecoded statusData
		err = rlp.DecodeBytes(encoded, &newDecoded)
		require.NoError(t, err, "Old→New handshake should succeed")

		t.Logf("✓ Old→New handshake SUCCEEDS")
		t.Logf("  New client sees: ProtocolVersion=%d, NetworkId=%d",
			newDecoded.ProtocolVersion, newDecoded.NetworkId)
	})
}

// TestProtocolVersionCapability tests that FOCIL capability is determined by protocol version.
func TestProtocolVersionCapability(t *testing.T) {
	t.Run("xdpos3_implies_focil", func(t *testing.T) {
		p := &peer{version: xdpos3}
		p.SetCapabilities(CapabilityFOCIL)
		require.True(t, p.SupportsFOCIL())
	})

	t.Run("xdpos2_no_focil", func(t *testing.T) {
		p := &peer{version: xdpos2}
		// xdpos2 peers don't get FOCIL capability
		require.False(t, p.SupportsFOCIL())
	})

	t.Run("protocol_versions_defined", func(t *testing.T) {
		require.Equal(t, uint(xdpos3), ProtocolVersions[0])
		require.Equal(t, uint(xdpos2), ProtocolVersions[1])
		require.Equal(t, uint(eth63), ProtocolVersions[2])
		require.Equal(t, uint(eth62), ProtocolVersions[3])
	})

	t.Run("protocol_lengths_defined", func(t *testing.T) {
		require.Equal(t, uint64(229), ProtocolLengths[0]) // xdpos3
		require.Equal(t, uint64(227), ProtocolLengths[1]) // xdpos2
		require.Equal(t, uint64(17), ProtocolLengths[2])  // eth63
		require.Equal(t, uint64(8), ProtocolLengths[3])   // eth62
	})
}

// TestFOCILMessageCodeRange verifies that FOCIL message codes are within xdpos3 range.
func TestFOCILMessageCodeRange(t *testing.T) {
	// xdpos3 has Length=229, so valid codes are 0x00-0xe4 (0-228)
	require.Less(t, uint64(InclusionListMsg), ProtocolLengths[0])
	require.Less(t, uint64(VoteWithILMsg), ProtocolLengths[0])

	// xdpos2 has Length=227, so 0xe3/0xe4 are out of range
	require.GreaterOrEqual(t, uint64(InclusionListMsg), ProtocolLengths[1])
	require.GreaterOrEqual(t, uint64(VoteWithILMsg), ProtocolLengths[1])
}
