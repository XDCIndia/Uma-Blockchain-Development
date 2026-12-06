package types

import (
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
)

// TestILSummaryHashV2_Basic verifies basic V2 hash computation.
func TestILSummaryHashV2_Basic(t *testing.T) {
	il1 := &SignedInclusionList{
		Message: InclusionList{
			Round:      100,
			Masternode: common.HexToAddress("0xaaaa111111111111111111111111111111111111"),
			ParentHash: common.HexToHash("0xbbbb222222222222222222222222222222222222222222222222222222222222"),
		},
		Signature: []byte{0x01},
	}
	il2 := &SignedInclusionList{
		Message: InclusionList{
			Round:      100,
			Masternode: common.HexToAddress("0xcccc333333333333333333333333333333333333"),
			ParentHash: common.HexToHash("0xdddd444444444444444444444444444444444444444444444444444444444444"),
		},
		Signature: []byte{0x02},
	}

	parentHash := common.HexToHash("0xeeee555555555555555555555555555555555555555555555555555555555555")
	hash1 := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il1, il2})
	hash2 := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il1, il2})

	if hash1 != hash2 {
		t.Errorf("ILSummaryHashV2 not deterministic: %x vs %x", hash1, hash2)
	}

	// Order independent
	hash3 := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il2, il1})
	if hash1 != hash3 {
		t.Errorf("ILSummaryHashV2 not order-independent: %x vs %x", hash1, hash3)
	}
}

// TestILSummaryHashV2_SignerAuthentication verifies that signer identity is committed.
func TestILSummaryHashV2_SignerAuthentication(t *testing.T) {
	// Same content, different signers should produce different hashes
	content := InclusionList{
		Round:      100,
		Masternode: common.HexToAddress("0xaaaa111111111111111111111111111111111111"),
		ParentHash: common.HexToHash("0xbbbb222222222222222222222222222222222222222222222222222222222222"),
	}

	il1 := &SignedInclusionList{Message: content, Signature: []byte{0x01}}

	// Same content but different masternode field
	content2 := content
	content2.Masternode = common.HexToAddress("0xcccc333333333333333333333333333333333333")
	il2 := &SignedInclusionList{Message: content2, Signature: []byte{0x01}}

	parentHash := common.HexToHash("0xeeee555555555555555555555555555555555555555555555555555555555555")

	hash1 := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il1})
	hash2 := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il2})

	if hash1 == hash2 {
		t.Errorf("ILSummaryHashV2 should commit to signer identity: same content from different signers produced same hash")
	}
}

// TestILSummaryHashV2_EquivocationExclusion verifies that equivocators are excluded.
func TestILSummaryHashV2_EquivocationExclusion(t *testing.T) {
	signer := common.HexToAddress("0xaaaa111111111111111111111111111111111111")

	// Same signer, same content (duplicate)
	il1 := &SignedInclusionList{
		Message: InclusionList{
			Round:      100,
			Masternode: signer,
			ParentHash: common.HexToHash("0xbbbb222222222222222222222222222222222222222222222222222222222222"),
		},
		Signature: []byte{0x01},
	}

	// Same signer, different content (equivocation)
	il2 := &SignedInclusionList{
		Message: InclusionList{
			Round:      100,
			Masternode: signer,
			ParentHash: common.HexToHash("0xcccc333333333333333333333333333333333333333333333333333333333333"), // Different
		},
		Signature: []byte{0x02},
	}

	parentHash := common.HexToHash("0xeeee555555555555555555555555555555555555555555555555555555555555")

	// Single non-equivocating IL
	hashSingle := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il1})

	// With equivocation, signer should be excluded
	hashWithEquiv := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il1, il2})

	// With equivocation, the only IL is excluded, so hash should be zero
	if hashWithEquiv != (common.Hash{}) {
		t.Errorf("ILSummaryHashV2 with only equivocator should return zero hash, got %x", hashWithEquiv)
	}

	_ = hashSingle // Used for comparison in real scenarios
}

// TestILSummaryHashV2_DuplicateHandling verifies duplicates are handled correctly.
func TestILSummaryHashV2_DuplicateHandling(t *testing.T) {
	il := &SignedInclusionList{
		Message: InclusionList{
			Round:      100,
			Masternode: common.HexToAddress("0xaaaa111111111111111111111111111111111111"),
			ParentHash: common.HexToHash("0xbbbb222222222222222222222222222222222222222222222222222222222222"),
		},
		Signature: []byte{0x01},
	}

	parentHash := common.HexToHash("0xeeee555555555555555555555555555555555555555555555555555555555555")

	hashSingle := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il})
	hashDuplicate := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il, il})

	if hashSingle != hashDuplicate {
		t.Errorf("ILSummaryHashV2 should deduplicate identical ILs: %x vs %x", hashSingle, hashDuplicate)
	}
}

// TestILSummaryHashV2_RoundBinding verifies round number is committed.
func TestILSummaryHashV2_RoundBinding(t *testing.T) {
	il := &SignedInclusionList{
		Message: InclusionList{
			Round:      100,
			Masternode: common.HexToAddress("0xaaaa111111111111111111111111111111111111"),
			ParentHash: common.HexToHash("0xbbbb222222222222222222222222222222222222222222222222222222222222"),
		},
		Signature: []byte{0x01},
	}

	parentHash := common.HexToHash("0xeeee555555555555555555555555555555555555555555555555555555555555")

	hash100 := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il})
	hash101 := ILSummaryHashV2(101, parentHash, []*SignedInclusionList{il})

	if hash100 == hash101 {
		t.Errorf("ILSummaryHashV2 should commit to round number: same IL at different rounds produced same hash")
	}
}

// TestILSummaryHashV2_ParentHashBinding verifies parent hash is committed.
func TestILSummaryHashV2_ParentHashBinding(t *testing.T) {
	il := &SignedInclusionList{
		Message: InclusionList{
			Round:      100,
			Masternode: common.HexToAddress("0xaaaa111111111111111111111111111111111111"),
			ParentHash: common.HexToHash("0xbbbb222222222222222222222222222222222222222222222222222222222222"),
		},
		Signature: []byte{0x01},
	}

	parentHash1 := common.HexToHash("0xeeee555555555555555555555555555555555555555555555555555555555555")
	parentHash2 := common.HexToHash("0xffff666666666666666666666666666666666666666666666666666666666666")

	hash1 := ILSummaryHashV2(100, parentHash1, []*SignedInclusionList{il})
	hash2 := ILSummaryHashV2(100, parentHash2, []*SignedInclusionList{il})

	if hash1 == hash2 {
		t.Errorf("ILSummaryHashV2 should commit to parent hash: same IL with different parents produced same hash")
	}
}

// TestILSummaryHashV2_EmptySet verifies empty set returns zero hash.
func TestILSummaryHashV2_EmptySet(t *testing.T) {
	parentHash := common.HexToHash("0xeeee555555555555555555555555555555555555555555555555555555555555")

	hash := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{})
	if hash != (common.Hash{}) {
		t.Errorf("expected zero hash for empty set, got %x", hash)
	}

	hashNil := ILSummaryHashV2(100, parentHash, nil)
	if hashNil != (common.Hash{}) {
		t.Errorf("expected zero hash for nil set, got %x", hashNil)
	}
}

// TestILSummaryHashV2_MultipleEquivocators verifies multiple equivocators are all excluded.
func TestILSummaryHashV2_MultipleEquivocators(t *testing.T) {
	signer1 := common.HexToAddress("0xaaaa111111111111111111111111111111111111")
	signer2 := common.HexToAddress("0xbbbb222222222222222222222222222222222222")
	signer3 := common.HexToAddress("0xcccc333333333333333333333333333333333333")

	// signer1 equivocates
	il1a := &SignedInclusionList{Message: InclusionList{Round: 100, Masternode: signer1, ParentHash: common.HexToHash("0x1111")}, Signature: []byte{0x01}}
	il1b := &SignedInclusionList{Message: InclusionList{Round: 100, Masternode: signer1, ParentHash: common.HexToHash("0x2222")}, Signature: []byte{0x02}}

	// signer2 equivocates
	il2a := &SignedInclusionList{Message: InclusionList{Round: 100, Masternode: signer2, ParentHash: common.HexToHash("0x3333")}, Signature: []byte{0x03}}
	il2b := &SignedInclusionList{Message: InclusionList{Round: 100, Masternode: signer2, ParentHash: common.HexToHash("0x4444")}, Signature: []byte{0x04}}

	// signer3 is honest
	il3 := &SignedInclusionList{Message: InclusionList{Round: 100, Masternode: signer3, ParentHash: common.HexToHash("0x5555")}, Signature: []byte{0x05}}

	parentHash := common.HexToHash("0xeeee666666666666666666666666666666666666666666666666666666666666")

	// Only signer3 should be included
	hash := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il1a, il1b, il2a, il2b, il3})

	// Compute expected: only signer3
	expected := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il3})

	if hash != expected {
		t.Errorf("ILSummaryHashV2 should exclude all equivocators: got %x, expected %x", hash, expected)
	}
}
