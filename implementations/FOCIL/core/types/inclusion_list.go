package types

import (
	"bytes"
	"fmt"
	"math/big"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/crypto"
	"github.com/XinFinOrg/XDPoSChain/rlp"
)

// InclusionList represents a FOCIL (EIP-7805) inclusion list.
// It specifies transactions that MUST be included in the next block.
type InclusionList struct {
	Round         Round           `json:"round"`
	Masternode    common.Address  `json:"masternode"`
	CommitteeRoot common.Hash     `json:"committeeRoot"`
	Transactions  Transactions    `json:"transactions"`
	ParentHash    common.Hash     `json:"parentHash"`
}

// SignedInclusionList is an InclusionList with a signature from the committee member.
type SignedInclusionList struct {
	Message   InclusionList `json:"message"`
	Signature Signature     `json:"signature"`
	signer    common.Address // field not exported, recovered during verification
}

// Hash returns the RLP hash of the signed inclusion list (message + signature).
func (sil *SignedInclusionList) Hash() common.Hash {
	return rlpHash(sil)
}

// GetSigner returns the recovered signer address.
// Only valid after verification has recovered the signer.
func (sil *SignedInclusionList) GetSigner() common.Address {
	return sil.signer
}

// SetSigner sets the recovered signer address.
func (sil *SignedInclusionList) SetSigner(signer common.Address) {
	sil.signer = signer
}

// PoolKey returns the pool key for the IL pool.
// Format: round_parentHash
func (sil *SignedInclusionList) PoolKey() string {
	return fmt.Sprintf("%d_%s", sil.Message.Round, sil.Message.ParentHash.Hex())
}

// DeepCopy creates a deep copy of the SignedInclusionList.
func (sil *SignedInclusionList) DeepCopy() interface{} {
	cpy := &SignedInclusionList{
		Message:   sil.Message,
		Signature: make(Signature, len(sil.Signature)),
		signer:    sil.signer,
	}
	copy(cpy.Signature, sil.Signature)
	if sil.Message.Transactions != nil {
		cpy.Message.Transactions = make(Transactions, len(sil.Message.Transactions))
		copy(cpy.Message.Transactions, sil.Message.Transactions)
	}
	return cpy
}

// InclusionListForSign is the pre-image used for signing/verifying an inclusion list.
type InclusionListForSign struct {
	Transactions Transactions   `json:"transactions"`
	Round        Round          `json:"round"`
	ParentHash   common.Hash    `json:"parentHash"`
	Masternode   common.Address `json:"masternode"`
}

// InclusionListSigHash computes the EIP-191 signature hash for an inclusion list.
func InclusionListSigHash(forSign *InclusionListForSign) common.Hash {
	return rlpHash(forSign)
}

// VoteWithILForSign is the pre-image used for signing/verifying a VoteWithIL.
type VoteWithILForSign struct {
	ProposedBlockInfo *BlockInfo  `json:"proposedBlockInfo"`
	GapNumber         uint64      `json:"gapNumber"`
	ILSummaryHash     common.Hash `json:"ilSummaryHash"`
}

// VoteWithILSigHash computes the EIP-191 signature hash for a VoteWithIL.
func VoteWithILSigHash(forSign *VoteWithILForSign) common.Hash {
	return rlpHash(forSign)
}

// Hash returns the RLP hash of the inclusion list message.
func (il *InclusionList) Hash() common.Hash {
	return rlpHash(il)
}

// ILCommitment represents a single IL entry in the canonical commitment.
// It binds a signer's identity to their IL content hash.
type ILCommitment struct {
	Signer      common.Address `json:"signer"       gencodec:"required"`
	ContentHash common.Hash    `json:"contentHash"  gencodec:"required"`
}

// AuthenticatedILSummaryHashV2 computes the canonical hash for a set of inclusion lists
// with full signature authentication.
//
// Authentication steps for each IL:
//  1. Verify ECDSA signature validity
//  2. Verify recovered signer matches Message.Masternode
//  3. Verify Message.Round matches expected round
//  4. Verify Message.ParentHash matches expected parent
//  5. Verify signer is in the committee
//
// Equivocation handling:
//  - Same signer, different content = equivocation
//  - All ILs from equivocators are EXCLUDED from the commitment
//
// Returns:
//  - Hash of valid ILs only
//  - List of rejected signers (equivocators or invalid)
//  - Error if any IL fails authentication
func AuthenticatedILSummaryHashV2(
	round Round,
	parentHash common.Hash,
	committee []common.Address,
	lists []*SignedInclusionList,
) (common.Hash, []common.Address, error) {
	if len(lists) == 0 {
		return ILSummaryHashV2(round, parentHash, nil), nil, nil
	}

	// Build committee lookup
	committeeSet := make(map[common.Address]struct{})
	for _, addr := range committee {
		committeeSet[addr] = struct{}{}
	}

	// Authentication and validation
	type validatedIL struct {
		signer common.Address
		hash   common.Hash
		il     *SignedInclusionList
	}

	validated := make([]validatedIL, 0, len(lists))
	rejected := make([]common.Address, 0)

	for i, il := range lists {
		if il == nil {
			return common.Hash{}, nil, fmt.Errorf("IL %d is nil", i)
		}

		// 1. Verify ECDSA signature
		msgHash := il.Message.Hash()
		if len(il.Signature) != 65 {
			return common.Hash{}, nil, fmt.Errorf("IL %d: invalid signature length %d", i, len(il.Signature))
		}

		pubkey, err := crypto.Ecrecover(msgHash.Bytes(), il.Signature)
		if err != nil {
			return common.Hash{}, nil, fmt.Errorf("IL %d: signature recovery failed: %w", i, err)
		}
		recoveredAddr := common.BytesToAddress(crypto.Keccak256(pubkey[1:])[12:])

		// 2. Verify signer identity
		if recoveredAddr != il.Message.Masternode {
			return common.Hash{}, nil, fmt.Errorf("IL %d: forged signer identity: claimed %s, recovered %s",
				i, il.Message.Masternode.Hex(), recoveredAddr.Hex())
		}

		// 3. Verify round
		if il.Message.Round != round {
			return common.Hash{}, nil, fmt.Errorf("IL %d: wrong round: got %d, want %d", i, il.Message.Round, round)
		}

		// 4. Verify parent hash
		if il.Message.ParentHash != parentHash {
			return common.Hash{}, nil, fmt.Errorf("IL %d: wrong parent hash: got %s, want %s",
				i, il.Message.ParentHash.Hex(), parentHash.Hex())
		}

		// 5. Verify committee membership
		if _, inCommittee := committeeSet[recoveredAddr]; !inCommittee {
			return common.Hash{}, nil, fmt.Errorf("IL %d: signer %s not in committee", i, recoveredAddr.Hex())
		}

		validated = append(validated, validatedIL{
			signer: recoveredAddr,
			hash:   il.Message.Hash(),
			il:     il,
		})
	}

	// Detect equivocation (order-independent)
	signerToHash := make(map[common.Address]common.Hash)
	equivocators := make(map[common.Address]struct{})

	for _, v := range validated {
		if existing, exists := signerToHash[v.signer]; exists {
			if existing != v.hash {
				equivocators[v.signer] = struct{}{}
			}
		} else {
			signerToHash[v.signer] = v.hash
		}
	}

	// Build final list (excluding equivocators)
	finalILs := make([]*SignedInclusionList, 0, len(validated))
	for _, v := range validated {
		if _, isEquivocator := equivocators[v.signer]; !isEquivocator {
			finalILs = append(finalILs, v.il)
		}
	}

	// Build rejected list
	for addr := range equivocators {
		rejected = append(rejected, addr)
	}

	// Compute hash
	hash := ILSummaryHashV2(round, parentHash, finalILs)

	return hash, rejected, nil
}

// ILSummaryHashV2 computes the canonical hash for a set of inclusion lists.
// This version explicitly binds signer identity and handles equivocation.
//
//   - Commits to SET of (signer, content_hash) pairs
//   - Commits to round number (prevents cross-round replay)
//   - Commits to parent hash (binds to chain state)
//   - Excludes equivocators (same signer, different content)
//   - Deduplicates identical submissions (same signer, same content)
//
// Hash = Keccak256("ILSUMMARY_V2" || RLP(round, parentHash, sorted_commitments))
func ILSummaryHashV2(round Round, parentHash common.Hash, lists []*SignedInclusionList) common.Hash {
	if len(lists) == 0 {
		return common.Hash{}
	}

	// Group by signer, detect equivocation
	signerToHash := make(map[common.Address]common.Hash)
	equivocators := make(map[common.Address]struct{})

	for _, il := range lists {
		if il == nil {
			continue
		}
		signer := il.Message.Masternode
		contentHash := il.Message.Hash()

		if existing, exists := signerToHash[signer]; exists {
			if existing != contentHash {
				// Equivocation detected: exclude this signer entirely
				equivocators[signer] = struct{}{}
			}
			// Same content = duplicate, ignore
		} else {
			signerToHash[signer] = contentHash
		}
	}

	// Build commitment list (excluding equivocators)
	commitments := make([]ILCommitment, 0, len(signerToHash))
	for signer, hash := range signerToHash {
		if _, isEquivocator := equivocators[signer]; isEquivocator {
			continue
		}
		commitments = append(commitments, ILCommitment{
			Signer:      signer,
			ContentHash: hash,
		})
	}

	if len(commitments) == 0 {
		return common.Hash{}
	}

	// Sort by signer address for canonical ordering
	sortILCommitments(commitments)

	// Domain-separated hash with round and parent binding
	return rlpHash(struct {
		Domain string
		Round  Round
		Parent common.Hash
		ILs    []ILCommitment
	}{
		Domain: "ILSUMMARY_V2",
		Round:  round,
		Parent: parentHash,
		ILs:    commitments,
	})
}

// sortILCommitments sorts by signer address in ascending byte-lexicographic order.
func sortILCommitments(commitments []ILCommitment) {
	for i := 1; i < len(commitments); i++ {
		for j := i; j > 0 && bytes.Compare(commitments[j].Signer[:], commitments[j-1].Signer[:]) < 0; j-- {
			commitments[j], commitments[j-1] = commitments[j-1], commitments[j]
		}
	}
}

// ILSummaryHash computes the canonical hash for a set of inclusion lists.
// This is used for QC-bound IL commitments.
// The hash is computed as: Keccak256("ILSUMMARY_V1" || RLP([sorted unique IL content hashes]))
//
// Properties:
// - Canonical: hashes are sorted by byte comparison, duplicates removed
// - Deterministic: same set of ILs produces same hash regardless of input order
// - Domain separated: "ILSUMMARY_V1" prefix prevents cross-protocol collision
// - Content-bound: hashes IL content (not signatures), so valid re-signatures don't change hash
//
// DEPRECATED: Use ILSummaryHashV2 for production, which includes signer authentication.
func ILSummaryHash(lists []*SignedInclusionList) common.Hash {
	if len(lists) == 0 {
		return common.Hash{}
	}

	// Collect unique content hashes (deduplication)
	seen := make(map[common.Hash]struct{})
	uniqueHashes := make([]common.Hash, 0, len(lists))
	for _, il := range lists {
		if il == nil {
			continue
		}
		h := il.Message.Hash()
		if _, exists := seen[h]; !exists {
			seen[h] = struct{}{}
			uniqueHashes = append(uniqueHashes, h)
		}
	}

	if len(uniqueHashes) == 0 {
		return common.Hash{}
	}

	// Sort by byte comparison (not Hex string)
	sortHashesByBytes(uniqueHashes)

	// Domain-separated hash
	return rlpHash(struct {
		Domain string
		Hashes []common.Hash
	}{
		Domain: "ILSUMMARY_V1",
		Hashes: uniqueHashes,
	})
}

// sortHashesByBytes sorts hashes in ascending byte-lexicographic order.
func sortHashesByBytes(hashes []common.Hash) {
	for i := 1; i < len(hashes); i++ {
		for j := i; j > 0 && bytes.Compare(hashes[j][:], hashes[j-1][:]) < 0; j-- {
			hashes[j], hashes[j-1] = hashes[j-1], hashes[j]
		}
	}
}

// VoteWithIL extends Vote with an IL summary hash for FOCIL-active rounds.
// This is a SEPARATE type to preserve RLP compatibility of existing Vote.
type VoteWithIL struct {
	Vote
	ILSummaryHash common.Hash `json:"ilSummaryHash"`
}

// DeepCopy creates a deep copy of VoteWithIL.
func (v *VoteWithIL) DeepCopy() interface{} {
	voteCopy := v.Vote.DeepCopy().(*Vote)
	return &VoteWithIL{
		Vote:          *voteCopy,
		ILSummaryHash: v.ILSummaryHash,
	}
}

// Hash returns the RLP hash of the vote with IL.
func (v *VoteWithIL) Hash() common.Hash {
	return rlpHash(v)
}

// QuorumCertWithIL extends QuorumCert with an IL summary hash for FOCIL-active rounds.
// This is a SEPARATE type to preserve RLP compatibility of existing QuorumCert.
type QuorumCertWithIL struct {
	QuorumCert
	ILSummaryHash common.Hash `json:"ilSummaryHash"`
}

// DeepCopy creates a deep copy of QuorumCertWithIL.
func (qc *QuorumCertWithIL) DeepCopy() interface{} {
	var proposedBlockInfoCopy *BlockInfo
	if qc.ProposedBlockInfo != nil {
		proposedBlockInfoCopy = &BlockInfo{
			Hash:   qc.ProposedBlockInfo.Hash,
			Round:  qc.ProposedBlockInfo.Round,
			Number: new(big.Int).Set(qc.ProposedBlockInfo.Number),
		}
	}
	sigsCopy := make([]Signature, len(qc.Signatures))
	for i, sig := range qc.Signatures {
		sigsCopy[i] = sig.DeepCopy().(Signature)
	}
	return &QuorumCertWithIL{
		QuorumCert: QuorumCert{
			ProposedBlockInfo: proposedBlockInfoCopy,
			Signatures:        sigsCopy,
			GapNumber:         qc.GapNumber,
		},
		ILSummaryHash: qc.ILSummaryHash,
	}
}

// Hash returns the RLP hash of the QC with IL.
func (qc *QuorumCertWithIL) Hash() common.Hash {
	return rlpHash(qc)
}

// ExtraFields_v3 represents FOCIL-enabled extra fields for XDPoS v2 blocks.
// Uses version byte 3 to distinguish from v2.
type ExtraFields_v3 struct {
	Round      Round
	QuorumCert *QuorumCertWithIL
}

// EncodeToBytes encodes ExtraFields_v3 with version byte 3.
func (e *ExtraFields_v3) EncodeToBytes() ([]byte, error) {
	bytes, err := rlp.EncodeToBytes(e)
	if err != nil {
		return nil, err
	}
	versionByte := []byte{3}
	return append(versionByte, bytes...), nil
}

// DecodeBytesExtraFields_v3 decodes bytes into ExtraFields_v3.
// Expects version byte 3 followed by RLP data.
func DecodeBytesExtraFields_v3(bytes []byte) (*ExtraFields_v3, error) {
	if len(bytes) < 1 {
		return nil, fmt.Errorf("empty extra fields bytes")
	}
	if bytes[0] != 3 {
		return nil, fmt.Errorf("invalid version byte for v3 extra fields: %d", bytes[0])
	}
	var ef ExtraFields_v3
	err := rlp.DecodeBytes(bytes[1:], &ef)
	if err != nil {
		return nil, err
	}
	return &ef, nil
}

// ILCommitteeInfo represents the committee for a given round.
type ILCommitteeInfo struct {
	Round     Round             `json:"round"`
	Members   []common.Address  `json:"members"`
	Threshold int               `json:"threshold"`
}

// ILRoundConfig holds FOCIL configuration.
type ILRoundConfig struct {
	// FOCILRound is the round at which FOCIL activates. nil = disabled.
	FOCILRound *big.Int `json:"focilRound"`
	// CommitteeSize is the number of committee members (default 16).
	CommitteeSize int `json:"committeeSize"`
	// ViewFreezeOffset is the offset from round start to freeze IL collection.
	ViewFreezeOffset uint64 `json:"viewFreezeOffset"`
}

// IsFOCILActive checks if FOCIL is active for the given round.
func (cfg *ILRoundConfig) IsFOCILActive(round Round) bool {
	if cfg.FOCILRound == nil {
		return false
	}
	return big.NewInt(int64(round)).Cmp(cfg.FOCILRound) >= 0
}
