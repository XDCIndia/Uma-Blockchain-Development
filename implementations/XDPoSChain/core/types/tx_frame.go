// Copyright 2026 The XDPoSChain Authors
// This file is part of the XDPoSChain library.
//
// The XDPoSChain library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// The XDPoSChain library is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with the XDPoSChain library. If not, see <http://www.gnu.org/licenses/>.

package types

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/big"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/crypto"
	"github.com/XinFinOrg/XDPoSChain/params"
	"github.com/XinFinOrg/XDPoSChain/rlp"
	"github.com/holiman/uint256"
)

// EIP-8141 Frame Transaction constants.
const (
	// Frame modes.
	FrameModeDefault = 0x0 // DEFAULT: execute frame as ENTRY_POINT
	FrameModeVerify  = 0x1 // VERIFY: transaction validation frame
	FrameModeSender  = 0x2 // SENDER: execute frame as tx sender

	// Frame flags (bit positions).
	FrameFlagApprovePayment   = 0x1 // APPROVE_PAYMENT scope allowed
	FrameFlagApproveExecution = 0x2 // APPROVE_EXECUTION scope allowed
	FrameFlagAtomicBatch      = 0x4 // ATOMIC_BATCH_FLAG

	// APPROVE scopes (EIP-8141).
	ApproveScopeNone                = 0x0
	ApproveScopePayment             = 0x1
	ApproveScopeExecution           = 0x2
	ApproveScopeExecutionAndPayment = 0x3
	ApproveScopeMask                = ApproveScopeExecutionAndPayment

	// Signature schemes (EIP-8141).
	SigSchemeArbitrary = 0x0
	SigSchemeSecp256k1 = 0x1
	SigSchemeP256      = 0x2

	// ExpiryVerifierAddress is the canonical expiry verifier contract (EIP-8141).
	// 0x81413f0cF12e9b6a49B1D0439E081c577D57FfFf
	ExpiryDataLength = 8
)

// EntryPointAddress is the EIP-8141 ENTRY_POINT (address(0xaa)), the caller of
// DEFAULT and VERIFY frames.
var EntryPointAddress = common.BytesToAddress([]byte{0xaa})

// ExpiryVerifierAddress is the canonical expiry verifier contract address (EIP-8141).
var ExpiryVerifierAddress = common.HexToAddress("0x81413f0cF12e9b6a49B1D0439E081c577D57FfFf")

// ExpiryVerifierRuntimeCode is the canonical expiry verifier runtime bytecode (EIP-8141).
var ExpiryVerifierRuntimeCode = common.FromHex("0x60083614600a575f5ffd5b5f3560c01c4211601657005b5f5ffd")

var (
	ErrFrameTxInvalidMode        = errors.New("frame transaction: invalid frame mode")
	ErrFrameTxInvalidFlags       = errors.New("frame transaction: invalid frame flags")
	ErrFrameTxTooManyFrames      = errors.New("frame transaction: too many frames")
	ErrFrameTxNoFrames           = errors.New("frame transaction: no frames")
	ErrFrameTxValueInNonSender   = errors.New("frame transaction: value set in non-SENDER frame")
	ErrFrameTxGasOverflow        = errors.New("frame transaction: total frame gas overflows uint64")
	ErrFrameTxGasCapExceeded     = errors.New("frame transaction: gas exceeds EIP-7825 transaction cap")
	ErrFrameTxApproveScopeTarget = errors.New("frame transaction: APPROVE_EXECUTION requires nil or sender target")
	ErrFrameTxAtomicVerify       = errors.New("frame transaction: atomic batch flag on VERIFY frame")
	ErrFrameTxAtomicLast         = errors.New("frame transaction: atomic batch flag on last frame")
	ErrFrameTxAtomicNextVerify   = errors.New("frame transaction: atomic batch followed by VERIFY frame")
	ErrFrameTxAtomicScope        = errors.New("frame transaction: approve scope set inside atomic batch")
	ErrFrameTxInvalidSigScheme   = errors.New("frame transaction: invalid signature scheme")
	ErrFrameTxInvalidSigSigner   = errors.New("frame transaction: invalid signature signer length")
	ErrFrameTxInvalidSigMsg      = errors.New("frame transaction: invalid signature msg")
	ErrFrameTxZeroMsgDigest      = errors.New("frame transaction: explicit zero msg digest")
	ErrFrameTxBlobHashes         = errors.New("frame transaction: blob_versioned_hashes not supported (must be empty)")
	ErrFrameTxStateGas           = errors.New("frame transaction: non-zero state gas limit requires EIP-8037 (not active)")
	ErrFrameTxSigInvalid         = errors.New("frame transaction: signature validation failed")
	ErrFrameTxSigLength          = errors.New("frame transaction: invalid signature length")
	ErrFrameTxExpiryFrame        = errors.New("frame transaction: invalid expiry verifier frame")
)

// FrameGasLimits is the EIP-8141 `limits` list of a frame: [execution, state].
type FrameGasLimits struct {
	Execution uint64
	State     uint64 // State gas (EIP-8037). Must be zero until EIP-8037 activates.
}

// Frame is a single EIP-8141 frame: [mode, flags, target, limits, value, data].
type Frame struct {
	Mode   uint8
	Flags  uint8
	Target *common.Address `rlp:"nil"` // nil means tx.sender
	Limits FrameGasLimits
	Value  *uint256.Int
	Data   []byte
}

// FrameSignature is an EIP-8141 signature object: [scheme, signer, msg, signature].
type FrameSignature struct {
	Scheme    uint8
	Signer    []byte // 0 or 20 bytes for SECP256K1/P256; must be empty for ARBITRARY
	Msg       []byte // empty = canonical tx sig hash; 32-byte explicit digest otherwise
	Signature []byte // raw signature bytes interpreted per scheme
}

// FrameTxFees is the EIP-8141 `fees` list: [max_fee, max_priority_fee_per_gas].
type FrameTxFees struct {
	MaxFee               *uint256.Int
	MaxPriorityFeePerGas *uint256.Int
}

// FrameTx implements the EIP-8141 frame transaction type:
// [chain_id, nonce, sender, frames, signatures, fees, blob_versioned_hashes]
//
// Phase 1 implements only the wire type, static validation, and pure gas/fee
// primitives. It does not execute frames or APPROVE. The fee formulas are
// pinned to ethereum/EIPs commit dc5d5fa688b7fe87b95a907fcc128b4fde2f4d2f
// (2026-11-01), adapted to XDC's 1D block-gas accounting (D-D). Under D-A,
// limits.state must be zero until EIP-8037 activates; under D-B,
// blob_versioned_hashes must be empty.
type FrameTx struct {
	ChainID    *uint256.Int
	Nonce      uint64
	Sender     common.Address
	Frames     []Frame
	Signatures []FrameSignature
	Fees       FrameTxFees

	// BlobVersionedHashes must be empty on XDC (no EIP-4844 infrastructure).
	// The field is kept for spec-shaped encoding and future activation.
	BlobVersionedHashes []common.Hash
}

// copy creates a deep copy of the transaction data and initializes all fields.
func (tx *FrameTx) copy() TxData {
	cpy := &FrameTx{
		Nonce:  tx.Nonce,
		Sender: tx.Sender,
		// These are copied/initialized below.
		ChainID: new(uint256.Int),
		Fees: FrameTxFees{
			MaxFee:               new(uint256.Int),
			MaxPriorityFeePerGas: new(uint256.Int),
		},
	}
	if tx.ChainID != nil {
		cpy.ChainID.Set(tx.ChainID)
	}
	if tx.Fees.MaxFee != nil {
		cpy.Fees.MaxFee.Set(tx.Fees.MaxFee)
	}
	if tx.Fees.MaxPriorityFeePerGas != nil {
		cpy.Fees.MaxPriorityFeePerGas.Set(tx.Fees.MaxPriorityFeePerGas)
	}
	if tx.Frames != nil {
		cpy.Frames = make([]Frame, len(tx.Frames))
		for i, f := range tx.Frames {
			cpy.Frames[i] = Frame{
				Mode:   f.Mode,
				Flags:  f.Flags,
				Limits: f.Limits,
				Value:  new(uint256.Int),
				Data:   common.CopyBytes(f.Data),
			}
			if f.Target != nil {
				t := *f.Target
				cpy.Frames[i].Target = &t
			}
			if f.Value != nil {
				cpy.Frames[i].Value.Set(f.Value)
			}
		}
	}
	if tx.Signatures != nil {
		cpy.Signatures = make([]FrameSignature, len(tx.Signatures))
		for i, s := range tx.Signatures {
			cpy.Signatures[i] = FrameSignature{
				Scheme:    s.Scheme,
				Signer:    common.CopyBytes(s.Signer),
				Msg:       common.CopyBytes(s.Msg),
				Signature: common.CopyBytes(s.Signature),
			}
		}
	}
	if tx.BlobVersionedHashes != nil {
		cpy.BlobVersionedHashes = make([]common.Hash, len(tx.BlobVersionedHashes))
		copy(cpy.BlobVersionedHashes, tx.BlobVersionedHashes)
	}
	return cpy
}

// accessors for TxData interface.
func (tx *FrameTx) txType() byte { return FrameTxType }
func (tx *FrameTx) chainID() *big.Int {
	if tx.ChainID == nil {
		return new(big.Int)
	}
	return tx.ChainID.ToBig()
}
func (tx *FrameTx) accessList() AccessList { return nil } // no access list per EIP-8141
func (tx *FrameTx) data() []byte           { return nil } // data lives per-frame
// gas returns the consensus worst-case gas limit. D1: for FrameTx this is
// max_gas, not the standard gas limit. Arithmetic failures saturate instead of
// silently returning zero; ValidateStatic rejects such transactions.
func (tx *FrameTx) gas() uint64         { return tx.MaxGas() }
func (tx *FrameTx) value() *big.Int     { return tx.TotalValue() }
func (tx *FrameTx) nonce() uint64       { return tx.Nonce }
func (tx *FrameTx) to() *common.Address { return nil } // no single destination

// gasPrice returns max_fee / max_gas for display/sorting only. EIP-8141 has
// no per-gas fee cap, so this value must never be used for consensus checks.
func (tx *FrameTx) gasPrice() *big.Int { return tx.derivedFeeCap() }

// gasTipCap returns fees.max_priority_fee_per_gas directly (it is a per-gas
// value). The aggregate cap is applied by FeeBudget, not here. Invalid
// transactions with a missing field report zero instead of panicking.
func (tx *FrameTx) gasTipCap() *big.Int {
	if tx.Fees.MaxPriorityFeePerGas == nil {
		return new(big.Int)
	}
	return tx.Fees.MaxPriorityFeePerGas.ToBig()
}

// gasFeeCap returns max_fee / max_gas for display/sorting only. It is the
// average budget per gas, not a consensus fee cap.
func (tx *FrameTx) gasFeeCap() *big.Int { return tx.derivedFeeCap() }

// AverageFeeBudgetPerGas exposes max_fee / max_gas explicitly as a
// display/sorting-only value. It must not be treated as a fee cap.
func (tx *FrameTx) AverageFeeBudgetPerGas() *big.Int { return tx.derivedFeeCap() }

// derivedFeeCap computes max_fee / max_gas, the average budget per gas unit.
// Returns 0 if max_gas is 0 (invalid tx anyway).
func (tx *FrameTx) derivedFeeCap() *big.Int {
	maxGas := tx.MaxGas()
	if maxGas == 0 {
		return new(big.Int)
	}
	if tx.Fees.MaxFee == nil {
		return new(big.Int)
	}
	return new(big.Int).Div(tx.Fees.MaxFee.ToBig(), new(big.Int).SetUint64(maxGas))
}

// effectiveGasPrice implements the EIP-8141 GASPRICE semantics:
//
//	base_fee + max_priority_fee // max_gas
//
// max_priority_fee is the aggregate value capped by the remaining
// max_fee budget, not the raw per-gas tip times max_gas. Current XDC
// deviation D-B keeps blob_gas at zero; blob-aware callers must use
// FeeBudget directly.
func (tx *FrameTx) effectiveGasPrice(dst *big.Int, baseFee *big.Int) *big.Int {
	if dst == nil {
		dst = new(big.Int)
	}
	base := baseFee
	if base == nil {
		base = new(big.Int)
	}
	budget, err := tx.FeeBudget(base, new(big.Int), 0)
	if err != nil || budget.MaxGas == 0 {
		return dst.SetUint64(0)
	}
	tipPerGas := new(big.Int).Div(budget.MaxPriorityFee, new(big.Int).SetUint64(budget.MaxGas))
	return dst.Add(base, tipPerGas)
}

// EffectiveGasPrice returns the value GASPRICE exposes during frame execution:
// base_fee_per_gas + max_priority_fee // max_gas. It depends only on the
// transaction and the including block's base fee, so every frame observes the
// same value. It moves no money; fee settlement is a later milestone.
func (tx *FrameTx) EffectiveGasPrice(baseFee *big.Int) (*big.Int, error) {
	if baseFee == nil {
		return nil, ErrFrameTxNilBaseFee
	}
	budget, err := tx.FeeBudget(baseFee, new(big.Int), 0)
	if err != nil {
		return nil, err
	}
	tipPerGas := new(big.Int)
	if budget.MaxGas != 0 {
		tipPerGas.Div(budget.MaxPriorityFee, new(big.Int).SetUint64(budget.MaxGas))
	}
	return new(big.Int).Add(baseFee, tipPerGas), nil
}

// rawSignatureValues returns zero values. Frame transactions carry their own
// signature list and do not use the v/r/s model.
func (tx *FrameTx) rawSignatureValues() (v, r, s *big.Int) {
	return new(big.Int), new(big.Int), new(big.Int)
}

// setSignatureValues is a no-op: frame transactions cannot be signed via the
// v/r/s model. ChainID is still settable for construction helpers.
func (tx *FrameTx) setSignatureValues(chainID, v, r, s *big.Int) {
	if chainID != nil {
		tx.ChainID = uint256.MustFromBig(chainID)
	}
}

func (tx *FrameTx) encode(b *bytes.Buffer) error {
	return rlp.Encode(b, tx)
}

func (tx *FrameTx) decode(input []byte) error {
	return rlp.DecodeBytes(input, tx)
}

// TotalValue returns the sum of all frame values (the maximum value outflow
// from tx.sender). Used by pool/RPC accounting.
func (tx *FrameTx) TotalValue() *big.Int {
	total := new(big.Int)
	for i := range tx.Frames {
		if tx.Frames[i].Value != nil {
			total.Add(total, tx.Frames[i].Value.ToBig())
		}
	}
	return total
}

func (tx *FrameTx) sumFrameGasLimits(limit func(*Frame) uint64) (uint64, error) {
	var total uint64
	for i := range tx.Frames {
		var err error
		total, err = addUint64Checked(total, limit(&tx.Frames[i]))
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

// TotalExecutionLimitChecked returns the sum of frame execution gas limits.
func (tx *FrameTx) TotalExecutionLimitChecked() (uint64, error) {
	return tx.sumFrameGasLimits(func(f *Frame) uint64 { return f.Limits.Execution })
}

// TotalStateLimitChecked returns the sum of frame state gas limits.
func (tx *FrameTx) TotalStateLimitChecked() (uint64, error) {
	return tx.sumFrameGasLimits(func(f *Frame) uint64 { return f.Limits.State })
}

// TotalExecutionLimit is the saturating wrapper used by display-only callers.
func (tx *FrameTx) TotalExecutionLimit() uint64 {
	total, err := tx.TotalExecutionLimitChecked()
	if err != nil {
		return math.MaxUint64
	}
	return total
}

// TotalStateLimit is the saturating wrapper used by display-only callers.
func (tx *FrameTx) TotalStateLimit() uint64 {
	total, err := tx.TotalStateLimitChecked()
	if err != nil {
		return math.MaxUint64
	}
	return total
}

// tokensInChecked implements EIP-7976 token counting with overflow checks:
// zero_bytes + 4 * nonzero_bytes.
func tokensInChecked(data []byte) (uint64, error) {
	var zeroes, nonzeroes uint64
	for _, b := range data {
		if b == 0 {
			zeroes++
		} else {
			nonzeroes++
		}
	}
	weighted, err := mulUint64Checked(nonzeroes, 4)
	if err != nil {
		return 0, err
	}
	return addUint64Checked(zeroes, weighted)
}

// tokensIn is the saturating wrapper for callers that cannot return an error.
func tokensIn(data []byte) uint64 {
	tokens, err := tokensInChecked(data)
	if err != nil {
		return math.MaxUint64
	}
	return tokens
}

// floorTokensInChecked implements the EIP-7976 floor token count: 4 per byte.
func floorTokensInChecked(data []byte) (uint64, error) {
	return mulUint64Checked(uint64(len(data)), 4)
}

// floorTokensIn is the saturating wrapper for callers that cannot return an error.
func floorTokensIn(data []byte) uint64 {
	tokens, err := floorTokensInChecked(data)
	if err != nil {
		return math.MaxUint64
	}
	return tokens
}

// frameCalldataCostChecked returns STANDARD_TOKEN_COST * tokens_in(data).
func frameCalldataCostChecked(data []byte) (uint64, error) {
	tokens, err := tokensInChecked(data)
	if err != nil {
		return 0, err
	}
	return mulUint64Checked(params.FrameTxStandardTokenCost, tokens)
}

// frameCalldataCost is the saturating wrapper for display-only callers.
func frameCalldataCost(data []byte) uint64 {
	cost, err := frameCalldataCostChecked(data)
	if err != nil {
		return math.MaxUint64
	}
	return cost
}

// signatureGas returns the validation gas of a signature scheme.
func frameSignatureGas(scheme uint8) (uint64, error) {
	switch scheme {
	case SigSchemeSecp256k1:
		return params.FrameTxSecp256k1SigGas, nil
	case SigSchemeP256:
		return params.FrameTxP256SigGas, nil
	case SigSchemeArbitrary:
		return params.FrameTxArbitrarySigGas, nil
	}
	return 0, ErrFrameTxInvalidSigScheme
}

// SignatureVerificationCost is the total signature validation gas of the tx.
func (tx *FrameTx) SignatureVerificationCost() (uint64, error) {
	var total uint64
	for i := range tx.Signatures {
		g, err := frameSignatureGas(tx.Signatures[i].Scheme)
		if err != nil {
			return 0, err
		}
		total, err = addUint64Checked(total, g)
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

// IntrinsicGas computes frame_tx_intrinsic_gas per EIP-8141:
//
//	FRAME_TX_INTRINSIC_COST + len(frames) * FRAME_TX_PER_FRAME_COST
//	+ frame_data_cost + signature_data_cost + signature_verification_cost
//	+ value_transfer_cost
func (tx *FrameTx) IntrinsicGas() (uint64, error) {
	sigVerify, err := tx.SignatureVerificationCost()
	if err != nil {
		return 0, err
	}
	var frameDataCost uint64
	for i := range tx.Frames {
		cost, err := frameCalldataCostChecked(tx.Frames[i].Data)
		if err != nil {
			return 0, err
		}
		frameDataCost, err = addUint64Checked(frameDataCost, cost)
		if err != nil {
			return 0, err
		}
	}
	var signatureDataCost uint64
	for i := range tx.Signatures {
		sig := &tx.Signatures[i]
		signerCost, err := frameCalldataCostChecked(sig.Signer)
		if err != nil {
			return 0, err
		}
		msgCost, err := frameCalldataCostChecked(sig.Msg)
		if err != nil {
			return 0, err
		}
		signatureDataCost, err = addUint64Checked(signatureDataCost, signerCost)
		if err != nil {
			return 0, err
		}
		signatureDataCost, err = addUint64Checked(signatureDataCost, msgCost)
		if err != nil {
			return 0, err
		}
		var tokens uint64
		if len(sig.Msg) == 0 {
			// Bytes elided from the canonical signature hash are priced as if all
			// non-zero: floor token count of the signature bytes.
			tokens, err = floorTokensInChecked(sig.Signature)
		} else {
			tokens, err = tokensInChecked(sig.Signature)
		}
		if err != nil {
			return 0, err
		}
		signatureCost, err := mulUint64Checked(params.FrameTxStandardTokenCost, tokens)
		if err != nil {
			return 0, err
		}
		signatureDataCost, err = addUint64Checked(signatureDataCost, signatureCost)
		if err != nil {
			return 0, err
		}
	}
	var valueCost uint64
	for i := range tx.Frames {
		f := &tx.Frames[i]
		if f.Value != nil && f.Value.Sign() > 0 && f.Target != nil && *f.Target != tx.Sender {
			valueCost, err = addUint64Checked(valueCost, params.FrameTxValueCost)
			if err != nil {
				return 0, err
			}
		}
	}
	frameCountCost, err := mulUint64Checked(uint64(len(tx.Frames)), params.FrameTxPerFrameCost)
	if err != nil {
		return 0, err
	}
	total, err := addUint64Checked(params.FrameTxIntrinsicCost, frameCountCost)
	if err != nil {
		return 0, err
	}
	for _, cost := range []uint64{frameDataCost, signatureDataCost, sigVerify, valueCost} {
		total, err = addUint64Checked(total, cost)
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

// CalldataFloorGas computes calldata_floor_gas per EIP-8141:
//
//	FRAME_TX_INTRINSIC_COST + len(frames) * FRAME_TX_PER_FRAME_COST
//	+ signature_verification_cost + value_transfer_cost
//	+ TOTAL_COST_FLOOR_PER_TOKEN * calldata_floor_tokens
func (tx *FrameTx) CalldataFloorGas() (uint64, error) {
	sigVerify, err := tx.SignatureVerificationCost()
	if err != nil {
		return 0, err
	}
	var floorTokens uint64
	for i := range tx.Frames {
		tokens, err := floorTokensInChecked(tx.Frames[i].Data)
		if err != nil {
			return 0, err
		}
		floorTokens, err = addUint64Checked(floorTokens, tokens)
		if err != nil {
			return 0, err
		}
	}
	for i := range tx.Signatures {
		sig := &tx.Signatures[i]
		for _, data := range [][]byte{sig.Signer, sig.Msg, sig.Signature} {
			tokens, err := floorTokensInChecked(data)
			if err != nil {
				return 0, err
			}
			floorTokens, err = addUint64Checked(floorTokens, tokens)
			if err != nil {
				return 0, err
			}
		}
	}
	var valueCost uint64
	for i := range tx.Frames {
		f := &tx.Frames[i]
		if f.Value != nil && f.Value.Sign() > 0 && f.Target != nil && *f.Target != tx.Sender {
			valueCost, err = addUint64Checked(valueCost, params.FrameTxValueCost)
			if err != nil {
				return 0, err
			}
		}
	}
	frameCountCost, err := mulUint64Checked(uint64(len(tx.Frames)), params.FrameTxPerFrameCost)
	if err != nil {
		return 0, err
	}
	floorCost, err := mulUint64Checked(params.FrameTxFloorTokenCost, floorTokens)
	if err != nil {
		return 0, err
	}
	total, err := addUint64Checked(params.FrameTxIntrinsicCost, frameCountCost)
	if err != nil {
		return 0, err
	}
	for _, cost := range []uint64{sigVerify, valueCost, floorCost} {
		total, err = addUint64Checked(total, cost)
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

// StandardGasLimitChecked = intrinsic + sum(execution limits) + sum(state limits).
func (tx *FrameTx) StandardGasLimitChecked() (uint64, error) {
	intrinsic, err := tx.IntrinsicGas()
	if err != nil {
		return 0, err
	}
	execution, err := tx.TotalExecutionLimitChecked()
	if err != nil {
		return 0, err
	}
	state, err := tx.TotalStateLimitChecked()
	if err != nil {
		return 0, err
	}
	total, err := addUint64Checked(intrinsic, execution)
	if err != nil {
		return 0, err
	}
	return addUint64Checked(total, state)
}

// StandardGasLimit is the saturating wrapper used by display-only callers.
func (tx *FrameTx) StandardGasLimit() uint64 {
	total, err := tx.StandardGasLimitChecked()
	if err != nil {
		return math.MaxUint64
	}
	return total
}

// MaxGasChecked = max(standard_gas_limit, calldata_floor_gas + sum(state limits)).
func (tx *FrameTx) MaxGasChecked() (uint64, error) {
	floor, err := tx.CalldataFloorGas()
	if err != nil {
		return 0, err
	}
	state, err := tx.TotalStateLimitChecked()
	if err != nil {
		return 0, err
	}
	floorPlusState, err := addUint64Checked(floor, state)
	if err != nil {
		return 0, err
	}
	std, err := tx.StandardGasLimitChecked()
	if err != nil {
		return 0, err
	}
	if std > floorPlusState {
		return std, nil
	}
	return floorPlusState, nil
}

// MaxGas is the saturating wrapper used by the TxData gas accessor. Invalid
// transactions saturate to the maximum uint64 and are rejected by static
// validation instead of silently reporting zero gas.
func (tx *FrameTx) MaxGas() uint64 {
	total, err := tx.MaxGasChecked()
	if err != nil {
		return math.MaxUint64
	}
	return total
}

// sigHashFrameTx is the shadow encoding used by compute_sig_hash: the raw
// signature bytes of entries with empty msg are elided to their byte length
// (encoded as an RLP unsigned integer).
type sigHashSignature struct {
	Scheme    uint8
	Signer    []byte
	Msg       []byte
	Signature interface{} // []byte, or uint64 length when elided
}

type sigHashFrameTx struct {
	ChainID             *uint256.Int
	Nonce               uint64
	Sender              common.Address
	Frames              []Frame
	Signatures          []sigHashSignature
	Fees                FrameTxFees
	BlobVersionedHashes []common.Hash
}

// SigHash computes the EIP-8141 canonical transaction signature hash:
// keccak256(FRAME_TX_TYPE || rlp(tx with elided signatures)).
func (tx *FrameTx) SigHash() common.Hash {
	sigs := make([]sigHashSignature, len(tx.Signatures))
	for i, sig := range tx.Signatures {
		sigs[i] = sigHashSignature{
			Scheme: sig.Scheme,
			Signer: sig.Signer,
			Msg:    sig.Msg,
		}
		if len(sig.Msg) == 0 {
			// Elide the raw bytes, but commit to their length.
			sigs[i].Signature = uint64(len(sig.Signature))
		} else {
			sigs[i].Signature = sig.Signature
		}
	}
	payload := sigHashFrameTx{
		ChainID:             tx.ChainID,
		Nonce:               tx.Nonce,
		Sender:              tx.Sender,
		Frames:              tx.Frames,
		Signatures:          sigs,
		Fees:                tx.Fees,
		BlobVersionedHashes: tx.BlobVersionedHashes,
	}
	return prefixedRlpHash(FrameTxType, payload)
}

// ResolvedSigner returns the effective signer of a signature entry: the
// explicit signer, or tx.sender when absent. The second return value reports
// whether resolution is possible. Per EIP-8141, only an empty or 20-byte
// signer is valid for SECP256K1/P256; malformed lengths are unresolvable.
func (tx *FrameTx) ResolvedSigner(sig *FrameSignature) (common.Address, bool) {
	if sig == nil || sig.Scheme == SigSchemeArbitrary {
		return common.Address{}, false
	}
	switch len(sig.Signer) {
	case 0:
		return tx.Sender, true
	case 20:
		return common.BytesToAddress(sig.Signer), true
	default:
		return common.Address{}, false
	}
}

// secp256k1N is the secp256k1 curve order (EIP-8141 SECP256K1N).
var secp256k1N, _ = new(big.Int).SetString("fffffffffffffffffffffffffffffffebaaedce6af48a03bbfd25e8cd0364141", 16)

// p256OrderN is the secp256r1 curve order (EIP-8141 SECP256R1N).
var p256OrderN = crypto.P256N()

// ValidateSignature implements EIP-8141 signature validation for one entry.
// sigHash is the transaction's canonical signature hash (tx.SigHash()).
func (tx *FrameTx) ValidateSignature(sig *FrameSignature, sigHash common.Hash) bool {
	if sig == nil {
		return false
	}
	// Resolve msg.
	var msg []byte
	if len(sig.Msg) == 0 {
		msg = sigHash[:]
	} else if len(sig.Msg) == 32 {
		if bytes.Equal(sig.Msg, make([]byte, 32)) {
			return false // explicit zero digest is invalid
		}
		msg = sig.Msg
	} else {
		return false
	}
	// Resolve signer.
	resolved, ok := tx.ResolvedSigner(sig)
	if sig.Scheme != SigSchemeArbitrary && !ok {
		return false
	}
	switch sig.Scheme {
	case SigSchemeSecp256k1:
		if len(sig.Signature) != 65 {
			return false
		}
		v := sig.Signature[0]
		r := new(big.Int).SetBytes(sig.Signature[1:33])
		s := new(big.Int).SetBytes(sig.Signature[33:65])
		// v is the recovery id (0 or 1); r, s canonical with low-s per EIP-2.
		if v > 1 || r.Sign() <= 0 || r.Cmp(secp256k1N) >= 0 ||
			s.Sign() <= 0 || s.Cmp(new(big.Int).Rsh(secp256k1N, 1)) > 0 {
			return false
		}
		// ecrecover with homestead-style v (27/28).
		var sigBytes [65]byte
		copy(sigBytes[:32], sig.Signature[1:33])
		copy(sigBytes[32:64], sig.Signature[33:65])
		sigBytes[64] = v
		pub, err := crypto.Ecrecover(msg, sigBytes[:])
		if err != nil {
			return false
		}
		if len(pub) == 0 || pub[0] != 4 {
			return false
		}
		recovered := common.BytesToAddress(crypto.Keccak256(pub[1:])[12:])
		return recovered == resolved
	case SigSchemeP256:
		if len(sig.Signature) != 128 {
			return false
		}
		r := new(big.Int).SetBytes(sig.Signature[0:32])
		s := new(big.Int).SetBytes(sig.Signature[32:64])
		qx := sig.Signature[64:96]
		qy := sig.Signature[96:128]
		// r, s canonical with low-s.
		if r.Sign() <= 0 || r.Cmp(p256OrderN) >= 0 ||
			s.Sign() <= 0 || s.Cmp(new(big.Int).Rsh(p256OrderN, 1)) > 0 {
			return false
		}
		// Signer must equal keccak256(qx || qy)[12:].
		if common.BytesToAddress(crypto.Keccak256(sig.Signature[64:128])[12:]) != resolved {
			return false
		}
		return crypto.P256Verify(msg, r, s,
			new(big.Int).SetBytes(qx), new(big.Int).SetBytes(qy))
	case SigSchemeArbitrary:
		return len(sig.Signer) == 0
	}
	return false
}

// ValidateSignatures validates all protocol-validated signatures (EIP-8141:
// every signature must validate before any frame executes).
func (tx *FrameTx) ValidateSignatures() error {
	sigHash := tx.SigHash()
	for i := range tx.Signatures {
		if !tx.ValidateSignature(&tx.Signatures[i], sigHash) {
			return fmt.Errorf("%w: signature index %d", ErrFrameTxSigInvalid, i)
		}
	}
	return nil
}

// ValidateStatic performs all static (state-independent) validity constraints
// of EIP-8141, including the XDC deviations (empty blob hashes, zero state
// gas limits until EIP-8037 activates).
func (tx *FrameTx) ValidateStatic() error {
	if tx.ChainID == nil || tx.Fees.MaxFee == nil || tx.Fees.MaxPriorityFeePerGas == nil {
		return errors.New("frame transaction: nil required field")
	}
	if tx.Nonce == 1<<64-1 {
		return errors.New("frame transaction: nonce at maximum")
	}
	if len(tx.Frames) == 0 {
		return ErrFrameTxNoFrames
	}
	if uint64(len(tx.Frames)) > params.MaxFramesCount {
		return ErrFrameTxTooManyFrames
	}
	// Deviation D-B: blob_versioned_hashes must be empty on XDC.
	if len(tx.BlobVersionedHashes) > 0 {
		return ErrFrameTxBlobHashes
	}
	// Signature structural checks.
	for i := range tx.Signatures {
		sig := &tx.Signatures[i]
		switch sig.Scheme {
		case SigSchemeSecp256k1, SigSchemeP256:
			if len(sig.Signer) != 0 && len(sig.Signer) != 20 {
				return fmt.Errorf("%w: index %d", ErrFrameTxInvalidSigSigner, i)
			}
		case SigSchemeArbitrary:
			if len(sig.Signer) != 0 {
				return fmt.Errorf("%w: index %d (ARBITRARY requires empty signer)", ErrFrameTxInvalidSigSigner, i)
			}
		default:
			return fmt.Errorf("%w: index %d scheme %d", ErrFrameTxInvalidSigScheme, i, sig.Scheme)
		}
		if len(sig.Msg) != 0 && len(sig.Msg) != 32 {
			return fmt.Errorf("%w: index %d", ErrFrameTxInvalidSigMsg, i)
		}
		if len(sig.Msg) == 32 && bytes.Equal(sig.Msg, make([]byte, 32)) {
			return fmt.Errorf("%w: index %d", ErrFrameTxZeroMsgDigest, i)
		}
	}
	// Frame checks.
	var totalGas uint64
	expiryFrames := 0
	for i := range tx.Frames {
		f := &tx.Frames[i]
		if f.IsExpiryVerifierFrame() {
			expiryFrames++
			if expiryFrames > 1 {
				return fmt.Errorf("%w: multiple expiry verifier frames", ErrFrameTxExpiryFrame)
			}
			if err := f.ValidateExpiryVerifierFrame(); err != nil {
				return fmt.Errorf("%w: frame %d", err, i)
			}
		}
		if f.Mode > FrameModeSender {
			return fmt.Errorf("%w: frame %d mode %d", ErrFrameTxInvalidMode, i, f.Mode)
		}
		if f.Flags >= 8 {
			return fmt.Errorf("%w: frame %d flags %d", ErrFrameTxInvalidFlags, i, f.Flags)
		}
		if f.Value == nil {
			return fmt.Errorf("frame transaction: nil value in frame %d", i)
		}
		if f.Mode != FrameModeSender && f.Value.Sign() != 0 {
			return fmt.Errorf("%w: frame %d", ErrFrameTxValueInNonSender, i)
		}
		// Deviation D-A: state gas limits must be zero until EIP-8037.
		if f.Limits.State != 0 {
			return fmt.Errorf("%w: frame %d", ErrFrameTxStateGas, i)
		}
		// total_frame_gas = sum(execution + state) must be < 2^64 (spec §Constraints).
		frameGas := f.Limits.Execution + f.Limits.State
		if frameGas < f.Limits.Execution || totalGas > math.MaxUint64-frameGas {
			return fmt.Errorf("%w: frame %d", ErrFrameTxGasOverflow, i)
		}
		totalGas += frameGas
		if f.Flags&FrameFlagApproveExecution != 0 {
			if f.Target != nil && *f.Target != tx.Sender {
				return fmt.Errorf("%w: frame %d", ErrFrameTxApproveScopeTarget, i)
			}
		}
		if f.Flags&FrameFlagAtomicBatch != 0 {
			if f.Mode == FrameModeVerify {
				return fmt.Errorf("%w: frame %d", ErrFrameTxAtomicVerify, i)
			}
			if i+1 >= len(tx.Frames) {
				return fmt.Errorf("%w: frame %d", ErrFrameTxAtomicLast, i)
			}
			if tx.Frames[i+1].Mode == FrameModeVerify {
				return fmt.Errorf("%w: frame %d", ErrFrameTxAtomicNextVerify, i)
			}
		}
		// A frame belongs to a batch when it or its predecessor carries ATOMIC_BATCH_FLAG.
		inBatch := f.Flags&FrameFlagAtomicBatch != 0 ||
			(i > 0 && tx.Frames[i-1].Flags&FrameFlagAtomicBatch != 0)
		if inBatch && f.Flags&ApproveScopeMask != 0 {
			return fmt.Errorf("%w: frame %d", ErrFrameTxAtomicScope, i)
		}
	}
	// EIP-7825 transaction cap: max(intrinsic + total execution, calldata floor) <= TX_MAX_GAS_LIMIT.
	intrinsic, err := tx.IntrinsicGas()
	if err != nil {
		return err
	}
	floor, err := tx.CalldataFloorGas()
	if err != nil {
		return err
	}
	execution, err := tx.TotalExecutionLimitChecked()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFrameTxGasOverflow, err)
	}
	capped, err := addUint64Checked(intrinsic, execution)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFrameTxGasOverflow, err)
	}
	if floor > capped {
		capped = floor
	}
	if capped > params.MaxTxGas {
		return fmt.Errorf("%w: %d > %d", ErrFrameTxGasCapExceeded, capped, params.MaxTxGas)
	}
	return nil
}

// IsExpiryVerifierFrame reports whether the frame is an EIP-8141 expiry
// verifier frame (VERIFY mode targeting EXPIRY_VERIFIER).
func (f *Frame) IsExpiryVerifierFrame() bool {
	return f.Mode == FrameModeVerify && f.Target != nil && *f.Target == ExpiryVerifierAddress
}

// ValidateExpiryVerifierFrame checks the additional validity constraints of an
// expiry verifier frame.
func (f *Frame) ValidateExpiryVerifierFrame() error {
	if f.Flags != 0 || f.Value == nil || f.Value.Sign() != 0 || f.Limits.State != 0 || len(f.Data) != ExpiryDataLength {
		return ErrFrameTxExpiryFrame
	}
	return nil
}

// ExpiryVerifierFrameCount counts expiry verifier frames (at most one allowed).
func (tx *FrameTx) ExpiryVerifierFrameCount() int {
	var n int
	for i := range tx.Frames {
		if tx.Frames[i].IsExpiryVerifierFrame() {
			n++
		}
	}
	return n
}
