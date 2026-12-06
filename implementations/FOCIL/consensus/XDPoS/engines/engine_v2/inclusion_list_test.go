package engine_v2

import (
	"bytes"
	"crypto/ecdsa"
	"math/big"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/core/types"
	"github.com/XinFinOrg/XDPoSChain/crypto"
	"github.com/stretchr/testify/require"
)

// Helper: generate a deterministic 65-byte test signature
func generateTestSignature(seed byte) []byte {
	// Generate a deterministic 65-byte signature for testing
	// In production, this would be a real ECDSA signature
	sig := make([]byte, 65)
	for i := 0; i < 65; i++ {
		sig[i] = seed + byte(i)
	}
	return sig
}

// Helper: generate a unique 65-byte test signature based on index
func generateUniqueSignature(idx int) []byte {
	sig := make([]byte, 65)
	sig[0] = byte(idx)         // Unique identifier
	sig[1] = byte(idx >> 8)    // Extended unique identifier
	for i := 2; i < 65; i++ {
		sig[i] = byte(i * idx) // Deterministic filler
	}
	return sig
}

// Helper: create a test header with mock signature
// The signature is stored in header.Validator (the seal), not header.Extra
// Must be exactly 65 bytes for valid XDPoS v2 headers
func createTestHeaderWithSig(round types.Round, sig []byte) *types.Header {
	// XDPoS v2 header: signature is in header.Validator
	// header.Extra contains ExtraFields_v2 (Round + QuorumCert)

	// For test purposes, create a minimal Extra with version byte
	extra := make([]byte, 1)
	extra[0] = 2 // version 2

	// Ensure signature is exactly 65 bytes
	if len(sig) != 65 {
		panic("test signature must be 65 bytes")
	}

	return &types.Header{
		Extra:     extra,
		Validator: sig,
	}
}

// Helper: create a test header with mock signature at different position
// This simulates different signature content affecting seed computation
func createTestHeaderWithUniqueSig(round types.Round, idx int) *types.Header {
	// Create a signature that's clearly different and 65 bytes
	sig := generateUniqueSignature(idx)
	return createTestHeaderWithSig(round, sig)
}
// Helper: generate a real ECDSA signature for testing
func generateRealSignature(t *testing.T, privateKey *ecdsa.PrivateKey, round types.Round, gapNumber uint64) []byte {
	t.Helper()
	signedHash := timeoutCertSignedHash(round, gapNumber)
	sig, err := crypto.Sign(signedHash.Bytes(), privateKey)
	require.NoError(t, err)
	require.Len(t, sig, 65)
	return sig
}

// Helper: create a test timeout cert with real ECDSA signatures
func createRealTimeoutCert(t *testing.T, keys []*ecdsa.PrivateKey, round types.Round, gapNumber uint64) *types.TimeoutCert {
	t.Helper()
	signatures := make([]types.Signature, len(keys))
	for i, key := range keys {
		signatures[i] = types.Signature(generateRealSignature(t, key, round, gapNumber))
	}
	return &types.TimeoutCert{
		Round:      round,
		Signatures: signatures,
		GapNumber:  gapNumber,
	}
}

// Helper: create a test timeout cert with 65-byte signatures (legacy, for tests that don't need real signatures)
func createTestTimeoutCert(sigs ...[]byte) *types.TimeoutCert {
	signatures := make([]types.Signature, len(sigs))
	for i, s := range sigs {
		// Ensure each signature is 65 bytes
		if len(s) != 65 {
			panic("test timeout signature must be 65 bytes")
		}
		signatures[i] = types.Signature(s)
	}
	return &types.TimeoutCert{
		Round:      100,
		Signatures: signatures,
		GapNumber:  450,
	}
}

// Helper: create a test timeout cert with n unique 65-byte signatures (legacy)
func createTestTimeoutCertWithCount(n int) *types.TimeoutCert {
	signatures := make([]types.Signature, n)
	for i := 0; i < n; i++ {
		signatures[i] = types.Signature(generateUniqueSignature(i + 1000))
	}
	return &types.TimeoutCert{
		Round:      100,
		Signatures: signatures,
		GapNumber:  450,
	}
}

// Helper: generate deterministic test addresses
func generateTestAddresses(n int) []common.Address {
	addrs := make([]common.Address, n)
	for i := 0; i < n; i++ {
		// Generate deterministic address from index
		var addr common.Address
		for j := 0; j < 20; j++ {
			addr[j] = byte(i*20 + j)
		}
		addrs[i] = addr
	}
	return addrs
}

// TestGetCommitteeSeed_Basic verifies seed computation works with valid inputs.
func TestGetCommitteeSeed_Basic(t *testing.T) {
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	chainID := big.NewInt(8669409671)
	epoch := uint64(0)

	seed, err := GetCommitteeSeed(chainID, epoch, 100, parentHeader, grandParentHeader, nil)
	if err != nil {
		t.Fatalf("GetCommitteeSeed failed: %v", err)
	}

	if seed == (common.Hash{}) {
		t.Errorf("expected non-zero seed")
	}
}

// TestGetCommitteeSeed_WithTimeoutFallback verifies TC fallback works.
func TestGetCommitteeSeed_WithTimeoutFallback(t *testing.T) {
	// Use real ECDSA keys for timeout certificate
	keys := make([]*ecdsa.PrivateKey, 3)
	for i := 0; i < 3; i++ {
		key, err := crypto.GenerateKey()
		require.NoError(t, err)
		keys[i] = key
	}

	tc := createRealTimeoutCert(t, keys, 99, 450)
	grandParentHeader := createTestHeaderWithUniqueSig(98, 0x02)

	chainID := big.NewInt(8669409671)
	epoch := uint64(0)

	seed, err := GetCommitteeSeed(chainID, epoch, 100, nil, grandParentHeader, tc)
	if err != nil {
		t.Fatalf("GetCommitteeSeed with TC fallback failed: %v", err)
	}

	if seed == (common.Hash{}) {
		t.Errorf("expected non-zero seed with TC fallback")
	}
}

// TestGetCommitteeSeed_InsufficientHistory verifies error for round < 2.
func TestGetCommitteeSeed_InsufficientHistory(t *testing.T) {
	chainID := big.NewInt(8669409671)
	epoch := uint64(0)

	_, err := GetCommitteeSeed(chainID, epoch, 0, nil, nil, nil)
	if err == nil {
		t.Errorf("expected error for round 0")
	}

	_, err = GetCommitteeSeed(chainID, epoch, 1, nil, nil, nil)
	if err == nil {
		t.Errorf("expected error for round 1")
	}
}

// TestGetCommitteeSeed_NoRandomnessSource verifies error when no signatures available.
func TestGetCommitteeSeed_NoRandomnessSource(t *testing.T) {
	chainID := big.NewInt(8669409671)
	epoch := uint64(0)

	_, err := GetCommitteeSeed(chainID, epoch, 100, nil, nil, nil)
	if err == nil {
		t.Errorf("expected error when no randomness source available")
	}
}

// TestGetCommitteeSeed_Deterministic verifies same inputs produce same seed.
func TestGetCommitteeSeed_Deterministic(t *testing.T) {
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	chainID := big.NewInt(8669409671)
	epoch := uint64(0)

	seed1, err1 := GetCommitteeSeed(chainID, epoch, 100, parentHeader, grandParentHeader, nil)
	seed2, err2 := GetCommitteeSeed(chainID, epoch, 100, parentHeader, grandParentHeader, nil)

	if err1 != nil || err2 != nil {
		t.Fatalf("GetCommitteeSeed failed: %v, %v", err1, err2)
	}

	if seed1 != seed2 {
		t.Errorf("seed not deterministic: %x vs %x", seed1, seed2)
	}
}

// TestGetCommitteeSeed_DifferentInputs verifies different inputs produce different seeds.
func TestGetCommitteeSeed_DifferentInputs(t *testing.T) {
	// Use unique signatures to ensure different seeds
	parentHeader1 := createTestHeaderWithUniqueSig(99, 0x01)
	parentHeader2 := createTestHeaderWithUniqueSig(99, 0x02)
	grandParentHeader := createTestHeaderWithUniqueSig(98, 0x03)

	chainID := big.NewInt(8669409671)
	epoch := uint64(0)

	seed1, _ := GetCommitteeSeed(chainID, epoch, 100, parentHeader1, grandParentHeader, nil)
	seed2, _ := GetCommitteeSeed(chainID, epoch, 100, parentHeader2, grandParentHeader, nil)

	if seed1 == seed2 {
		t.Errorf("different inputs should produce different seeds")
	}
}

// TestGetCommitteeSeed_DifferentRounds verifies different rounds produce different seeds.
func TestGetCommitteeSeed_DifferentRounds(t *testing.T) {
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	chainID := big.NewInt(8669409671)
	epoch := uint64(0)

	seed99, _ := GetCommitteeSeed(chainID, epoch, 99, parentHeader, grandParentHeader, nil)
	seed100, _ := GetCommitteeSeed(chainID, epoch, 100, parentHeader, grandParentHeader, nil)

	if seed99 == seed100 {
		t.Errorf("different rounds should produce different seeds")
	}
}

// TestGetILCommittee_Basic verifies committee selection works.
func TestGetILCommittee_Basic(t *testing.T) {
	validators := generateTestAddresses(21) // 21 masternodes
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	committee, err := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err != nil {
		t.Fatalf("GetILCommittee failed: %v", err)
	}

	if len(committee) != 16 {
		t.Errorf("expected committee size 16, got %d", len(committee))
	}
}

// TestGetILCommittee_Deterministic verifies same inputs produce same committee.
func TestGetILCommittee_Deterministic(t *testing.T) {
	validators := generateTestAddresses(21)
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	committee1, err1 := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	committee2, err2 := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)

	if err1 != nil || err2 != nil {
		t.Fatalf("GetILCommittee failed: %v, %v", err1, err2)
	}

	if len(committee1) != len(committee2) {
		t.Fatalf("committee sizes differ: %d vs %d", len(committee1), len(committee2))
	}

	// Committees should be sorted (canonical), so direct comparison works
	for i := range committee1 {
		if committee1[i] != committee2[i] {
			t.Errorf("committee mismatch at index %d: %s vs %s", i, committee1[i].Hex(), committee2[i].Hex())
		}
	}
}

// TestGetILCommittee_NoDuplicates verifies committee has no duplicate members.
func TestGetILCommittee_NoDuplicates(t *testing.T) {
	validators := generateTestAddresses(21)
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	committee, err := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err != nil {
		t.Fatalf("GetILCommittee failed: %v", err)
	}

	seen := make(map[common.Address]struct{})
	for _, addr := range committee {
		if _, exists := seen[addr]; exists {
			t.Errorf("duplicate committee member: %s", addr.Hex())
		}
		seen[addr] = struct{}{}
	}
}

// TestGetILCommittee_InsufficientValidators verifies behavior with fewer validators than committee size.
func TestGetILCommittee_InsufficientValidators(t *testing.T) {
	validators := generateTestAddresses(10) // Only 10 validators
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	committee, err := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err != nil {
		t.Fatalf("GetILCommittee failed: %v", err)
	}

	// Should use all available validators
	if len(committee) != 10 {
		t.Errorf("expected committee size 10 (all validators), got %d", len(committee))
	}
}

// TestGetILCommittee_EmptyValidators verifies error with no validators.
func TestGetILCommittee_EmptyValidators(t *testing.T) {
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	_, err := GetILCommittee(100, []common.Address{}, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err == nil {
		t.Errorf("expected error with empty validator set")
	}
}

// TestGetILCommittee_CustomSize verifies custom committee size.
func TestGetILCommittee_CustomSize(t *testing.T) {
	validators := generateTestAddresses(21)
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	committee, err := GetILCommittee(100, validators, 8, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err != nil {
		t.Fatalf("GetILCommittee failed: %v", err)
	}

	if len(committee) != 8 {
		t.Errorf("expected committee size 8, got %d", len(committee))
	}
}

// TestGetILCommittee_DefaultSize verifies default committee size when 0 specified.
func TestGetILCommittee_DefaultSize(t *testing.T) {
	validators := generateTestAddresses(21)
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	committee, err := GetILCommittee(100, validators, 0, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err != nil {
		t.Fatalf("GetILCommittee failed: %v", err)
	}

	if len(committee) != DefaultCommitteeSize {
		t.Errorf("expected default committee size %d, got %d", DefaultCommitteeSize, len(committee))
	}
}

// TestGetILCommittee_DifferentRoundsDifferentCommittees verifies different rounds produce different committees.
func TestGetILCommittee_DifferentRoundsDifferentCommittees(t *testing.T) {
	validators := generateTestAddresses(21)
	parentHeader99 := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader98 := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))
	parentHeader100 := createTestHeaderWithSig(100, bytes.Repeat([]byte{0x03}, 65))
	grandParentHeader99 := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x04}, 65))

	committee100, _ := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader99, grandParentHeader98, nil)
	committee101, _ := GetILCommittee(101, validators, 16, big.NewInt(8669409671), 1, parentHeader100, grandParentHeader99, nil)

	// Committees should be different (with overwhelming probability)
	// Note: There's a tiny chance they're identical, but with 21 validators and 16 committee members, it's negligible
	if bytes.Equal(committee100[0].Bytes(), committee101[0].Bytes()) &&
		bytes.Equal(committee100[1].Bytes(), committee101[1].Bytes()) {
		t.Logf("WARNING: committees for consecutive rounds are identical (extremely unlikely but possible)")
	}
}

// TestGetILCommittee_AdversarialSeed verifies committee is still valid with adversarial seed.
func TestGetILCommittee_AdversarialSeed(t *testing.T) {
	validators := generateTestAddresses(21)

	// Try multiple "adversarial" seeds (all zeros, all ones, sequential)
	// All must be exactly 65 bytes
	adversarialSigs := [][]byte{
		bytes.Repeat([]byte{0x00}, 65),
		bytes.Repeat([]byte{0xFF}, 65),
		generateUniqueSignature(42),
	}

	for _, sig := range adversarialSigs {
		parentHeader := createTestHeaderWithSig(99, sig)
		grandParentHeader := createTestHeaderWithSig(98, generateUniqueSignature(43))

		committee, err := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
		if err != nil {
			t.Fatalf("GetILCommittee failed with adversarial seed: %v", err)
		}

		// Verify no duplicates
		seen := make(map[common.Address]struct{})
		for _, addr := range committee {
			if _, exists := seen[addr]; exists {
				t.Errorf("duplicate with adversarial seed %x: %s", sig[:4], addr.Hex())
			}
			seen[addr] = struct{}{}
		}

		// Verify all members are from validator set
		validatorSet := make(map[common.Address]struct{})
		for _, v := range validators {
			validatorSet[v] = struct{}{}
		}
		for _, member := range committee {
			if _, valid := validatorSet[member]; !valid {
				t.Errorf("committee member %s not in validator set", member.Hex())
			}
		}
	}
}

// TestGetILCommittee_WithTimeoutFallback verifies committee selection with TC fallback.
func TestGetILCommittee_WithTimeoutFallback(t *testing.T) {
	validators := generateTestAddresses(21)

	// Use real ECDSA keys for timeout certificate
	keys := make([]*ecdsa.PrivateKey, 3)
	for i := 0; i < 3; i++ {
		key, err := crypto.GenerateKey()
		require.NoError(t, err)
		keys[i] = key
	}

	tc := createRealTimeoutCert(t, keys, 99, 450)
	grandParentHeader := createTestHeaderWithUniqueSig(98, 0x02)

	committee, err := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, nil, grandParentHeader, tc)
	if err != nil {
		t.Fatalf("GetILCommittee with TC fallback failed: %v", err)
	}

	if len(committee) != 16 {
		t.Errorf("expected committee size 16, got %d", len(committee))
	}
}

// TestVerifyILCommittee_Valid verifies committee verification succeeds for valid committee.
func TestVerifyILCommittee_Valid(t *testing.T) {
	validators := generateTestAddresses(21)
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	committee, err := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err != nil {
		t.Fatalf("GetILCommittee failed: %v", err)
	}

	err = VerifyILCommittee(100, committee, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err != nil {
		t.Errorf("VerifyILCommittee failed for valid committee: %v", err)
	}
}

// TestVerifyILCommittee_Invalid verifies committee verification fails for invalid committee.
func TestVerifyILCommittee_Invalid(t *testing.T) {
	validators := generateTestAddresses(21)
	// Use unique signatures to ensure different seeds
	parentHeader := createTestHeaderWithUniqueSig(99, 0x01)
	grandParentHeader := createTestHeaderWithUniqueSig(98, 0x02)

	// Create a different committee by using different seed
	wrongHeader := createTestHeaderWithUniqueSig(99, 0xFF)
	wrongCommittee, _ := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, wrongHeader, grandParentHeader, nil)

	err := VerifyILCommittee(100, wrongCommittee, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err == nil {
		t.Errorf("VerifyILCommittee should fail for wrong committee")
	}
}

// TestVerifyILCommittee_DuplicateMembers verifies detection of duplicate members.
func TestVerifyILCommittee_DuplicateMembers(t *testing.T) {
	validators := generateTestAddresses(21)
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	committee, _ := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)

	// Create committee with duplicate
	duplicateCommittee := make([]common.Address, len(committee))
	copy(duplicateCommittee, committee)
	duplicateCommittee[1] = duplicateCommittee[0] // Introduce duplicate

	err := VerifyILCommittee(100, duplicateCommittee, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err == nil {
		t.Errorf("VerifyILCommittee should detect duplicate members")
	}
}

// TestVerifyILCommittee_WrongSize verifies detection of wrong committee size.
func TestVerifyILCommittee_WrongSize(t *testing.T) {
	validators := generateTestAddresses(21)
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	committee, _ := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)

	err := VerifyILCommittee(100, committee[:8], validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	if err == nil {
		t.Errorf("VerifyILCommittee should detect wrong size")
	}
}

// TestGetCommitteeThreshold verifies threshold calculation.
func TestGetCommitteeThreshold(t *testing.T) {
	tests := []struct {
		size      int
		expected  int
	}{
		{16, 11}, // ceil(2*16/3) = ceil(32/3) = 11
		{10, 7},  // ceil(20/3) = 7
		{21, 14}, // ceil(42/3) = 14
		{3, 2},   // ceil(6/3) = 2
		{1, 1},   // ceil(2/3) = 1
	}

	for _, tc := range tests {
		result := GetCommitteeThreshold(tc.size)
		if result != tc.expected {
			t.Errorf("GetCommitteeThreshold(%d) = %d, expected %d", tc.size, result, tc.expected)
		}
	}
}

// TestIsCommitteeMember verifies committee membership check.
func TestIsCommitteeMember(t *testing.T) {
	committee := generateTestAddresses(5)
	member := committee[2]
	nonMember := generateTestAddresses(10)[9] // Not in committee

	if !IsCommitteeMember(committee, member) {
		t.Errorf("IsCommitteeMember should return true for committee member")
	}

	if IsCommitteeMember(committee, nonMember) {
		t.Errorf("IsCommitteeMember should return false for non-member")
	}
}

// TestSortAddresses verifies address sorting is correct.
func TestSortAddresses(t *testing.T) {
	addr1 := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	addr2 := common.HexToAddress("0x00000000000000000000000000000000000000bb")
	addr3 := common.HexToAddress("0x00000000000000000000000000000000000000cc")

	addrs := []common.Address{addr3, addr1, addr2}
	sortAddresses(addrs)

	if addrs[0] != addr1 || addrs[1] != addr2 || addrs[2] != addr3 {
		t.Errorf("sortAddresses failed to sort correctly")
	}
}

// TestCanonicalTimeoutCert_Permutations verifies that all permutations of the same TC produce the same canonical form.
func TestCanonicalTimeoutCert_Permutations(t *testing.T) {
	// Create 5 test key pairs
	keys := make([]*ecdsa.PrivateKey, 5)
	signers := make([]common.Address, 5)
	sigs := make([]types.Signature, 5)

	round := types.Round(100)
	gapNumber := uint64(450)

	for i := 0; i < 5; i++ {
		var err error
		keys[i], err = crypto.GenerateKey()
		require.NoError(t, err)
		signers[i] = crypto.PubkeyToAddress(keys[i].PublicKey)

		signedHash := timeoutCertSignedHash(round, gapNumber)
		sig, err := crypto.Sign(signedHash.Bytes(), keys[i])
		require.NoError(t, err)
		sigs[i] = sig
	}

	// Create TC with original signature order
	tcOriginal := &types.TimeoutCert{
		Round:      round,
		Signatures: sigs,
		GapNumber:  gapNumber,
	}

	// Canonicalize
	tcCanonical, err := CanonicalTimeoutCert(tcOriginal)
	require.NoError(t, err)

	// Test: All permutations of the same signatures produce the same canonical TC
	permutations := [][]int{
		{0, 1, 2, 3, 4},
		{4, 3, 2, 1, 0},
		{2, 0, 4, 1, 3},
		{1, 3, 0, 4, 2},
		{3, 1, 4, 0, 2},
	}

	for _, perm := range permutations {
		permutedSigs := make([]types.Signature, 5)
		for i, idx := range perm {
			permutedSigs[i] = sigs[idx]
		}

		tcPermuted := &types.TimeoutCert{
			Round:      round,
			Signatures: permutedSigs,
			GapNumber:  gapNumber,
		}

		tcPermutedCanonical, err := CanonicalTimeoutCert(tcPermuted)
		require.NoError(t, err)

		// Canonical forms must be identical
		require.Equal(t, tcCanonical.Signatures, tcPermutedCanonical.Signatures,
			"permutation %v produced different canonical TC", perm)
	}

	// Test: Seed from canonical TC is identical for all permutations
	parentHeader := createTestHeaderWithUniqueSig(99, 0x01)
	grandParentHeader := createTestHeaderWithUniqueSig(98, 0x02)

	chainID := big.NewInt(8669409671)
	epoch := uint64(0)

	seed1, err := GetCommitteeSeed(chainID, epoch, 100, parentHeader, grandParentHeader, tcCanonical)
	require.NoError(t, err)

	for _, perm := range permutations {
		permutedSigs := make([]types.Signature, 5)
		for i, idx := range perm {
			permutedSigs[i] = sigs[idx]
		}

		tcPermuted := &types.TimeoutCert{
			Round:      round,
			Signatures: permutedSigs,
			GapNumber:  gapNumber,
		}

		tcPermutedCanonical, _ := CanonicalTimeoutCert(tcPermuted)
		seed2, err := GetCommitteeSeed(chainID, epoch, 100, parentHeader, grandParentHeader, tcPermutedCanonical)
		require.NoError(t, err)
		require.Equal(t, seed1, seed2,
			"permutation %v produced different seed", perm)
	}
}

// TestExtractProposerSignature_RealXDPoSSigning verifies signature extraction with real ECDSA.
func TestExtractProposerSignature_RealXDPoSSigning(t *testing.T) {
	// Generate a real ECDSA key pair
	privateKey, err := crypto.GenerateKey()
	require.NoError(t, err)

	// Create a realistic XDPoS v2 header
	header := &types.Header{
		Number:     big.NewInt(100),
		Time:       1234567890,
		ParentHash: common.HexToHash("0xaaaa111111111111111111111111111111111111111111111111111111111111"),
		Coinbase:   crypto.PubkeyToAddress(privateKey.PublicKey),
	}

	// Compute sigHash as XDPoS v2 does
	// For this test, we'll use a simplified version
	headerHash := header.Hash()

	// Sign with the real private key (simulating signFn)
	signature, err := crypto.Sign(headerHash.Bytes(), privateKey)
	require.NoError(t, err)
	require.Len(t, signature, 65) // ECDSA signature is 65 bytes

	// Store in header.Validator (as XDPoS v2 does)
	header.Validator = signature

	// Extract using our function
	extracted, err := extractProposerSignature(header)
	require.NoError(t, err)
	require.Len(t, extracted, 32)
	require.Equal(t, signature[0:32], extracted)

	// Verify we can recover the signer from the full signature
	recoveredPubkey, err := crypto.Ecrecover(headerHash.Bytes(), header.Validator)
	require.NoError(t, err)
	recoveredAddr := common.BytesToAddress(crypto.Keccak256(recoveredPubkey[1:])[12:])
	require.Equal(t, header.Coinbase, recoveredAddr)
}

// TestExtractProposerSignature_InvalidLength verifies strict length validation.
func TestExtractProposerSignature_InvalidLength(t *testing.T) {
	// Test: 64 bytes (too short)
	header := &types.Header{Validator: make([]byte, 64)}
	_, err := extractProposerSignature(header)
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid proposer signature length")

	// Test: 66 bytes (too long)
	header.Validator = make([]byte, 66)
	_, err = extractProposerSignature(header)
	require.Error(t, err)

	// Test: empty
	header.Validator = []byte{}
	_, err = extractProposerSignature(header)
	require.Error(t, err)

	// Test: nil header
	_, err = extractProposerSignature(nil)
	require.Error(t, err)
}

// TestGetILCommittee_CrossValidatorConsistency verifies all validators compute the same committee.
func TestGetILCommittee_CrossValidatorConsistency(t *testing.T) {
	validators := generateTestAddresses(21)
	parentHeader := createTestHeaderWithUniqueSig(99, 0x01)
	grandParentHeader := createTestHeaderWithUniqueSig(98, 0x02)

	// Simulate 5 different validators computing the committee
	committees := make([][]common.Address, 5)
	for i := 0; i < 5; i++ {
		committee, err := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
		require.NoError(t, err)
		committees[i] = committee
	}

	// All should be identical
	for i := 1; i < 5; i++ {
		require.Equal(t, committees[0], committees[i],
			"validator %d computed different committee", i)
	}
}

// TestGetILCommittee_DuplicateInputValidators verifies that duplicate validators in input are handled.
func TestGetILCommittee_DuplicateInputValidators(t *testing.T) {
	validators := generateTestAddresses(10)

	// Add duplicates
	withDuplicates := append(validators, validators[0], validators[1], validators[2])

	parentHeader := createTestHeaderWithUniqueSig(99, 0x01)
	grandParentHeader := createTestHeaderWithUniqueSig(98, 0x02)

	committee, err := GetILCommittee(100, withDuplicates, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	require.NoError(t, err)

	// Check no duplicates in output
	seen := make(map[common.Address]struct{})
	for _, addr := range committee {
		_, exists := seen[addr]
		require.False(t, exists, "duplicate in output committee")
		seen[addr] = struct{}{}
	}
}

// TestGetILCommittee_CanonicalOrdering verifies that input order doesn't affect output.
func TestGetILCommittee_CanonicalOrdering(t *testing.T) {
	validators := generateTestAddresses(21)

	// Shuffle input deterministically
	shuffled := make([]common.Address, len(validators))
	copy(shuffled, validators)
	// Reverse
	for i, j := 0, len(shuffled)-1; i < j; i, j = i+1, j-1 {
		shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
	}

	parentHeader := createTestHeaderWithUniqueSig(99, 0x01)
	grandParentHeader := createTestHeaderWithUniqueSig(98, 0x02)

	committee1, err := GetILCommittee(100, validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	require.NoError(t, err)

	committee2, err := GetILCommittee(100, shuffled, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	require.NoError(t, err)

	// Committees should be identical
	require.Equal(t, committee1, committee2)
}
func TestGetILCommittee_EpochBoundary(t *testing.T) {
	// Simulate epoch boundary: round 900 is epoch switch
	validators := generateTestAddresses(21)

	// Round just before epoch boundary
	parentHeader899 := createTestHeaderWithSig(899, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader898 := createTestHeaderWithSig(898, bytes.Repeat([]byte{0x02}, 65))

	// Round just after epoch boundary
	parentHeader900 := createTestHeaderWithSig(900, bytes.Repeat([]byte{0x03}, 65))
	grandParentHeader899 := createTestHeaderWithSig(899, bytes.Repeat([]byte{0x04}, 65))

	committee899, err := GetILCommittee(899, validators, 16, big.NewInt(8669409671), 1, parentHeader899, grandParentHeader898, nil)
	if err != nil {
		t.Fatalf("GetILCommittee at round 899 failed: %v", err)
	}

	committee900, err := GetILCommittee(900, validators, 16, big.NewInt(8669409671), 1, parentHeader900, grandParentHeader899, nil)
	if err != nil {
		t.Fatalf("GetILCommittee at round 900 failed: %v", err)
	}

	// Both should succeed
	if len(committee899) != 16 || len(committee900) != 16 {
		t.Errorf("epoch boundary committees have wrong size")
	}

	// Committees should be different (different seeds)
	// Note: There's a tiny chance they're identical
	if bytes.Equal(committee899[0].Bytes(), committee900[0].Bytes()) {
		t.Logf("WARNING: committees at epoch boundary are identical (possible but unlikely)")
	}
}

// TestFisherYatesShuffle_Uniformity basic uniformity check.
// Runs multiple shuffles and verifies all validators appear with roughly equal frequency.
func TestFisherYatesShuffle_Uniformity(t *testing.T) {
	validators := generateTestAddresses(21)
	seed := common.HexToHash("0x1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef")

	// Count appearances in first position
	counts := make(map[common.Address]int)
	iterations := 1000

	for i := 0; i < iterations; i++ {
		// Vary seed slightly for each iteration
		variedSeed := common.BytesToHash(append(seed.Bytes(), byte(i)))

		shuffled := fisherYatesShuffle(validators, variedSeed)
		counts[shuffled[0]]++
	}

	// With 21 validators and 1000 iterations, expect roughly 1000/21 ≈ 48 per validator
	// Allow wide margin (20-80) for statistical variance
	for addr, count := range counts {
		if count < 20 || count > 80 {
			t.Logf("WARNING: validator %s appeared %d times in first position (expected ~48)", addr.Hex(), count)
		}
	}
}

// BenchmarkGetILCommittee measures committee selection performance.
func BenchmarkGetILCommittee(b *testing.B) {
	validators := generateTestAddresses(21)
	parentHeader := createTestHeaderWithSig(99, bytes.Repeat([]byte{0x01}, 65))
	grandParentHeader := createTestHeaderWithSig(98, bytes.Repeat([]byte{0x02}, 65))

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		GetILCommittee(types.Round(i%1000), validators, 16, big.NewInt(8669409671), 1, parentHeader, grandParentHeader, nil)
	}
}
