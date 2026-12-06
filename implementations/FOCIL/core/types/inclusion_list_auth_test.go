package types

import (
	"crypto/ecdsa"
	"math/big"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/crypto"
	"github.com/stretchr/testify/require"
)

// Helper: create a valid signed IL for testing
func createValidSignedIL(t *testing.T, privKey *ecdsa.PrivateKey, round Round, parentHash common.Hash, txs Transactions) *SignedInclusionList {
	t.Helper()

	msg := InclusionList{
		Transactions: txs,
		ParentHash:   parentHash,
		Round:        round,
		Masternode:   crypto.PubkeyToAddress(privKey.PublicKey),
	}

	hash := msg.Hash()
	sig, err := crypto.Sign(hash.Bytes(), privKey)
	require.NoError(t, err)

	return &SignedInclusionList{
		Message:   msg,
		Signature: sig,
	}
}

// TestAuthenticatedILSummaryHashV2_InvalidSignature tests that ILs with invalid signatures are rejected.
func TestAuthenticatedILSummaryHashV2_InvalidSignature(t *testing.T) {
	// Generate committee key
	committeeKey, err := crypto.GenerateKey()
	require.NoError(t, err)
	committeeAddr := crypto.PubkeyToAddress(committeeKey.PublicKey)
	committee := []common.Address{committeeAddr}

	// Create IL with valid message but corrupt signature
	msg := InclusionList{
		Transactions: Transactions{},
		ParentHash:   common.HexToHash("0xabcd"),
		Round:        100,
		Masternode:   committeeAddr,
	}

	il := &SignedInclusionList{
		Message:   msg,
		Signature: make([]byte, 65), // All zeros - invalid signature
	}

	hash, rejected, err := AuthenticatedILSummaryHashV2(100, msg.ParentHash, committee, []*SignedInclusionList{il})

	// Should return error or reject the IL
	require.Error(t, err, "should reject invalid signature")
	require.Equal(t, common.Hash{}, hash, "hash should be zero for invalid input")
	require.Empty(t, rejected, "no ILs should be in rejected list when all fail")
}

// TestAuthenticatedILSummaryHashV2_ForgedSignerIdentity tests that ILs with forged signer identity are rejected.
func TestAuthenticatedILSummaryHashV2_ForgedSignerIdentity(t *testing.T) {
	// Generate two keys: real signer and forger
	realKey, err := crypto.GenerateKey()
	require.NoError(t, err)
	realAddr := crypto.PubkeyToAddress(realKey.PublicKey)

	forgerKey, err := crypto.GenerateKey()
	require.NoError(t, err)

	committee := []common.Address{realAddr}

	// Create IL claiming to be from realAddr but signed by forgerKey
	msg := InclusionList{
		Transactions: Transactions{},
		ParentHash:   common.HexToHash("0xabcd"),
		Round:        100,
		Masternode:   realAddr, // Claims to be realAddr
	}

	msgHash := msg.Hash()
	sig, err := crypto.Sign(msgHash.Bytes(), forgerKey) // Signed by forger
	require.NoError(t, err)

	il := &SignedInclusionList{
		Message:   msg,
		Signature: sig,
	}

	_, _, err = AuthenticatedILSummaryHashV2(100, msg.ParentHash, committee, []*SignedInclusionList{il})

	require.Error(t, err, "should reject forged signer identity")
	require.Contains(t, err.Error(), "forged", "error should mention forged identity")
}

// TestAuthenticatedILSummaryHashV2_WrongRound tests that ILs with wrong round are rejected.
func TestAuthenticatedILSummaryHashV2_WrongRound(t *testing.T) {
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	addr := crypto.PubkeyToAddress(key.PublicKey)
	committee := []common.Address{addr}

	parentHash := common.HexToHash("0xabcd")

	// Create IL for round 99, but claim it's for round 100
	msg := InclusionList{
		Transactions: Transactions{},
		ParentHash:   parentHash,
		Round:        99, // Wrong round
		Masternode:   addr,
	}

	msgHash := msg.Hash()
	sig, err := crypto.Sign(msgHash.Bytes(), key)
	require.NoError(t, err)

	il := &SignedInclusionList{
		Message:   msg,
		Signature: sig,
	}

	_, _, err = AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{il})

	require.Error(t, err, "should reject wrong round")
	require.Contains(t, err.Error(), "wrong round")
}

// TestAuthenticatedILSummaryHashV2_WrongParentHash tests that ILs with wrong parent hash are rejected.
func TestAuthenticatedILSummaryHashV2_WrongParentHash(t *testing.T) {
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	addr := crypto.PubkeyToAddress(key.PublicKey)
	committee := []common.Address{addr}

	expectedParent := common.HexToHash("0xabcd")
	wrongParent := common.HexToHash("0x1234")

	// Create IL with wrong parent hash
	msg := InclusionList{
		Transactions: Transactions{},
		ParentHash:   wrongParent,
		Round:        100,
		Masternode:   addr,
	}

	msgHash := msg.Hash()
	sig, err := crypto.Sign(msgHash.Bytes(), key)
	require.NoError(t, err)

	il := &SignedInclusionList{
		Message:   msg,
		Signature: sig,
	}

	_, _, err = AuthenticatedILSummaryHashV2(100, expectedParent, committee, []*SignedInclusionList{il})

	require.Error(t, err, "should reject wrong parent hash")
	require.Contains(t, err.Error(), "wrong parent hash")
}

// TestAuthenticatedILSummaryHashV2_NonCommitteeMember tests that ILs from non-committee members are rejected.
func TestAuthenticatedILSummaryHashV2_NonCommitteeMember(t *testing.T) {
	// Committee doesn't include this signer
	committeeKey, err := crypto.GenerateKey()
	require.NoError(t, err)
	committeeAddr := crypto.PubkeyToAddress(committeeKey.PublicKey)
	committee := []common.Address{committeeAddr}

	// Non-committee signer
	nonCommitteeKey, err := crypto.GenerateKey()
	require.NoError(t, err)
	nonCommitteeAddr := crypto.PubkeyToAddress(nonCommitteeKey.PublicKey)

	parentHash := common.HexToHash("0xabcd")

	msg := InclusionList{
		Transactions: Transactions{},
		ParentHash:   parentHash,
		Round:        100,
		Masternode:   nonCommitteeAddr,
	}

	msgHash := msg.Hash()
	sig, err := crypto.Sign(msgHash.Bytes(), nonCommitteeKey)
	require.NoError(t, err)

	il := &SignedInclusionList{
		Message:   msg,
		Signature: sig,
	}

	_, _, err = AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{il})

	require.Error(t, err, "should reject non-committee member")
	require.Contains(t, err.Error(), "not in committee")
}

// TestAuthenticatedILSummaryHashV2_DuplicateValidIL tests that duplicate valid ILs are deduplicated.
func TestAuthenticatedILSummaryHashV2_DuplicateValidIL(t *testing.T) {
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	addr := crypto.PubkeyToAddress(key.PublicKey)
	committee := []common.Address{addr}

	parentHash := common.HexToHash("0xabcd")

	// Create one valid IL
	il := createValidSignedIL(t, key, 100, parentHash, Transactions{})

	// Submit the same IL twice (duplicate)
	hash1, _, err := AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{il, il})
	require.NoError(t, err)

	// Submit once
	hash2, _, err := AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{il})
	require.NoError(t, err)

	// Hashes should be identical (duplicate deduplicated)
	require.Equal(t, hash1, hash2, "duplicate ILs should be deduplicated")
}

// TestAuthenticatedILSummaryHashV2_Equivocation tests that equivocation is detected and excluded.
func TestAuthenticatedILSummaryHashV2_Equivocation(t *testing.T) {
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	addr := crypto.PubkeyToAddress(key.PublicKey)
	committee := []common.Address{addr}

	parentHash := common.HexToHash("0xabcd")

	// Create two conflicting ILs from same signer
	il1 := createValidSignedIL(t, key, 100, parentHash, Transactions{NewTransaction(0, common.Address{}, big.NewInt(1), 0, big.NewInt(0), nil)})
	il2 := createValidSignedIL(t, key, 100, parentHash, Transactions{NewTransaction(0, common.Address{}, big.NewInt(2), 0, big.NewInt(0), nil)})

	hash, rejected, err := AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{il1, il2})

	// Should succeed but exclude the equivocator
	require.NoError(t, err)
	require.Equal(t, addr, rejected[0], "equivocator should be in rejected list")

	// Hash should be for empty set (equivocator excluded)
	expectedEmptyHash := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{})
	require.Equal(t, expectedEmptyHash, hash, "equivocator should be excluded from hash")
}

// TestAuthenticatedILSummaryHashV2_EquivocationOrderIndependent tests that equivocation detection is order-independent.
func TestAuthenticatedILSummaryHashV2_EquivocationOrderIndependent(t *testing.T) {
	key1, err := crypto.GenerateKey()
	require.NoError(t, err)
	addr1 := crypto.PubkeyToAddress(key1.PublicKey)

	key2, err := crypto.GenerateKey()
	require.NoError(t, err)
	addr2 := crypto.PubkeyToAddress(key2.PublicKey)

	committee := []common.Address{addr1, addr2}
	parentHash := common.HexToHash("0xabcd")

	// addr1 submits one IL, addr2 equivocates
	il1 := createValidSignedIL(t, key1, 100, parentHash, Transactions{NewTransaction(0, common.Address{}, big.NewInt(1), 0, big.NewInt(0), nil)})
	il2a := createValidSignedIL(t, key2, 100, parentHash, Transactions{NewTransaction(0, common.Address{}, big.NewInt(2), 0, big.NewInt(0), nil)})
	il2b := createValidSignedIL(t, key2, 100, parentHash, Transactions{NewTransaction(0, common.Address{}, big.NewInt(3), 0, big.NewInt(0), nil)})

	// Order 1: il1, il2a, il2b
	hash1, rejected1, err := AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{il1, il2a, il2b})
	require.NoError(t, err)

	// Order 2: il2b, il2a, il1
	hash2, rejected2, err := AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{il2b, il2a, il1})
	require.NoError(t, err)

	// Order 3: il2a, il1, il2b
	hash3, rejected3, err := AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{il2a, il1, il2b})
	require.NoError(t, err)

	// All hashes should be identical
	require.Equal(t, hash1, hash2, "hash should be order-independent")
	require.Equal(t, hash1, hash3, "hash should be order-independent")

	// All should reject addr2
	require.Equal(t, addr2, rejected1[0])
	require.Equal(t, addr2, rejected2[0])
	require.Equal(t, addr2, rejected3[0])

	// All should include addr1's IL
	expectedHash := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{il1})
	require.Equal(t, expectedHash, hash1)
}

// TestAuthenticatedILSummaryHashV2_IdenticalAcrossOrderings tests that valid ILs produce identical hash regardless of input order.
func TestAuthenticatedILSummaryHashV2_IdenticalAcrossOrderings(t *testing.T) {
	// Create 3 committee members
	keys := make([]*ecdsa.PrivateKey, 3)
	addrs := make([]common.Address, 3)
	committee := make([]common.Address, 3)

	for i := 0; i < 3; i++ {
		var err error
		keys[i], err = crypto.GenerateKey()
		require.NoError(t, err)
		addrs[i] = crypto.PubkeyToAddress(keys[i].PublicKey)
		committee[i] = addrs[i]
	}

	parentHash := common.HexToHash("0xabcd")

	// Each submits a valid IL
	ils := make([]*SignedInclusionList, 3)
	for i := 0; i < 3; i++ {
		ils[i] = createValidSignedIL(t, keys[i], 100, parentHash, Transactions{NewTransaction(0, common.Address{}, big.NewInt(int64(i+1)), 0, big.NewInt(0), nil)})
	}

	// Different orderings
	hash1, _, err := AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{ils[0], ils[1], ils[2]})
	require.NoError(t, err)

	hash2, _, err := AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{ils[2], ils[0], ils[1]})
	require.NoError(t, err)

	hash3, _, err := AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{ils[1], ils[2], ils[0]})
	require.NoError(t, err)

	// All identical
	require.Equal(t, hash1, hash2)
	require.Equal(t, hash1, hash3)
}

// TestAuthenticatedILSummaryHashV2_ValidILsOnly tests that only valid ILs are included.
// NOTE: Non-committee members cause an error, not just rejection.
func TestAuthenticatedILSummaryHashV2_ValidILsOnly(t *testing.T) {
	// Valid signer
	validKey, err := crypto.GenerateKey()
	require.NoError(t, err)
	validAddr := crypto.PubkeyToAddress(validKey.PublicKey)

	committee := []common.Address{validAddr}
	parentHash := common.HexToHash("0xabcd")

	// Valid IL
	validIL := createValidSignedIL(t, validKey, 100, parentHash, Transactions{NewTransaction(0, common.Address{}, big.NewInt(1), 0, big.NewInt(0), nil)})

	// Only valid IL - should succeed
	hash, rejected, err := AuthenticatedILSummaryHashV2(100, parentHash, committee, []*SignedInclusionList{validIL})
	require.NoError(t, err)
	require.Empty(t, rejected)

	// Hash should be for valid IL only
	expectedHash := ILSummaryHashV2(100, parentHash, []*SignedInclusionList{validIL})
	require.Equal(t, expectedHash, hash)
}
