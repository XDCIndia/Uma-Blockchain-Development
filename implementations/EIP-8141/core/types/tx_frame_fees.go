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
	"errors"
	"fmt"
	"math"
	"math/big"
)

// The formulas below are pinned to the official EIP-8141 draft at
// ethereum/EIPs commit dc5d5fa688b7fe87b95a907fcc128b4fde2f4d2f (2026-11-01).
// They are deliberately pure: they calculate fee amounts but do not transfer,
// burn, or credit them.
//
// XDC Phase 1 keeps 1D block-gas accounting (D-D), requires zero limits.state
// until EIP-8037 activates (D-A), and requires empty blob hashes (D-B). The
// blob terms are nevertheless retained in these primitives for the pinned
// spec-shaped formula and future activation.
var (
	ErrFrameTxMissingFees         = errors.New("frame transaction: missing fee fields")
	ErrFrameTxNilBaseFee          = errors.New("frame transaction: nil base fee")
	ErrFrameTxNegativeBaseFee     = errors.New("frame transaction: negative base fee")
	ErrFrameTxZeroMaxGas          = errors.New("frame transaction: zero max_gas")
	ErrFrameTxMaxFeeTooLow        = errors.New("frame transaction: max_fee below required_max_fee")
	ErrFrameTxFeeOverflow         = errors.New("frame transaction: fee calculation overflow")
	ErrFrameTxGasUsedTooHigh      = errors.New("frame transaction: gas_used exceeds max_gas")
	ErrFrameTxSettlementUnderflow = errors.New("frame transaction: fee settlement underflow")
)

// FrameFeeBudget holds the block-dependent fee budget of a frame transaction.
//
// MaxFee remains the aggregate upper bound. GasPrice()/GasFeeCap() may expose
// MaxFee/MaxGas for display and sorting, but that average is not a consensus
// fee cap: a valid frame transaction may have a per-gas priority fee above it.
type FrameFeeBudget struct {
	MaxGas      uint64
	MaxFee      *big.Int
	BlobGas     uint64
	BaseFee     *big.Int
	BlobBaseFee *big.Int

	RequiredMaxFee *big.Int
	MaxPriorityFee *big.Int
	MaxCost        *big.Int
}

// FrameFeeSettlement holds the amounts calculated at inclusion. It performs no
// state changes: fee burning or coinbase/block-owner crediting is out of scope.
type FrameFeeSettlement struct {
	MaxCost         *big.Int
	BaseFeePaid     *big.Int
	PriorityFeePaid *big.Int
	PayerRefund     *big.Int
}

func addUint64Checked(a, b uint64) (uint64, error) {
	if b > math.MaxUint64-a {
		return 0, ErrFrameTxFeeOverflow
	}
	return a + b, nil
}

func mulUint64Checked(a, b uint64) (uint64, error) {
	if a != 0 && b > math.MaxUint64/a {
		return 0, ErrFrameTxFeeOverflow
	}
	return a * b, nil
}

func validateFrameFeeArgs(tx *FrameTx, baseFee, blobBaseFee *big.Int) (maxFee, tipPerGas *big.Int, err error) {
	if tx == nil || tx.Fees.MaxFee == nil || tx.Fees.MaxPriorityFeePerGas == nil {
		return nil, nil, ErrFrameTxMissingFees
	}
	if baseFee == nil {
		return nil, nil, ErrFrameTxNilBaseFee
	}
	if blobBaseFee == nil {
		return nil, nil, ErrFrameTxNilBaseFee
	}
	if baseFee.Sign() < 0 || blobBaseFee.Sign() < 0 {
		return nil, nil, ErrFrameTxNegativeBaseFee
	}
	return tx.Fees.MaxFee.ToBig(), tx.Fees.MaxPriorityFeePerGas.ToBig(), nil
}

// RequiredMaxFee calculates:
//
//	required_max_fee = max_gas * base_fee_per_gas
//	                 + blob_gas * blob_base_fee
//
// Current XDC deviation D-B requires empty blob hashes, so callers pass
// blobGas = 0. The blob term is retained for the spec-shaped formula.
func (tx *FrameTx) RequiredMaxFee(baseFee, blobBaseFee *big.Int, blobGas uint64) (*big.Int, error) {
	maxFee, _, err := validateFrameFeeArgs(tx, baseFee, blobBaseFee)
	if err != nil {
		return nil, err
	}
	_ = maxFee // RequiredMaxFee is also usable before checking max_fee.
	maxGas, err := tx.MaxGasChecked()
	if err != nil {
		return nil, err
	}
	if maxGas == 0 {
		return nil, ErrFrameTxZeroMaxGas
	}
	required := new(big.Int).Mul(new(big.Int).SetUint64(maxGas), baseFee)
	blobCost := new(big.Int).Mul(new(big.Int).SetUint64(blobGas), blobBaseFee)
	return required.Add(required, blobCost), nil
}

// FeeBudget calculates the block-dependent aggregate fee budget of EIP-8141:
//
//	max_priority_fee = min(
//	    max_priority_fee_per_gas * max_gas,
//	    max_fee - required_max_fee,
//	)
//	max_cost = required_max_fee + max_priority_fee
//
// The only base-fee validity condition is max_fee >= required_max_fee. There
// is no per-gas fee cap check.
func (tx *FrameTx) FeeBudget(baseFee, blobBaseFee *big.Int, blobGas uint64) (*FrameFeeBudget, error) {
	maxFee, tipPerGas, err := validateFrameFeeArgs(tx, baseFee, blobBaseFee)
	if err != nil {
		return nil, err
	}
	maxGas, err := tx.MaxGasChecked()
	if err != nil {
		return nil, err
	}
	if maxGas == 0 {
		return nil, ErrFrameTxZeroMaxGas
	}

	required := new(big.Int).Mul(new(big.Int).SetUint64(maxGas), baseFee)
	blobCost := new(big.Int).Mul(new(big.Int).SetUint64(blobGas), blobBaseFee)
	required.Add(required, blobCost)

	maxFee = new(big.Int).Set(maxFee)
	if maxFee.Cmp(required) < 0 {
		return nil, fmt.Errorf("%w: max_fee %v required_max_fee %v", ErrFrameTxMaxFeeTooLow, maxFee, required)
	}

	rawPriority := new(big.Int).Mul(tipPerGas, new(big.Int).SetUint64(maxGas))
	remaining := new(big.Int).Sub(maxFee, required)
	priority := new(big.Int).Set(rawPriority)
	if priority.Cmp(remaining) > 0 {
		priority.Set(remaining)
	}
	maxCost := new(big.Int).Add(required, priority)
	if maxCost.Cmp(maxFee) > 0 {
		return nil, fmt.Errorf("%w: max_cost %v max_fee %v", ErrFrameTxFeeOverflow, maxCost, maxFee)
	}

	return &FrameFeeBudget{
		MaxGas:         maxGas,
		MaxFee:         maxFee,
		BlobGas:        blobGas,
		BaseFee:        new(big.Int).Set(baseFee),
		BlobBaseFee:    new(big.Int).Set(blobBaseFee),
		RequiredMaxFee: required,
		MaxPriorityFee: priority,
		MaxCost:        maxCost,
	}, nil
}

// MaxPriorityFee calculates the capped aggregate priority fee.
func (tx *FrameTx) MaxPriorityFee(baseFee, blobBaseFee *big.Int, blobGas uint64) (*big.Int, error) {
	budget, err := tx.FeeBudget(baseFee, blobBaseFee, blobGas)
	if err != nil {
		return nil, err
	}
	return new(big.Int).Set(budget.MaxPriorityFee), nil
}

// MaxCost calculates the maximum amount collectible at inclusion.
func (tx *FrameTx) MaxCost(baseFee, blobBaseFee *big.Int, blobGas uint64) (*big.Int, error) {
	budget, err := tx.FeeBudget(baseFee, blobBaseFee, blobGas)
	if err != nil {
		return nil, err
	}
	return new(big.Int).Set(budget.MaxCost), nil
}

// ValidateFeeBudget performs the state-dependent fee-budget validity check.
// It is intentionally not part of ValidateStatic, which has no block context.
func (tx *FrameTx) ValidateFeeBudget(baseFee, blobBaseFee *big.Int, blobGas uint64) error {
	_, err := tx.FeeBudget(baseFee, blobBaseFee, blobGas)
	return err
}

// SettleFees calculates the EIP-8141 inclusion settlement:
//
//	base_fee_paid = gas_used * base_fee_per_gas
//	              + blob_gas * blob_base_fee
//	priority_fee_paid = min(
//	    max_priority_fee_per_gas * gas_used,
//	    max_cost - base_fee_paid,
//	)
//	payer_refund = max_cost - base_fee_paid - priority_fee_paid
//
// This helper does not credit the coinbase, burn base fees, or update state.
func (tx *FrameTx) SettleFees(gasUsed uint64, baseFee, blobBaseFee *big.Int, blobGas uint64) (*FrameFeeSettlement, error) {
	budget, err := tx.FeeBudget(baseFee, blobBaseFee, blobGas)
	if err != nil {
		return nil, err
	}
	if gasUsed > budget.MaxGas {
		return nil, fmt.Errorf("%w: gas_used %d max_gas %d", ErrFrameTxGasUsedTooHigh, gasUsed, budget.MaxGas)
	}

	baseFeePaid := new(big.Int).Mul(new(big.Int).SetUint64(gasUsed), baseFee)
	blobFeePaid := new(big.Int).Mul(new(big.Int).SetUint64(blobGas), blobBaseFee)
	baseFeePaid.Add(baseFeePaid, blobFeePaid)

	remaining := new(big.Int).Sub(budget.MaxCost, baseFeePaid)
	if remaining.Sign() < 0 {
		return nil, fmt.Errorf("%w: base_fee_paid %v max_cost %v", ErrFrameTxSettlementUnderflow, baseFeePaid, budget.MaxCost)
	}

	rawPriority := new(big.Int).Mul(tx.Fees.MaxPriorityFeePerGas.ToBig(), new(big.Int).SetUint64(gasUsed))
	priorityFeePaid := new(big.Int).Set(rawPriority)
	if priorityFeePaid.Cmp(remaining) > 0 {
		priorityFeePaid.Set(remaining)
	}
	payerRefund := new(big.Int).Sub(remaining, priorityFeePaid)

	reconstructed := new(big.Int).Add(baseFeePaid, priorityFeePaid)
	reconstructed.Add(reconstructed, payerRefund)
	if reconstructed.Cmp(budget.MaxCost) != 0 || payerRefund.Sign() < 0 {
		return nil, fmt.Errorf("%w: settlement does not reconstruct max_cost", ErrFrameTxSettlementUnderflow)
	}

	return &FrameFeeSettlement{
		MaxCost:         new(big.Int).Set(budget.MaxCost),
		BaseFeePaid:     baseFeePaid,
		PriorityFeePaid: priorityFeePaid,
		PayerRefund:     payerRefund,
	}, nil
}
