package engine_v2

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/consensus"
	"github.com/XinFinOrg/XDPoSChain/consensus/XDPoS/utils"
	"github.com/XinFinOrg/XDPoSChain/core/types"
	"github.com/XinFinOrg/XDPoSChain/log"
)

/*
VoteWithIL workflow — Phase D implementation

This file implements the complete VoteWithIL quorum path:
1. Collect valid VoteWithIL messages
2. Verify signer eligibility and signatures
3. Enforce unique signers and quorum threshold
4. Generate QuorumCertWithIL
5. Verify the QC independently
6. Integrate QC processing into the existing XDPoS v2 consensus flow
*/

// voteWithILHandler is the consensus entry point for processing VoteWithIL messages.
// It collects votes, checks for equivocation, and triggers QC generation when threshold is reached.
func (x *XDPoS_v2) voteWithILHandler(chain consensus.ChainReader, voteMsg *types.VoteWithIL) error {
	// Check round number
	if (voteMsg.ProposedBlockInfo.Round != x.currentRound) && (voteMsg.ProposedBlockInfo.Round != x.currentRound+1) {
		return &utils.ErrIncomingMessageRoundTooFarFromCurrentRound{
			Type:          "voteWithIL",
			IncomingRound: voteMsg.ProposedBlockInfo.Round,
			CurrentRound:  x.currentRound,
		}
	}

	signer := voteMsg.GetSigner()
	round := voteMsg.ProposedBlockInfo.Round
	blockHash := voteMsg.ProposedBlockInfo.Hash

	// Cross-type equivocation protection: check if signer already voted for this round
	if x.roundVotes[round] != nil {
		if signerVotes, exists := x.roundVotes[round][signer]; exists {
			// Check if already voted for this specific block
			if signerVotes[blockHash] {
				// Duplicate vote for same block — ignore but not equivocation
				log.Debug("[voteWithILHandler] Duplicate VoteWithIL for same block", "signer", signer.Hex(), "round", round, "blockHash", blockHash.Hex())
				return nil
			}
			// Voted for different block — EQUIVOCATION
			log.Warn("[voteWithILHandler] Cross-type equivocation detected", "signer", signer.Hex(), "round", round, "newBlockHash", blockHash.Hex())
			// Record equivocation evidence for forensics
			if x.ForensicsProcessor != nil {
				x.ForensicsProcessor.DetectCrossTypeEquivocation(chain, x, voteMsg)
			}
			return utils.ErrInvalidSignature // Reject the equivocating vote
		}
	}

	// Record this vote
	if x.roundVotes[round] == nil {
		x.roundVotes[round] = make(map[common.Address]map[common.Hash]bool)
	}
	if x.roundVotes[round][signer] == nil {
		x.roundVotes[round][signer] = make(map[common.Hash]bool)
	}
	x.roundVotes[round][signer][blockHash] = true

	// Collect vote
	numberOfVotesInPool, pooledVotes := x.voteWithILPool.Add(voteMsg)
	log.Trace("[voteWithILHandler] New VoteWithIL", "signer", signer.Hex(), "proposedBlockInfoRound", round, "proposedBlockInfoNumber", voteMsg.ProposedBlockInfo.Number.Uint64(), "proposedBlockInfoHash", blockHash.Hex(), "ilSummaryHash", voteMsg.ILSummaryHash.Hex())
	log.Debug("[voteWithILHandler] collect VoteWithIL votes", "number", numberOfVotesInPool)

	// Check for equivocation within the VoteWithIL pool
	if x.ForensicsProcessor != nil {
		// Check for VoteWithIL-to-VoteWithIL equivocation: same signer, same round, different block or IL
		if x.roundVoteWithILs[round] != nil {
			if signerVWs, exists := x.roundVoteWithILs[round][signer]; exists {
				// Check each existing VoteWithIL from this signer
				for _, existingVW := range signerVWs {
					// Different block hash = equivocation
					if existingVW.ProposedBlockInfo.Hash != blockHash {
						log.Warn("[voteWithILHandler] VoteWithIL-to-VoteWithIL equivocation detected: different block",
							"signer", signer.Hex(), "round", round,
							"existingBlock", existingVW.ProposedBlockInfo.Hash.Hex(),
							"newBlock", blockHash.Hex())
						x.ForensicsProcessor.DetectVoteWithILEquivocation(chain, x, existingVW, voteMsg)
						return utils.ErrInvalidSignature
					}
					// Same block but different IL summary hash = equivocation
					if existingVW.ILSummaryHash != voteMsg.ILSummaryHash {
						log.Warn("[voteWithILHandler] VoteWithIL-to-VoteWithIL equivocation detected: different IL",
							"signer", signer.Hex(), "round", round,
							"existingIL", existingVW.ILSummaryHash.Hex(),
							"newIL", voteMsg.ILSummaryHash.Hex())
						x.ForensicsProcessor.DetectVoteWithILEquivocation(chain, x, existingVW, voteMsg)
						return utils.ErrInvalidSignature
					}
				}
			}
		}
	}

	// Record this VoteWithIL for equivocation detection
	if x.roundVoteWithILs[round] == nil {
		x.roundVoteWithILs[round] = make(map[common.Address][]*types.VoteWithIL)
	}
	x.roundVoteWithILs[round][signer] = append(x.roundVoteWithILs[round][signer], voteMsg)

	// Get epoch info for threshold calculation
	epochInfo, err := x.getEpochSwitchInfo(chain, nil, blockHash)
	if err != nil {
		return &utils.ErrIncomingMessageBlockNotFound{
			Type:                "voteWithIL",
			IncomingBlockHash:   blockHash,
			IncomingBlockNumber: voteMsg.ProposedBlockInfo.Number,
			Err:                 err,
		}
	}

	certThreshold := x.config.V2.Config(uint64(round)).CertThreshold
	thresholdReached := float64(numberOfVotesInPool) >= float64(epochInfo.MasternodesLen)*certThreshold

	if thresholdReached {
		log.Info(fmt.Sprintf("[voteWithILHandler] VoteWithIL pool threshold reached: %v, number of items in the pool: %v", thresholdReached, numberOfVotesInPool))

		// Check if the block already exists
		proposedBlockHeader := chain.GetHeaderByHash(blockHash)
		if proposedBlockHeader == nil {
			log.Info("[voteWithILHandler] The proposed block from VoteWithIL does not exist yet, waiting for next vote", "blockNum", voteMsg.ProposedBlockInfo.Number, "Hash", blockHash, "Round", round)
			return nil
		}

		// Verify block info
		err := x.VerifyBlockInfo(chain, voteMsg.ProposedBlockInfo, nil)
		if err != nil {
			return err
		}

		// Verify all votes in the pool
		x.verifyVoteWithILs(chain, pooledVotes, proposedBlockHeader)

		// Generate QC
		err = x.onVoteWithILPoolThresholdReached(chain, pooledVotes, voteMsg, proposedBlockHeader)
		if err != nil {
			return err
		}
	}

	return nil
}

// verifyVoteWithILs verifies all VoteWithIL messages in the pool against the masternode list.
func (x *XDPoS_v2) verifyVoteWithILs(chain consensus.ChainReader, votes map[common.Hash]utils.PoolObj, header *types.Header) {
	masternodes := x.GetMasternodes(chain, header)
	start := time.Now()
	emptySigner := common.Address{}

	var wg sync.WaitGroup
	for _, vote := range votes {
		wg.Go(func() {
			v := vote.(*types.VoteWithIL)
			signerAddress := v.GetSigner()
			if signerAddress != emptySigner {
				// Verify signer belongs to masternodes
				if len(masternodes) == 0 {
					log.Error("[verifyVoteWithILs] empty masternode list detected when verifying VoteWithIL signatures")
					return
				}
				for _, mn := range masternodes {
					if mn == signerAddress {
						return
					}
				}
				// Signer does not belong to masternodes — remove
				v.SetSigner(emptySigner)
				log.Debug("[verifyVoteWithILs] found VoteWithIL from non-masternode", "signer", signerAddress)
				return
			}

			// Verify signature
			signedVote := types.VoteWithILSigHash(&types.VoteWithILForSign{
				ProposedBlockInfo: v.ProposedBlockInfo,
				GapNumber:         v.GapNumber,
				ILSummaryHash:     v.ILSummaryHash,
			})
			verified, masterNode, err := x.verifyMsgSignature(signedVote, v.Signature, masternodes)
			if err != nil {
				log.Warn("[verifyVoteWithILs] error verifying VoteWithIL signature", "err", err)
				return
			}
			if !verified {
				log.Warn("[verifyVoteWithILs] non-verified VoteWithIL signature", "verified", verified)
				return
			}
			v.SetSigner(masterNode)
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	log.Debug("[verifyVoteWithILs] verified VoteWithIL pool signatures", "elapsed", elapsed)
}

// onVoteWithILPoolThresholdReached generates a QuorumCertWithIL when the vote pool reaches threshold.
func (x *XDPoS_v2) onVoteWithILPoolThresholdReached(chain consensus.ChainReader, pooledVotes map[common.Hash]utils.PoolObj, currentVoteMsg utils.PoolObj, proposedBlockHeader *types.Header) error {
	vote := currentVoteMsg.(*types.VoteWithIL)

	// Collect valid signatures
	var validSignatures []types.Signature
	emptySigner := common.Address{}
	for _, v := range pooledVotes {
		if v.GetSigner() != emptySigner {
			validSignatures = append(validSignatures, v.(*types.VoteWithIL).Signature)
		}
	}

	// Get epoch info
	epochInfo, err := x.getEpochSwitchInfo(chain, nil, vote.ProposedBlockInfo.Hash)
	if err != nil {
		log.Error("[onVoteWithILPoolThresholdReached] Error getting epoch switch info", "error", err)
		return errors.New("fail on voteWithILHandler due to failure in getting epoch switch info")
	}

	// Verify and deduplicate signatures
	signedVoteObj := types.VoteWithILSigHash(&types.VoteWithILForSign{
		ProposedBlockInfo: vote.ProposedBlockInfo,
		GapNumber:         vote.GapNumber,
		ILSummaryHash:     vote.ILSummaryHash,
	})
	validSignatures, _, duplicates, err := x.verifyAllSignatures(signedVoteObj, validSignatures, epochInfo.Masternodes)
	if err != nil {
		log.Warn("[onVoteWithILPoolThresholdReached] some VoteWithIL signatures failed verification, continuing with valid subset", "error", err)
	}
	if len(duplicates) > 0 {
		log.Warn("[onVoteWithILPoolThresholdReached] duplicate signers in VoteWithIL pool, dropping duplicates", "duplicates", duplicates)
	}

	// Check threshold
	certThreshold := x.config.V2.Config(uint64(vote.ProposedBlockInfo.Round)).CertThreshold
	if float64(len(validSignatures)) < float64(epochInfo.MasternodesLen)*certThreshold {
		log.Warn("[onVoteWithILPoolThresholdReached] Not enough valid VoteWithIL signatures to generate QC", "validSignatures", len(validSignatures), "required", float64(epochInfo.MasternodesLen)*certThreshold)
		return nil
	}

	// Generate QuorumCertWithIL
	quorumCertWithIL := &types.QuorumCertWithIL{
		QuorumCert: types.QuorumCert{
			ProposedBlockInfo: vote.ProposedBlockInfo,
			Signatures:        validSignatures,
			GapNumber:         vote.GapNumber,
		},
		ILSummaryHash: vote.ILSummaryHash,
	}

	// Process the QC
	err = x.processQCWithIL(chain, quorumCertWithIL)
	if err != nil {
		log.Error("[onVoteWithILPoolThresholdReached] Error processing QC with IL", "error", err)
		return err
	}

	log.Info("[onVoteWithILPoolThresholdReached] Successfully processed VoteWithIL and produced QC with IL!",
		"QcRound", quorumCertWithIL.ProposedBlockInfo.Round,
		"QcNumOfSig", len(quorumCertWithIL.Signatures),
		"QcHash", quorumCertWithIL.ProposedBlockInfo.Hash,
		"QcNumber", quorumCertWithIL.ProposedBlockInfo.Number.Uint64(),
		"ILSummaryHash", quorumCertWithIL.ILSummaryHash.Hex())

	return nil
}

// processQCWithIL processes a QuorumCertWithIL, updating the engine state.
func (x *XDPoS_v2) processQCWithIL(chain consensus.ChainReader, qc *types.QuorumCertWithIL) error {
	if qc == nil {
		log.Warn("[processQCWithIL] QC is nil")
		return utils.ErrInvalidQC
	}

	// Verify the QC
	err := x.verifyQCWithIL(chain, qc)
	if err != nil {
		log.Error("[processQCWithIL] Error verifying QC with IL", "error", err)
		return err
	}

	// Update highest QC if this one is higher
	if qc.ProposedBlockInfo.Round > x.highestQuorumCert.ProposedBlockInfo.Round {
		x.highestQuorumCert = &qc.QuorumCert
		// FOCIL: preserve full QuorumCertWithIL metadata
		x.highestQuorumCertWithIL = qc
	}

	// 2. Get QC from header and update lockQuorumCert (lockQuorumCert is the parent of highestQC)
	proposedBlockHeader := chain.GetHeaderByHash(qc.ProposedBlockInfo.Hash)
	if proposedBlockHeader == nil {
		log.Error("[processQCWithIL] Block not found using the QC", "quorumCert.ProposedBlockInfo.Hash", qc.ProposedBlockInfo.Hash, "incomingQuorumCert.ProposedBlockInfo.Number", qc.ProposedBlockInfo.Number)
		return fmt.Errorf("block not found, number: %v, hash: %v", qc.ProposedBlockInfo.Number, qc.ProposedBlockInfo.Hash)
	}
	if proposedBlockHeader.Number.Cmp(x.config.V2.SwitchBlock) > 0 {
		// Extra field contain parent information
		proposedBlockQuorumCert, round, _, err := x.getExtraFields(proposedBlockHeader)
		if err != nil {
			return err
		}
		if x.lockQuorumCert == nil || proposedBlockQuorumCert.ProposedBlockInfo.Round > x.lockQuorumCert.ProposedBlockInfo.Round {
			x.lockQuorumCert = proposedBlockQuorumCert
		}
		// FOCIL: preserve full QuorumCertWithIL for lock QC if this is a v3 block
		proposedBlockQCWithIL, _, _, err := x.getExtraFieldsWithIL(proposedBlockHeader)
		if err != nil {
			log.Warn("[processQCWithIL] error getting extra fields with IL", "err", err)
		} else if proposedBlockQCWithIL != nil {
			if x.lockQuorumCertWithIL == nil || proposedBlockQCWithIL.ProposedBlockInfo.Round > x.lockQuorumCertWithIL.ProposedBlockInfo.Round {
				x.lockQuorumCertWithIL = proposedBlockQCWithIL
			}
		}

		proposedBlockRound := &round
		// 3. Update commit block info
		_, err = x.commitBlocks(chain, proposedBlockHeader, proposedBlockRound, &qc.QuorumCert)
		if err != nil {
			log.Error("[processQCWithIL] Error while to commitBlocks", "proposedBlockRound", proposedBlockRound)
			return err
		}
	}

	// 4. Set new round
	if qc.ProposedBlockInfo.Round >= x.currentRound {
		x.setNewRound(chain, qc.ProposedBlockInfo.Round+1)
	}
	log.Trace("[processQCWithIL][After]", "HighQC", x.highestQuorumCert)

	return nil
}

// verifyQCWithIL independently verifies a QuorumCertWithIL.
func (x *XDPoS_v2) verifyQCWithIL(chain consensus.ChainReader, qc *types.QuorumCertWithIL) error {
	if qc == nil {
		log.Warn("[verifyQCWithIL] QC is nil")
		return utils.ErrInvalidQC
	}

	// Get epoch info
	epochInfo, err := x.getEpochSwitchInfo(chain, nil, qc.ProposedBlockInfo.Hash)
	if err != nil {
		log.Error("[verifyQCWithIL] Error getting epoch switch info", "error", err)
		return errors.New("fail to verify QC with IL due to failure in getting epoch switch info")
	}

	// Verify signatures
	signedVoteObj := types.VoteWithILSigHash(&types.VoteWithILForSign{
		ProposedBlockInfo: qc.ProposedBlockInfo,
		GapNumber:         qc.GapNumber,
		ILSummaryHash:     qc.ILSummaryHash,
	})

	signatures, duplicates, err := RecoverUniqueSigners(signedVoteObj, qc.Signatures)
	if err != nil {
		log.Error("[verifyQCWithIL] Error getting unique signatures", "error", err)
		return err
	}

	if len(duplicates) != 0 {
		for _, d := range duplicates {
			log.Warn("[verifyQCWithIL] duplicated signature in QC with IL", "duplicate", common.Bytes2Hex(d))
		}
	}

	// Check threshold
	qcRound := qc.ProposedBlockInfo.Round
	certThreshold := x.config.V2.Config(uint64(qcRound)).CertThreshold
	if (qcRound > 0) && (signatures == nil || float64(len(signatures)) < float64(epochInfo.MasternodesLen)*certThreshold) {
		log.Warn("[verifyQCWithIL] Invalid QC with IL signatures", "QCRound", qcRound, "LenSignatures", len(signatures), "CertThreshold", float64(epochInfo.MasternodesLen)*certThreshold)
		return utils.ErrInvalidQCSignatures
	}

	// Verify each signature
	for _, sig := range signatures {
		verified, _, err := x.verifyMsgSignature(signedVoteObj, sig, epochInfo.Masternodes)
		if err != nil {
			log.Error("[verifyQCWithIL] Error verifying QC with IL signature", "error", err)
			return errors.New("error while verifying QC with IL message signatures")
		}
		if !verified {
			log.Warn("[verifyQCWithIL] Signature not verified in QC with IL verification")
			return errors.New("fail to verify QC with IL due to signature mismatch")
		}
	}

	// Verify ILSummaryHash is not zero (basic sanity check)
	if qc.ILSummaryHash == (common.Hash{}) {
		log.Warn("[verifyQCWithIL] ILSummaryHash is zero")
		// This is allowed for rounds with no ILs, but we log it for visibility
	}

	return nil
}

// hygieneVoteWithILPool cleans up old VoteWithIL pool entries.
func (x *XDPoS_v2) hygieneVoteWithILPool() {
	x.lock.RLock()
	round := x.currentRound
	x.lock.RUnlock()

	poolKeys := x.voteWithILPool.PoolObjKeysList()
	for _, k := range poolKeys {
		// Parse round from pool key (format: "round:gapNumber:blockHash:ilSummaryHash")
		// For now, just clear old rounds
		parts := strings.Split(k, ":")
		if len(parts) > 0 {
			keyedRound, err := strconv.ParseInt(parts[0], 10, 64)
			if err != nil {
				log.Error("[hygieneVoteWithILPool] Error parsing round from pool key", "key", k, "error", err)
				continue
			}
			if keyedRound < int64(round)-utils.PoolHygieneRound {
				log.Debug("[hygieneVoteWithILPool] Cleaned VoteWithIL pool at round", "Round", keyedRound, "currentRound", round, "Key", k)
				x.voteWithILPool.ClearByPoolKey(k)
			}
		}
	}
}
