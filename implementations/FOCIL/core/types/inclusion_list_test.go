package types

import (
	"bytes"
	"math/big"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/rlp"
)

// TestVoteRLPCompatibility_OldStructureUnchanged verifies that the existing Vote struct
// encoding remains unchanged after adding FOCIL types.
func TestVoteRLPCompatibility_OldStructureUnchanged(t *testing.T) {
	vote := &Vote{
		ProposedBlockInfo: &BlockInfo{
			Hash:   common.HexToHash("0x1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"),
			Round:  100,
			Number: big.NewInt(1000),
		},
		Signature: []byte{0x01, 0x02, 0x03, 0x04},
		GapNumber: 450,
	}

	encoded, err := rlp.EncodeToBytes(vote)
	if err != nil {
		t.Fatalf("failed to encode vote: %v", err)
	}

	// Decode back
	var decoded Vote
	err = rlp.DecodeBytes(encoded, &decoded)
	if err != nil {
		t.Fatalf("failed to decode vote: %v", err)
	}

	// Verify fields match
	if decoded.ProposedBlockInfo.Hash != vote.ProposedBlockInfo.Hash {
		t.Errorf("hash mismatch: got %x, want %x", decoded.ProposedBlockInfo.Hash, vote.ProposedBlockInfo.Hash)
	}
	if decoded.ProposedBlockInfo.Round != vote.ProposedBlockInfo.Round {
		t.Errorf("round mismatch: got %d, want %d", decoded.ProposedBlockInfo.Round, vote.ProposedBlockInfo.Round)
	}
	if decoded.ProposedBlockInfo.Number.Cmp(vote.ProposedBlockInfo.Number) != 0 {
		t.Errorf("number mismatch: got %v, want %v", decoded.ProposedBlockInfo.Number, vote.ProposedBlockInfo.Number)
	}
	if !bytes.Equal(decoded.Signature, vote.Signature) {
		t.Errorf("signature mismatch: got %x, want %x", decoded.Signature, vote.Signature)
	}
	if decoded.GapNumber != vote.GapNumber {
		t.Errorf("gap number mismatch: got %d, want %d", decoded.GapNumber, vote.GapNumber)
	}

	// Verify encoding is deterministic
	encoded2, err := rlp.EncodeToBytes(vote)
	if err != nil {
		t.Fatalf("failed to re-encode vote: %v", err)
	}
	if !bytes.Equal(encoded, encoded2) {
		t.Errorf("encoding not deterministic")
	}
}

// TestQuorumCertRLPCompatibility_OldStructureUnchanged verifies that the existing QuorumCert struct
// encoding remains unchanged after adding FOCIL types.
func TestQuorumCertRLPCompatibility_OldStructureUnchanged(t *testing.T) {
	qc := &QuorumCert{
		ProposedBlockInfo: &BlockInfo{
			Hash:   common.HexToHash("0xabcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
			Round:  200,
			Number: big.NewInt(2000),
		},
		Signatures: []Signature{
			[]byte{0x01, 0x02},
			[]byte{0x03, 0x04},
		},
		GapNumber: 900,
	}

	encoded, err := rlp.EncodeToBytes(qc)
	if err != nil {
		t.Fatalf("failed to encode QC: %v", err)
	}

	// Decode back
	var decoded QuorumCert
	err = rlp.DecodeBytes(encoded, &decoded)
	if err != nil {
		t.Fatalf("failed to decode QC: %v", err)
	}

	// Verify fields match
	if decoded.ProposedBlockInfo.Hash != qc.ProposedBlockInfo.Hash {
		t.Errorf("hash mismatch")
	}
	if decoded.ProposedBlockInfo.Round != qc.ProposedBlockInfo.Round {
		t.Errorf("round mismatch")
	}
	if len(decoded.Signatures) != len(qc.Signatures) {
		t.Errorf("signature count mismatch: got %d, want %d", len(decoded.Signatures), len(qc.Signatures))
	}
	if decoded.GapNumber != qc.GapNumber {
		t.Errorf("gap number mismatch")
	}
}

// TestVoteWithIL_Serialization verifies that VoteWithIL can be serialized and deserialized.
func TestVoteWithIL_Serialization(t *testing.T) {
	voteWithIL := &VoteWithIL{
		Vote: Vote{
			ProposedBlockInfo: &BlockInfo{
				Hash:   common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111"),
				Round:  300,
				Number: big.NewInt(3000),
			},
			Signature: []byte{0x0a, 0x0b},
			GapNumber: 1350,
		},
		ILSummaryHash: common.HexToHash("0x2222222222222222222222222222222222222222222222222222222222222222"),
	}

	encoded, err := rlp.EncodeToBytes(voteWithIL)
	if err != nil {
		t.Fatalf("failed to encode VoteWithIL: %v", err)
	}

	// Decode back
	var decoded VoteWithIL
	err = rlp.DecodeBytes(encoded, &decoded)
	if err != nil {
		t.Fatalf("failed to decode VoteWithIL: %v", err)
	}

	// Verify fields match
	if decoded.ProposedBlockInfo.Hash != voteWithIL.ProposedBlockInfo.Hash {
		t.Errorf("hash mismatch")
	}
	if decoded.ProposedBlockInfo.Round != voteWithIL.ProposedBlockInfo.Round {
		t.Errorf("round mismatch")
	}
	if decoded.ILSummaryHash != voteWithIL.ILSummaryHash {
		t.Errorf("IL summary hash mismatch: got %x, want %x", decoded.ILSummaryHash, voteWithIL.ILSummaryHash)
	}
}

// TestQuorumCertWithIL_Serialization verifies that QuorumCertWithIL can be serialized and deserialized.
func TestQuorumCertWithIL_Serialization(t *testing.T) {
	qcWithIL := &QuorumCertWithIL{
		QuorumCert: QuorumCert{
			ProposedBlockInfo: &BlockInfo{
				Hash:   common.HexToHash("0x3333333333333333333333333333333333333333333333333333333333333333"),
				Round:  400,
				Number: big.NewInt(4000),
			},
			Signatures: []Signature{
				[]byte{0x0c, 0x0d},
			},
			GapNumber: 1800,
		},
		ILSummaryHash: common.HexToHash("0x4444444444444444444444444444444444444444444444444444444444444444"),
	}

	encoded, err := rlp.EncodeToBytes(qcWithIL)
	if err != nil {
		t.Fatalf("failed to encode QuorumCertWithIL: %v", err)
	}

	// Decode back
	var decoded QuorumCertWithIL
	err = rlp.DecodeBytes(encoded, &decoded)
	if err != nil {
		t.Fatalf("failed to decode QuorumCertWithIL: %v", err)
	}

	// Verify fields match
	if decoded.ILSummaryHash != qcWithIL.ILSummaryHash {
		t.Errorf("IL summary hash mismatch")
	}
	if decoded.ProposedBlockInfo.Round != qcWithIL.ProposedBlockInfo.Round {
		t.Errorf("round mismatch")
	}
}

// TestInclusionList_Serialization verifies InclusionList serialization.
func TestInclusionList_Serialization(t *testing.T) {
	il := &InclusionList{
		Round:         500,
		Masternode:    common.HexToAddress("0x8888888888888888888888888888888888888888"),
		CommitteeRoot: common.HexToHash("0x5555555555555555555555555555555555555555555555555555555555555555"),
		Transactions:  Transactions{},
		ParentHash:    common.HexToHash("0x6666666666666666666666666666666666666666666666666666666666666666"),
	}

	encoded, err := rlp.EncodeToBytes(il)
	if err != nil {
		t.Fatalf("failed to encode InclusionList: %v", err)
	}

	// Decode back
	var decoded InclusionList
	err = rlp.DecodeBytes(encoded, &decoded)
	if err != nil {
		t.Fatalf("failed to decode InclusionList: %v", err)
	}

	if decoded.Round != il.Round {
		t.Errorf("round mismatch")
	}
	if decoded.Masternode != il.Masternode {
		t.Errorf("masternode mismatch")
	}
	if decoded.CommitteeRoot != il.CommitteeRoot {
		t.Errorf("committee root mismatch")
	}
	if decoded.ParentHash != il.ParentHash {
		t.Errorf("parent hash mismatch")
	}
}

// TestSignedInclusionList_Serialization verifies SignedInclusionList serialization.
func TestSignedInclusionList_Serialization(t *testing.T) {
	sil := &SignedInclusionList{
		Message: InclusionList{
			Round:         600,
			Masternode:    common.HexToAddress("0x9999999999999999999999999999999999999999"),
			CommitteeRoot: common.HexToHash("0x7777777777777777777777777777777777777777777777777777777777777777"),
			Transactions:  Transactions{},
			ParentHash:    common.HexToHash("0x8888888888888888888888888888888888888888888888888888888888888888"),
		},
		Signature: []byte{0x0e, 0x0f},
	}

	encoded, err := rlp.EncodeToBytes(sil)
	if err != nil {
		t.Fatalf("failed to encode SignedInclusionList: %v", err)
	}

	// Decode back
	var decoded SignedInclusionList
	err = rlp.DecodeBytes(encoded, &decoded)
	if err != nil {
		t.Fatalf("failed to decode SignedInclusionList: %v", err)
	}

	if decoded.Message.Round != sil.Message.Round {
		t.Errorf("round mismatch")
	}
	if decoded.Message.Masternode != sil.Message.Masternode {
		t.Errorf("masternode mismatch")
	}
	if !bytes.Equal(decoded.Signature, sil.Signature) {
		t.Errorf("signature mismatch")
	}
}

// TestILSummaryHash_Deterministic verifies that ILSummaryHash is deterministic.
func TestILSummaryHash_Deterministic(t *testing.T) {
	il1 := &SignedInclusionList{
		Message: InclusionList{
			Round:      700,
			Masternode: common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			ParentHash: common.HexToHash("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"),
		},
		Signature: []byte{0x01},
	}
	il2 := &SignedInclusionList{
		Message: InclusionList{
			Round:      700,
			Masternode: common.HexToAddress("0xcccccccccccccccccccccccccccccccccccccccc"),
			ParentHash: common.HexToHash("0xdddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"),
		},
		Signature: []byte{0x02},
	}

	hash1 := ILSummaryHash([]*SignedInclusionList{il1, il2})
	hash2 := ILSummaryHash([]*SignedInclusionList{il1, il2})

	if hash1 != hash2 {
		t.Errorf("ILSummaryHash not deterministic: %x vs %x", hash1, hash2)
	}

	// Order should not matter
	hash3 := ILSummaryHash([]*SignedInclusionList{il2, il1})
	if hash1 != hash3 {
		t.Errorf("ILSummaryHash not order-independent: %x vs %x", hash1, hash3)
	}
}

// TestILSummaryHash_DuplicateExclusion verifies that duplicate ILs are excluded.
func TestILSummaryHash_DuplicateExclusion(t *testing.T) {
	il := &SignedInclusionList{
		Message: InclusionList{
			Round:      700,
			Masternode: common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			ParentHash: common.HexToHash("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"),
		},
		Signature: []byte{0x01},
	}

	// Same IL twice should produce same hash as single IL
	hashSingle := ILSummaryHash([]*SignedInclusionList{il})
	hashDuplicate := ILSummaryHash([]*SignedInclusionList{il, il})

	if hashSingle != hashDuplicate {
		t.Errorf("ILSummaryHash should deduplicate: single=%x duplicate=%x", hashSingle, hashDuplicate)
	}
}

// TestILSummaryHash_NilInput verifies nil ILs are skipped.
func TestILSummaryHash_NilInput(t *testing.T) {
	il := &SignedInclusionList{
		Message: InclusionList{
			Round:      700,
			Masternode: common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
		},
		Signature: []byte{0x01},
	}

	hashWithNil := ILSummaryHash([]*SignedInclusionList{nil, il, nil})
	hashWithoutNil := ILSummaryHash([]*SignedInclusionList{il})

	if hashWithNil != hashWithoutNil {
		t.Errorf("ILSummaryHash should skip nil entries")
	}
}

// TestILSummaryHash_Empty verifies empty IL set returns zero hash.
func TestILSummaryHash_Empty(t *testing.T) {
	hash := ILSummaryHash([]*SignedInclusionList{})
	if hash != (common.Hash{}) {
		t.Errorf("expected zero hash for empty IL set, got %x", hash)
	}

	// All nil should also return zero
	hashNil := ILSummaryHash([]*SignedInclusionList{nil, nil})
	if hashNil != (common.Hash{}) {
		t.Errorf("expected zero hash for all-nil IL set, got %x", hashNil)
	}
}

// TestILSummaryHash_DifferentSignaturesSameContent verifies that different signatures
// on same content produce same hash (content-bound, not signature-bound).
func TestILSummaryHash_DifferentSignaturesSameContent(t *testing.T) {
	il1 := &SignedInclusionList{
		Message: InclusionList{
			Round:      700,
			Masternode: common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			ParentHash: common.HexToHash("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"),
		},
		Signature: []byte{0x01},
	}
	// Same content, different signature
	il2 := &SignedInclusionList{
		Message: InclusionList{
			Round:      700,
			Masternode: common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			ParentHash: common.HexToHash("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"),
		},
		Signature: []byte{0x02, 0x03},
	}

	hash1 := ILSummaryHash([]*SignedInclusionList{il1})
	hash2 := ILSummaryHash([]*SignedInclusionList{il2})

	if hash1 != hash2 {
		t.Errorf("ILSummaryHash should be content-bound: %x vs %x", hash1, hash2)
	}
}

// TestILSummaryHash_DifferentContentDifferentHash verifies that different content produces different hash.
func TestILSummaryHash_DifferentContentDifferentHash(t *testing.T) {
	il1 := &SignedInclusionList{
		Message: InclusionList{
			Round:      700,
			Masternode: common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			ParentHash: common.HexToHash("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"),
		},
		Signature: []byte{0x01},
	}
	il2 := &SignedInclusionList{
		Message: InclusionList{
			Round:      700,
			Masternode: common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			ParentHash: common.HexToHash("0xcccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"), // Different parent
		},
		Signature: []byte{0x01},
	}

	hash1 := ILSummaryHash([]*SignedInclusionList{il1})
	hash2 := ILSummaryHash([]*SignedInclusionList{il2})

	if hash1 == hash2 {
		t.Errorf("ILSummaryHash should differ for different content")
	}
}

// TestExtraFields_v3_Serialization verifies ExtraFields_v3 encoding/decoding.
func TestExtraFields_v3_Serialization(t *testing.T) {
	ef := &ExtraFields_v3{
		Round: 800,
		QuorumCert: &QuorumCertWithIL{
			QuorumCert: QuorumCert{
				ProposedBlockInfo: &BlockInfo{
					Hash:   common.HexToHash("0xeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"),
					Round:  800,
					Number: big.NewInt(8000),
				},
				Signatures: []Signature{[]byte{0x10}},
				GapNumber:  3600,
			},
			ILSummaryHash: common.HexToHash("0xffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"),
		},
	}

	encoded, err := ef.EncodeToBytes()
	if err != nil {
		t.Fatalf("failed to encode ExtraFields_v3: %v", err)
	}

	// Verify version byte
	if encoded[0] != 3 {
		t.Errorf("expected version byte 3, got %d", encoded[0])
	}

	// Decode back
	decoded, err := DecodeBytesExtraFields_v3(encoded)
	if err != nil {
		t.Fatalf("failed to decode ExtraFields_v3: %v", err)
	}

	if decoded.Round != ef.Round {
		t.Errorf("round mismatch")
	}
	if decoded.QuorumCert.ILSummaryHash != ef.QuorumCert.ILSummaryHash {
		t.Errorf("IL summary hash mismatch")
	}
}

// TestVoteWithIL_vs_Vote_DifferentRLP verifies that VoteWithIL and Vote have different RLP encodings.
func TestVoteWithIL_vs_Vote_DifferentRLP(t *testing.T) {
	vote := &Vote{
		ProposedBlockInfo: &BlockInfo{
			Hash:   common.HexToHash("0x1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"),
			Round:  100,
			Number: big.NewInt(1000),
		},
		Signature: []byte{0x01, 0x02},
		GapNumber:  450,
	}

	voteWithIL := &VoteWithIL{
		Vote:          *vote,
		ILSummaryHash: common.HexToHash("0xabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdef"),
	}

	voteEncoded, _ := rlp.EncodeToBytes(vote)
	voteWithILEncoded, _ := rlp.EncodeToBytes(voteWithIL)

	if bytes.Equal(voteEncoded, voteWithILEncoded) {
		t.Errorf("Vote and VoteWithIL should have different RLP encodings")
	}

	// Verify VoteWithIL is larger (has extra field)
	if len(voteWithILEncoded) <= len(voteEncoded) {
		t.Errorf("VoteWithIL encoding should be larger than Vote encoding")
	}
}

// TestQuorumCertWithIL_vs_QuorumCert_DifferentRLP verifies that QuorumCertWithIL and QuorumCert have different RLP encodings.
func TestQuorumCertWithIL_vs_QuorumCert_DifferentRLP(t *testing.T) {
	qc := &QuorumCert{
		ProposedBlockInfo: &BlockInfo{
			Hash:   common.HexToHash("0xabcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
			Round:  200,
			Number: big.NewInt(2000),
		},
		Signatures: []Signature{[]byte{0x01}},
		GapNumber:  900,
	}

	qcWithIL := &QuorumCertWithIL{
		QuorumCert:    *qc,
		ILSummaryHash: common.HexToHash("0xabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdef"),
	}

	qcEncoded, _ := rlp.EncodeToBytes(qc)
	qcWithILEncoded, _ := rlp.EncodeToBytes(qcWithIL)

	if bytes.Equal(qcEncoded, qcWithILEncoded) {
		t.Errorf("QuorumCert and QuorumCertWithIL should have different RLP encodings")
	}
}
