package types

import "github.com/XinFinOrg/XDPoSChain/common"

type ForensicsInfo struct {
	HashPath        []string   `json:"hashPath"`
	QuorumCert      QuorumCert `json:"quorumCert"`
	SignerAddresses []string   `json:"signerAddresses"`
}

type ForensicsContent struct {
	DivergingBlockNumber uint64         `json:"divergingBlockNumber"`
	DivergingBlockHash   string         `json:"divergingBlockHash"`
	AcrossEpoch          bool           `json:"acrossEpoch"`
	SmallerRoundInfo     *ForensicsInfo `json:"smallerRoundInfo"`
	LargerRoundInfo      *ForensicsInfo `json:"largerRoundInfo"`
}

type VoteEquivocationContent struct {
	SmallerRoundVote *Vote          `json:"smallerRoundVote"`
	LargerRoundVote  *Vote          `json:"largerRoundVote"`
	Signer           common.Address `json:"signer"`
}

// CrossTypeEquivocationContent represents forensics evidence for cross-type equivocation
// where a validator voted both as Vote and VoteWithIL in the same round for different blocks.
type CrossTypeEquivocationContent struct {
	Signer           common.Address `json:"signer"`
	Round            Round          `json:"round"`
	VoteWithILBlock  common.Hash    `json:"voteWithILBlock"`
	RegularVoteBlock common.Hash    `json:"regularVoteBlock"`
}

// VoteWithILEquivocationContent represents forensics evidence for VoteWithIL-to-VoteWithIL equivocation
// where a validator sent conflicting VoteWithIL messages in the same round (different block or different IL).
type VoteWithILEquivocationContent struct {
	Signer              common.Address `json:"signer"`
	Round               Round          `json:"round"`
	FirstVoteWithILHash common.Hash    `json:"firstVoteWithILHash"` // Hash of the first VoteWithIL message
	SecondVoteWithILHash common.Hash   `json:"secondVoteWithILHash"` // Hash of the conflicting VoteWithIL message
	FirstBlockHash      common.Hash    `json:"firstBlockHash"`
	SecondBlockHash     common.Hash    `json:"secondBlockHash"`
	FirstILSummaryHash  common.Hash    `json:"firstILSummaryHash"`
	SecondILSummaryHash common.Hash    `json:"secondILSummaryHash"`
}

type ForensicProof struct {
	Id            string `json:"id"`
	ForensicsType string `json:"forensicsType"` // QC or VOTE
	Content       string `json:"content"`       // Json string of the forensics data
}

type ForensicsEvent struct {
	ForensicsProof *ForensicProof
}
