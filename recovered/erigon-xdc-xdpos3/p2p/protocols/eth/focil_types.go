// Copyright 2026 XDC Network
// FOCIL (EIP-7805) wire types for XDPoS 3.0 / xdpos3 protocol (version 101).
//
// WIRE-PARITY: These types MUST RLP-encode to the exact same byte sequence as
// the corresponding types in XDPoSChain (geth) so cross-client FOCIL messages
// decode correctly. Reference:
//
//   - core/types/inclusion_list.go: SignedInclusionList, InclusionList, VoteWithIL
//   - core/types/consensus_v2.go:   Vote, BlockInfo
//
// Where Erigon's BFTVote already defines a custom RLP codec matching legacy
// Vote ([[Hash,Round,Number],Sig,Gap]), BFTVoteWithIL nests that exact shape
// as its first field and appends ILSummaryHash — matching geth's VoteWithIL
// struct embedding.

package eth

import (
	"fmt"
	"io"

	"github.com/erigontech/erigon/common"
	"github.com/erigontech/erigon/common/crypto"
	"github.com/erigontech/erigon/execution/rlp"
	"github.com/erigontech/erigon/execution/types"
)

// BFTInclusionList is the Erigon wire format for FOCIL (EIP-7805) inclusion
// lists. Mirrors geth core/types.InclusionList field-for-field.
//
// WIRE SHAPE (matches geth exactly):
//
//	[ Round, Masternode, CommitteeRoot, Transactions, ParentHash ]
//
// The field order here is the geth field order — DO NOT reorder.
type BFTInclusionList struct {
	Round         uint64            `json:"round"`
	Masternode    common.Address    `json:"masternode"`
	CommitteeRoot common.Hash       `json:"committeeRoot"`
	Transactions  types.Transactions `json:"transactions"`
	ParentHash    common.Hash       `json:"parentHash"`
}

// BFTSignedInclusionList is an InclusionList plus a signature from the
// committee member. Mirrors geth core/types.SignedInclusionList.
//
// WIRE SHAPE:
//
//	[ Message(InclusionList), Signature ]
//
// The unexported `signer` field in geth is skipped by RLP (lowercase).
// We do NOT model signer here — recovery happens in the consensus engine.
type BFTSignedInclusionList struct {
	Message   BFTInclusionList `json:"message"`
	Signature []byte           `json:"signature"`
}

// Hash returns the RLP hash of the signed inclusion list (message + signature).
// Mirrors geth SignedInclusionList.Hash().
func (sil *BFTSignedInclusionList) Hash() common.Hash {
	return rlpHash(sil)
}

// PoolKey returns the pool key for the IL pool.
// Mirrors geth SignedInclusionList.PoolKey().
func (sil *BFTSignedInclusionList) PoolKey() string {
	return fmt.Sprintf("%d_%s", sil.Message.Round, sil.Message.ParentHash.Hex())
}

// BFTVoteWithIL is the Erigon wire format for FOCIL votes. Mirrors geth
// core/types.VoteWithIL which embeds Vote and adds ILSummaryHash.
//
// WIRE SHAPE (matches geth exactly):
//
//	[ Vote([[Hash,Round,Number],Sig,Gap]), ILSummaryHash ]
//
// The nested Vote shape MUST byte-match Erigon's existing BFTVote custom
// codec, which itself byte-matches legacy XDPoSChain Vote. We reuse
// BFTVote.EncodeRLP/DecodeRLP for the nested segment to guarantee parity.
type BFTVoteWithIL struct {
	Vote          BFTVote     `json:"vote"`
	ILSummaryHash common.Hash `json:"ilSummaryHash"`
}

// EncodeRLP emits the geth-compatible VoteWithIL wire shape.
func (v *BFTVoteWithIL) EncodeRLP(w io.Writer) error {
	// Match geth struct{Vote; ILSummaryHash} — Vote encodes via its own
	// custom codec ([[Hash,Round,Number],Sig,Gap]), then the hash.
	voteBytes, err := rlp.EncodeToBytes(&v.Vote)
	if err != nil {
		return fmt.Errorf("encode nested vote: %w", err)
	}
	return rlp.Encode(w, []interface{}{
		// Re-encode the already-encoded vote as a raw RLP value so the
		// nested list structure is preserved (not re-wrapped as a string).
		rlp.RawValue(voteBytes),
		v.ILSummaryHash,
	})
}

// DecodeRLP parses the geth-compatible VoteWithIL wire shape.
func (v *BFTVoteWithIL) DecodeRLP(s *rlp.Stream) error {
	var dec struct {
		Vote          rlp.RawValue
		ILSummaryHash common.Hash
	}
	if err := s.Decode(&dec); err != nil {
		return err
	}
	if err := rlp.DecodeBytes(dec.Vote, &v.Vote); err != nil {
		return fmt.Errorf("decode nested vote: %w", err)
	}
	v.ILSummaryHash = dec.ILSummaryHash
	return nil
}

// Hash returns the RLP hash of the vote with IL.
// Mirrors geth VoteWithIL.Hash().
func (v *BFTVoteWithIL) Hash() common.Hash {
	return rlpHash(v)
}

// rlpHash is a local helper matching geth core/types.rlpHash.
// Defined here to avoid pulling in execution/types hashing internals.
func rlpHash(x interface{}) (h common.Hash) {
	hw := crypto.NewKeccakState()
	rlp.Encode(hw, x)
	hw.Read(h[:]) //nolint:errcheck
	crypto.ReturnToPool(hw)
	return h
}
