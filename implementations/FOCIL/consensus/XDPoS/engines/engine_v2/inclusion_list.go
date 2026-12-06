package engine_v2

import (
	"bytes"
	"fmt"
	"math/big"
	"sort"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/core/types"
	"github.com/XinFinOrg/XDPoSChain/crypto"
)

const (
	// DefaultCommitteeSize is the default FOCIL committee size
	DefaultCommitteeSize = 16
	// DomainSeparator for committee seed computation
	CommitteeSeedDomain = "XDPoS_FOCIL_COMMITTEE_V1"
)

// CommitteeSelectionError represents committee selection failures
type CommitteeSelectionError struct {
	Reason string
	Round  types.Round
}

func (e *CommitteeSelectionError) Error() string {
	return fmt.Sprintf("committee selection failed at round %d: %s", e.Round, e.Reason)
}

// CanonicalTimeoutCert returns a canonicalized version of the timeout certificate.
// The canonical form has signatures sorted by recovered signer address.
// This ensures all honest validators derive the same seed from the same TC,
// regardless of the order in which signatures were received.
//
// CRITICAL: This function MUST be called before using TC signatures for seed derivation.
func CanonicalTimeoutCert(tc *types.TimeoutCert) (*types.TimeoutCert, error) {
	if tc == nil {
		return nil, fmt.Errorf("timeout cert is nil")
	}

	if len(tc.Signatures) == 0 {
		return nil, fmt.Errorf("timeout cert has no signatures")
	}

	// Recover signer addresses for all signatures
	type sigWithSigner struct {
		sig    types.Signature
		signer common.Address
	}

	pairs := make([]sigWithSigner, len(tc.Signatures))
	for i, sig := range tc.Signatures {
		// Recover signer from signature
		// The signed hash is computed from TC.Round and TC.GapNumber
		signedHash := timeoutCertSignedHash(tc.Round, tc.GapNumber)
		pubkey, err := crypto.Ecrecover(signedHash.Bytes(), sig)
		if err != nil {
			return nil, fmt.Errorf("failed to recover signer from signature %d: %w", i, err)
		}
		signer := common.BytesToAddress(crypto.Keccak256(pubkey[1:])[12:])
		pairs[i] = sigWithSigner{sig: sig, signer: signer}
	}

	// Sort by signer address (ascending byte-lexicographic)
	sort.Slice(pairs, func(i, j int) bool {
		return bytes.Compare(pairs[i].signer[:], pairs[j].signer[:]) < 0
	})

	// Extract sorted signatures
	sortedSigs := make([]types.Signature, len(pairs))
	for i, pair := range pairs {
		sortedSigs[i] = pair.sig
	}

	return &types.TimeoutCert{
		Round:      tc.Round,
		Signatures: sortedSigs,
		GapNumber:  tc.GapNumber,
	}, nil
}

// timeoutCertSignedHash computes the hash that validators sign for a timeout certificate.
// This matches the existing XDPoS v2 timeout signing logic.
func timeoutCertSignedHash(round types.Round, gapNumber uint64) common.Hash {
	return crypto.Keccak256Hash([]byte(fmt.Sprintf("timeout:%d:%d", round, gapNumber)))
}

// GetCommitteeSeed computes the randomness seed for committee selection.
//
// Randomness Source (CORRECTED with chain context binding):
//   Seed(R) = Keccak256(Domain || ChainID || Epoch || ParentHash || sig_{R-1}[0:32] || sig_{R-2}[0:32] || R)
//
// Where:
//   - Domain is "XDPoS_FOCIL_COMMITTEE_V1"
//   - ChainID is the blockchain identifier
//   - Epoch is the current epoch number
//   - ParentHash is the hash of the parent block
//   - sig_{R-1} is the proposer signature from block at round R-1 (R component only)
//   - sig_{R-2} is the proposer signature from block at round R-2 (R component only)
//   - R is the round number
//
// Properties:
//   - Unpredictable: ECDSA signature without knowledge of private key
//   - Verifiable: All validators can compute from published block headers
//   - Manipulation-resistant: Proposer cannot influence future committees
//   - Malleability-immune: Uses R only, not affected by S component changes
//   - Chain-bound: ChainID, Epoch, ParentHash prevent replay attacks
//
// Args:
//   - chainID: The blockchain identifier
//   - epoch: The current epoch number
//   - round: The round for which to select committee
//   - parentHeader: The block header at round R-1 (may be nil if timeout)
//   - grandParentHeader: The block header at round R-2 (may be nil)
//   - timeoutCert: The timeout certificate for round R-1 (used if parentHeader is nil)
//
// Returns:
//   - common.Hash: The 32-byte randomness seed
//   - error: If insufficient randomness sources available
func GetCommitteeSeed(
	chainID *big.Int,
	epoch uint64,
	round types.Round,
	parentHeader *types.Header,
	grandParentHeader *types.Header,
	timeoutCert *types.TimeoutCert,
) (common.Hash, error) {
	if round < 2 {
		return common.Hash{}, &CommitteeSelectionError{
			Reason: "round must be >= 2 for committee selection (need at least 2 blocks of history)",
			Round:  round,
		}
	}

	var sigR1, sigR2 []byte
	var parentHash common.Hash

	// Get signature from round R-1 and parent hash
	if parentHeader != nil {
		parentHash = parentHeader.Hash()
		sig, err := extractProposerSignature(parentHeader)
		if err != nil {
			return common.Hash{}, fmt.Errorf("failed to extract R-1 proposer signature: %w", err)
		}
		sigR1 = sig
	} else if timeoutCert != nil && len(timeoutCert.Signatures) > 0 {
		// Fallback: use canonicalized timeout signatures for R-1
		canonicalTC, err := CanonicalTimeoutCert(timeoutCert)
		if err != nil {
			return common.Hash{}, fmt.Errorf("failed to canonicalize timeout cert: %w", err)
		}
		sigR1 = canonicalTC.Signatures[0][0:32]
	} else {
		return common.Hash{}, &CommitteeSelectionError{
			Reason: "insufficient randomness: no signature available for round R-1",
			Round:  round,
		}
	}

	// Get signature from round R-2
	if grandParentHeader != nil {
		sig, err := extractProposerSignature(grandParentHeader)
		if err != nil {
			return common.Hash{}, fmt.Errorf("failed to extract R-2 proposer signature: %w", err)
		}
		sigR2 = sig
	} else if timeoutCert != nil && len(timeoutCert.Signatures) > 1 {
		canonicalTC, err := CanonicalTimeoutCert(timeoutCert)
		if err != nil {
			return common.Hash{}, fmt.Errorf("failed to canonicalize timeout cert: %w", err)
		}
		sigR2 = canonicalTC.Signatures[1%len(canonicalTC.Signatures)][0:32]
	} else {
		return common.Hash{}, &CommitteeSelectionError{
			Reason: "insufficient randomness: no signature available for round R-2",
			Round:  round,
		}
	}

	// Compute seed with domain separation and chain context
	roundBytes := new(big.Int).SetUint64(uint64(round)).Bytes()
	epochBytes := new(big.Int).SetUint64(epoch).Bytes()

	data := make([]byte, 0, len(CommitteeSeedDomain)+96+len(roundBytes))
	data = append(data, []byte(CommitteeSeedDomain)...)
	data = append(data, chainID.Bytes()...)
	data = append(data, epochBytes...)
	data = append(data, parentHash.Bytes()...)
	data = append(data, sigR1...)
	data = append(data, sigR2...)
	data = append(data, roundBytes...)

	return crypto.Keccak256Hash(data), nil
}

// GetILCommittee selects the FOCIL committee for a given round using
// deterministic Fisher-Yates shuffle seeded by GetCommitteeSeed.
//
// Algorithm:
//  1. Deduplicate and canonically sort validators
//  2. Compute seed from block signatures
//  3. Fisher-Yates shuffle with seed-derived randomness
//  4. Select first `committeeSize` members
//  5. Sort committee for canonical output
//
// Properties:
//   - Deterministic: Same seed + validator set = same committee
//   - Unpredictable: Seed depends on signatures, unknown before block production
//   - Unbiased: Fisher-Yates with rejection sampling gives uniform permutation
//   - No duplicates: Each validator selected at most once
//
// Args:
//   - round: The round for committee selection
//   - validators: Set of eligible masternode addresses (will be deduplicated)
//   - committeeSize: Desired committee size (default 16)
//   - parentHeader: Block at round R-1
//   - grandParentHeader: Block at round R-2
//   - timeoutCert: TC for round R-1 (if timeout occurred)
//
// Returns:
//   - []common.Address: Selected committee members (sorted for canonical output)
//   - error: If selection fails
func GetILCommittee(
	round types.Round,
	validators []common.Address,
	committeeSize int,
	chainID *big.Int,
	epoch uint64,
	parentHeader *types.Header,
	grandParentHeader *types.Header,
	timeoutCert *types.TimeoutCert,
) ([]common.Address, error) {
	// Validate inputs
	if len(validators) == 0 {
		return nil, &CommitteeSelectionError{
			Reason: "empty validator set",
			Round:  round,
		}
	}

	if committeeSize <= 0 {
		committeeSize = DefaultCommitteeSize
	}

	// Deduplicate validators to prevent input manipulation
	validators = deduplicateValidators(validators)

	if len(validators) < committeeSize {
		// Not enough validators: use all of them
		committeeSize = len(validators)
	}

	// Step 1: Compute randomness seed with proper chain context
	seed, err := GetCommitteeSeed(chainID, epoch, round, parentHeader, grandParentHeader, timeoutCert)
	if err != nil {
		return nil, err
	}

	// Step 2: Create canonical validator ordering (sorted by address)
	canonicalValidators := make([]common.Address, len(validators))
	copy(canonicalValidators, validators)
	sortAddresses(canonicalValidators)

	// Step 3: Fisher-Yates shuffle with unbiased seed-derived randomness
	shuffled := fisherYatesShuffle(canonicalValidators, seed)

	// Step 4: Select first committeeSize members
	committee := make([]common.Address, committeeSize)
	copy(committee, shuffled[:committeeSize])

	// Step 5: Sort committee for canonical output (ease of comparison)
	sortAddresses(committee)

	return committee, nil
}

// deduplicateValidators removes duplicate addresses from the validator set.
// This prevents input manipulation through duplicate entries.
func deduplicateValidators(validators []common.Address) []common.Address {
	seen := make(map[common.Address]struct{})
	unique := make([]common.Address, 0, len(validators))
	for _, v := range validators {
		if _, exists := seen[v]; !exists {
			seen[v] = struct{}{}
			unique = append(unique, v)
		}
	}
	return unique
}

// VerifyILCommittee verifies that a given committee is valid for a round.
// This allows validators to independently verify the proposer's committee selection.
func VerifyILCommittee(
	round types.Round,
	claimedCommittee []common.Address,
	validators []common.Address,
	committeeSize int,
	chainID *big.Int,
	epoch uint64,
	parentHeader *types.Header,
	grandParentHeader *types.Header,
	timeoutCert *types.TimeoutCert,
) error {
	expectedCommittee, err := GetILCommittee(round, validators, committeeSize, chainID, epoch, parentHeader, grandParentHeader, timeoutCert)
	if err != nil {
		return err
	}

	if len(claimedCommittee) != len(expectedCommittee) {
		return &CommitteeSelectionError{
			Reason: fmt.Sprintf("committee size mismatch: expected %d, got %d", len(expectedCommittee), len(claimedCommittee)),
			Round:  round,
		}
	}

	// Compare as sets (order-independent)
	claimedSet := make(map[common.Address]struct{})
	for _, addr := range claimedCommittee {
		claimedSet[addr] = struct{}{}
	}

	expectedSet := make(map[common.Address]struct{})
	for _, addr := range expectedCommittee {
		expectedSet[addr] = struct{}{}
	}

	if len(claimedSet) != len(expectedSet) {
		return &CommitteeSelectionError{
			Reason: "committee has duplicate members",
			Round:  round,
		}
	}

	for addr := range claimedSet {
		if _, exists := expectedSet[addr]; !exists {
			return &CommitteeSelectionError{
				Reason: fmt.Sprintf("unexpected committee member: %s", addr.Hex()),
				Round:  round,
			}
		}
	}

	return nil
}

// fisherYatesShuffle performs a deterministic Fisher-Yates shuffle
// using seed-derived pseudo-random numbers.
//
// The shuffle is deterministic: same seed + same input = same output.
// Uses Keccak256(seed || counter) as PRG.
func fisherYatesShuffle(validators []common.Address, seed common.Hash) []common.Address {
	result := make([]common.Address, len(validators))
	copy(result, validators)

	n := len(result)
	for i := n - 1; i > 0; i-- {
		// Generate deterministic randomness for this swap
		// j must be in [0, i]
		j := seededRandomIndex(seed, uint64(i), uint64(i))

		// Swap
		result[i], result[j] = result[j], result[i]
	}

	return result
}

// seededRandomIndex generates a deterministic random index in [0, max]
// using seed and counter.
//
// Uses rejection sampling to eliminate modulo bias:
// - Computes idx = Keccak256(seed || counter) as uint64
// - Rejects idx if idx >= floor(2^64 / (max+1)) * (max+1)
// - This ensures uniform distribution over [0, max]
func seededRandomIndex(seed common.Hash, counter uint64, max uint64) uint64 {
	// PRG: Keccak256(seed || counter)
	data := make([]byte, 40) // 32 (seed) + 8 (counter)
	copy(data[:32], seed[:])

	// Encode counter as big-endian
	for i := 0; i < 8; i++ {
		data[32+i] = byte(counter >> (56 - 8*i))
	}

	hash := crypto.Keccak256Hash(data)

	// Use first 8 bytes as uint64
	var idx uint64
	for i := 0; i < 8; i++ {
		idx = (idx << 8) | uint64(hash[i])
	}

	// Rejection sampling to eliminate modulo bias
	// Find largest multiple of (max+1) that fits in uint64
	n := ^uint64(0) / (max + 1)
	limit := n * (max + 1)

	if idx >= limit {
		// Reject and re-hash with different counter
		// This is extremely rare (probability < (max+1)/2^64)
		return seededRandomIndex(seed, counter+0x100000000, max)
	}

	return idx % (max + 1)
}

// sortAddresses sorts addresses in ascending byte-lexicographic order.
func sortAddresses(addrs []common.Address) {
	for i := 1; i < len(addrs); i++ {
		for j := i; j > 0 && bytes.Compare(addrs[j][:], addrs[j-1][:]) < 0; j-- {
			addrs[j], addrs[j-1] = addrs[j-1], addrs[j]
		}
	}
}

// extractProposerSignature extracts the proposer signature from a block header.
// In XDPoS v2, the proposer signature is stored in header.Validator (the seal).
//
// XDPoS v2 Header Structure:
//   - header.Extra: [version:1][RLP(ExtraFields_v2)] — consensus metadata
//   - header.Validator: [signature:65] — proposer's ECDSA signature
//
// The signature is the ECDSA signature of sigHash(header) by the proposer.
// It must be exactly 65 bytes. We do NOT accept malformed or short signatures.
//
// For seed derivation, we use bytes [0:32] of the signature.
// This is the R component of the ECDSA signature, which is uniformly random.
func extractProposerSignature(header *types.Header) ([]byte, error) {
	if header == nil {
		return nil, fmt.Errorf("header is nil")
	}

	// XDPoS v2 stores proposer signature in header.Validator
	if len(header.Validator) == 0 {
		return nil, fmt.Errorf("header.Validator is empty")
	}

	// STRICT VALIDATION: Must be exactly 65 bytes
	if len(header.Validator) != 65 {
		return nil, fmt.Errorf("invalid proposer signature length %d, want 65", len(header.Validator))
	}

	// Return bytes [0:32] for seed derivation
	// These are the R component of the ECDSA signature
	sig := make([]byte, 32)
	copy(sig, header.Validator[0:32])
	return sig, nil
}

// GetCommitteeThreshold returns the minimum number of committee members
// required for IL formation (e.g., 2/3 of committee).
func GetCommitteeThreshold(committeeSize int) int {
	// Standard BFT threshold: ceil(2n/3)
	return (2*committeeSize + 2) / 3
}

// IsCommitteeMember checks if an address is in the committee.
func IsCommitteeMember(committee []common.Address, addr common.Address) bool {
	for _, member := range committee {
		if member == addr {
			return true
		}
	}
	return false
}
