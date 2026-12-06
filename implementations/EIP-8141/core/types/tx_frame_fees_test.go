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
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	commonmath "github.com/XinFinOrg/XDPoSChain/common/math"
	"github.com/XinFinOrg/XDPoSChain/params"
	"github.com/holiman/uint256"
)

func frameFeeTestTx(t *testing.T, maxFee, maxTip *big.Int) *FrameTx {
	t.Helper()
	tx := testFrameTx()
	tx.Fees.MaxFee = uint256.MustFromBig(maxFee)
	tx.Fees.MaxPriorityFeePerGas = uint256.MustFromBig(maxTip)
	return tx
}

func frameFeeRequired(t *testing.T, tx *FrameTx, baseFee *big.Int) *big.Int {
	t.Helper()
	maxGas, err := tx.MaxGasChecked()
	if err != nil {
		t.Fatal(err)
	}
	return new(big.Int).Mul(new(big.Int).SetUint64(maxGas), baseFee)
}

func TestFrameTxFeeBudgetVectors(t *testing.T) {
	baseFee := big.NewInt(12_500_000_000)
	zero := new(big.Int)
	rawTip := big.NewInt(2_000_000_000)
	probe := testFrameTx()
	maxGas, err := probe.MaxGasChecked()
	if err != nil {
		t.Fatal(err)
	}
	required := frameFeeRequired(t, probe, baseFee)
	rawPriority := new(big.Int).Mul(rawTip, new(big.Int).SetUint64(maxGas))

	tests := []struct {
		name            string
		maxFee          *big.Int
		maxTip          *big.Int
		wantPriority    *big.Int
		wantErr         error
		wantTipAboveAvg bool
	}{
		{
			name:         "exact required with zero tip",
			maxFee:       new(big.Int).Set(required),
			maxTip:       new(big.Int),
			wantPriority: new(big.Int),
		},
		{
			name:         "uncapped aggregate tip",
			maxFee:       new(big.Int).Add(required, rawPriority),
			maxTip:       rawTip,
			wantPriority: new(big.Int).Set(rawPriority),
		},
		{
			name:         "capped aggregate tip",
			maxFee:       new(big.Int).Sub(new(big.Int).Add(required, rawPriority), big.NewInt(1)),
			maxTip:       rawTip,
			wantPriority: new(big.Int).Sub(rawPriority, big.NewInt(1)),
		},
		{
			name:            "raw tip above average budget remains valid",
			maxFee:          new(big.Int).Add(required, big.NewInt(1000)),
			maxTip:          new(big.Int).SetUint64(1_000_000_000_000),
			wantPriority:    big.NewInt(1000),
			wantTipAboveAvg: true,
		},
		{
			name:    "max fee below required",
			maxFee:  new(big.Int).Sub(required, big.NewInt(1)),
			maxTip:  rawTip,
			wantErr: ErrFrameTxMaxFeeTooLow,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tx := frameFeeTestTx(t, tc.maxFee, tc.maxTip)
			budget, err := tx.FeeBudget(baseFee, zero, 0)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error: got %v want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if budget.RequiredMaxFee.Cmp(required) != 0 {
				t.Fatalf("required max fee: got %v want %v", budget.RequiredMaxFee, required)
			}
			if budget.MaxPriorityFee.Cmp(tc.wantPriority) != 0 {
				t.Fatalf("max priority fee: got %v want %v", budget.MaxPriorityFee, tc.wantPriority)
			}
			wantCost := new(big.Int).Add(required, tc.wantPriority)
			if budget.MaxCost.Cmp(wantCost) != 0 {
				t.Fatalf("max cost: got %v want %v", budget.MaxCost, wantCost)
			}
			if budget.MaxCost.Cmp(budget.MaxFee) > 0 {
				t.Fatalf("max cost %v exceeds max fee %v", budget.MaxCost, budget.MaxFee)
			}
			if tc.wantTipAboveAvg {
				average := new(big.Int).Div(budget.MaxFee, new(big.Int).SetUint64(budget.MaxGas))
				if tc.maxTip.Cmp(average) <= 0 {
					t.Fatalf("test setup: raw tip %v is not above average %v", tc.maxTip, average)
				}
			}
			gotPriority, err := tx.MaxPriorityFee(baseFee, zero, 0)
			if err != nil || gotPriority.Cmp(tc.wantPriority) != 0 {
				t.Fatalf("MaxPriorityFee: got %v err %v want %v", gotPriority, err, tc.wantPriority)
			}
			gotCost, err := tx.MaxCost(baseFee, zero, 0)
			if err != nil || gotCost.Cmp(wantCost) != 0 {
				t.Fatalf("MaxCost: got %v err %v want %v", gotCost, err, wantCost)
			}
		})
	}
}

func TestFrameTxFeeBudgetArgumentValidation(t *testing.T) {
	tx := frameFeeTestTx(t, big.NewInt(1_000_000), big.NewInt(1))
	zero := new(big.Int)
	if _, err := tx.FeeBudget(nil, zero, 0); !errors.Is(err, ErrFrameTxNilBaseFee) {
		t.Fatalf("nil base fee: got %v", err)
	}
	if _, err := tx.FeeBudget(zero, nil, 0); !errors.Is(err, ErrFrameTxNilBaseFee) {
		t.Fatalf("nil blob base fee: got %v", err)
	}
	if _, err := tx.FeeBudget(big.NewInt(-1), zero, 0); !errors.Is(err, ErrFrameTxNegativeBaseFee) {
		t.Fatalf("negative base fee: got %v", err)
	}
	if _, err := tx.FeeBudget(zero, big.NewInt(-1), 0); !errors.Is(err, ErrFrameTxNegativeBaseFee) {
		t.Fatalf("negative blob base fee: got %v", err)
	}
}

func TestFrameTxRequiredMaxFee(t *testing.T) {
	baseFee := big.NewInt(10)
	blobBaseFee := big.NewInt(7)
	blobGas := uint64(3)
	tx := testFrameTx()
	maxGas, err := tx.MaxGasChecked()
	if err != nil {
		t.Fatal(err)
	}
	want := new(big.Int).Mul(new(big.Int).SetUint64(maxGas), baseFee)
	want.Add(want, new(big.Int).Mul(new(big.Int).SetUint64(blobGas), blobBaseFee))

	got, err := tx.RequiredMaxFee(baseFee, blobBaseFee, blobGas)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cmp(want) != 0 {
		t.Fatalf("required max fee: got %v want %v", got, want)
	}
	// RequiredMaxFee is usable before max_fee is checked; an insufficient
	// max_fee must not make this primitive fail.
	tx.Fees.MaxFee = uint256.NewInt(1)
	got, err = tx.RequiredMaxFee(baseFee, blobBaseFee, blobGas)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cmp(want) != 0 {
		t.Fatalf("required max fee with low max_fee: got %v want %v", got, want)
	}
}

func TestFrameTxFeeBudgetIncludesBlobShape(t *testing.T) {
	baseFee := big.NewInt(10)
	blobBaseFee := big.NewInt(7)
	blobGas := uint64(3)
	tx := testFrameTx()
	maxGas, err := tx.MaxGasChecked()
	if err != nil {
		t.Fatal(err)
	}
	required := new(big.Int).Mul(new(big.Int).SetUint64(maxGas), baseFee)
	required.Add(required, new(big.Int).Mul(new(big.Int).SetUint64(blobGas), blobBaseFee))
	tx = frameFeeTestTx(t, required, new(big.Int))

	budget, err := tx.FeeBudget(baseFee, blobBaseFee, blobGas)
	if err != nil {
		t.Fatal(err)
	}
	if budget.RequiredMaxFee.Cmp(required) != 0 {
		t.Fatalf("required max fee: got %v want %v", budget.RequiredMaxFee, required)
	}
	if err := tx.ValidateFeeBudget(baseFee, blobBaseFee, blobGas); err != nil {
		t.Fatalf("valid fee budget rejected: %v", err)
	}
	if err := tx.ValidateFeeBudget(baseFee, blobBaseFee, blobGas+1); !errors.Is(err, ErrFrameTxMaxFeeTooLow) {
		t.Fatalf("invalid fee budget accepted: %v", err)
	}
}

func TestFrameTxFeeBudgetOverflow(t *testing.T) {
	tx := testFrameTx()
	tx.Frames[0].Limits.Execution = math.MaxUint64
	if _, err := tx.MaxGasChecked(); !errors.Is(err, ErrFrameTxFeeOverflow) {
		t.Fatalf("MaxGasChecked: got %v", err)
	}
	tx = frameFeeTestTx(t, big.NewInt(1_000_000), big.NewInt(1))
	tx.Frames[0].Limits.Execution = math.MaxUint64
	if _, err := tx.FeeBudget(big.NewInt(1), new(big.Int), 0); !errors.Is(err, ErrFrameTxFeeOverflow) {
		t.Fatalf("FeeBudget: got %v", err)
	}
}

func TestFrameTxSettlementVectors(t *testing.T) {
	baseFee := big.NewInt(12_500_000_000)
	zero := new(big.Int)
	rawTip := big.NewInt(2_000_000_000)
	probe := testFrameTx()
	maxGas, err := probe.MaxGasChecked()
	if err != nil {
		t.Fatal(err)
	}
	required := frameFeeRequired(t, probe, baseFee)
	rawPriority := new(big.Int).Mul(rawTip, new(big.Int).SetUint64(maxGas))

	tests := []struct {
		name         string
		remaining    *big.Int
		gasUsed      uint64
		maxTip       *big.Int
		wantPriority *big.Int
	}{
		{
			name:         "partial gas uncapped tip",
			remaining:    new(big.Int).Mul(rawPriority, big.NewInt(2)),
			gasUsed:      maxGas / 2,
			maxTip:       rawTip,
			wantPriority: new(big.Int).Mul(rawTip, new(big.Int).SetUint64(maxGas/2)),
		},
		{
			name:      "partial gas capped by remaining base budget",
			remaining: new(big.Int),
			gasUsed:   maxGas / 2,
			maxTip:    big.NewInt(1_000_000_000_000),
			// With max_fee equal to required_max_fee, the settlement cap is
			// the unused base-fee budget at the actual gas usage.
			wantPriority: new(big.Int).Mul(new(big.Int).SetUint64(maxGas-maxGas/2), baseFee),
		},
		{
			name:         "full gas uncapped tip",
			remaining:    new(big.Int).Mul(rawPriority, big.NewInt(2)),
			gasUsed:      maxGas,
			maxTip:       rawTip,
			wantPriority: new(big.Int).Set(rawPriority),
		},
		{
			name:         "full gas capped tip",
			remaining:    big.NewInt(1_000_000),
			gasUsed:      maxGas,
			maxTip:       rawTip,
			wantPriority: big.NewInt(1_000_000),
		},
		{
			name:         "zero gas used",
			remaining:    big.NewInt(1_000_000),
			gasUsed:      0,
			maxTip:       rawTip,
			wantPriority: new(big.Int),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			maxFee := new(big.Int).Add(required, tc.remaining)
			tx := frameFeeTestTx(t, maxFee, tc.maxTip)
			budget, err := tx.FeeBudget(baseFee, zero, 0)
			if err != nil {
				t.Fatal(err)
			}
			settlement, err := tx.SettleFees(tc.gasUsed, baseFee, zero, 0)
			if err != nil {
				t.Fatal(err)
			}
			wantBase := new(big.Int).Mul(new(big.Int).SetUint64(tc.gasUsed), baseFee)
			if settlement.BaseFeePaid.Cmp(wantBase) != 0 {
				t.Fatalf("base fee paid: got %v want %v", settlement.BaseFeePaid, wantBase)
			}
			if settlement.PriorityFeePaid.Cmp(tc.wantPriority) != 0 {
				t.Fatalf("priority fee paid: got %v want %v", settlement.PriorityFeePaid, tc.wantPriority)
			}
			wantRefund := new(big.Int).Sub(budget.MaxCost, wantBase)
			wantRefund.Sub(wantRefund, tc.wantPriority)
			if settlement.PayerRefund.Cmp(wantRefund) != 0 {
				t.Fatalf("payer refund: got %v want %v", settlement.PayerRefund, wantRefund)
			}
			if settlement.PayerRefund.Sign() < 0 {
				t.Fatalf("negative payer refund: %v", settlement.PayerRefund)
			}
			sum := new(big.Int).Add(settlement.BaseFeePaid, settlement.PriorityFeePaid)
			sum.Add(sum, settlement.PayerRefund)
			if sum.Cmp(settlement.MaxCost) != 0 {
				t.Fatalf("settlement invariant failed: %v != %v", sum, settlement.MaxCost)
			}
		})
	}
}

func TestFrameTxSettlementIncludesBlobShape(t *testing.T) {
	baseFee := big.NewInt(10)
	blobBaseFee := big.NewInt(7)
	blobGas := uint64(3)
	gasUsed := uint64(100)
	tx := testFrameTx()
	maxGas, err := tx.MaxGasChecked()
	if err != nil {
		t.Fatal(err)
	}
	required := new(big.Int).Mul(new(big.Int).SetUint64(maxGas), baseFee)
	required.Add(required, new(big.Int).Mul(new(big.Int).SetUint64(blobGas), blobBaseFee))
	tx = frameFeeTestTx(t, required, new(big.Int))

	settlement, err := tx.SettleFees(gasUsed, baseFee, blobBaseFee, blobGas)
	if err != nil {
		t.Fatal(err)
	}
	wantBase := new(big.Int).Mul(new(big.Int).SetUint64(gasUsed), baseFee)
	wantBase.Add(wantBase, new(big.Int).Mul(new(big.Int).SetUint64(blobGas), blobBaseFee))
	if settlement.BaseFeePaid.Cmp(wantBase) != 0 {
		t.Fatalf("base fee paid: got %v want %v", settlement.BaseFeePaid, wantBase)
	}
	if settlement.PriorityFeePaid.Sign() != 0 {
		t.Fatalf("unexpected priority fee with zero tip: %v", settlement.PriorityFeePaid)
	}
	// The exact max_gas budget refunds the unused base-fee portion when
	// actual gas usage is below max_gas.
	wantRefund := new(big.Int).Sub(required, wantBase)
	if settlement.PayerRefund.Cmp(wantRefund) != 0 {
		t.Fatalf("payer refund: got %v want %v", settlement.PayerRefund, wantRefund)
	}
}

func TestFrameTxSettlementRejectsGasAboveMax(t *testing.T) {
	baseFee := big.NewInt(1)
	tx := frameFeeTestTx(t, big.NewInt(1_000_000), big.NewInt(1))
	maxGas, err := tx.MaxGasChecked()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.SettleFees(maxGas+1, baseFee, new(big.Int), 0); !errors.Is(err, ErrFrameTxGasUsedTooHigh) {
		t.Fatalf("gas above max accepted: %v", err)
	}
}

func TestFrameTxEffectiveGasPriceUsesCappedTip(t *testing.T) {
	baseFee := big.NewInt(12_500_000_000)
	zero := new(big.Int)
	probe := testFrameTx()
	maxGas, err := probe.MaxGasChecked()
	if err != nil {
		t.Fatal(err)
	}
	required := frameFeeRequired(t, probe, baseFee)
	// Leave only max_gas wei for the aggregate priority fee, so the capped
	// per-gas tip is 1 even though the raw per-gas tip is 2 gwei.
	tx := frameFeeTestTx(t, new(big.Int).Add(required, new(big.Int).SetUint64(maxGas)), big.NewInt(2_000_000_000))
	budget, err := tx.FeeBudget(baseFee, zero, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantTipPerGas := new(big.Int).Div(budget.MaxPriorityFee, new(big.Int).SetUint64(maxGas))
	want := new(big.Int).Add(baseFee, wantTipPerGas)
	if got := tx.effectiveGasPrice(new(big.Int), baseFee); got.Cmp(want) != 0 {
		t.Fatalf("effective gas price: got %v want %v", got, want)
	}
	if tx.Fees.MaxPriorityFeePerGas.ToBig().Cmp(wantTipPerGas) <= 0 {
		t.Fatalf("test setup: raw tip %v is not above capped tip %v", tx.Fees.MaxPriorityFeePerGas.ToBig(), wantTipPerGas)
	}
	average := tx.AverageFeeBudgetPerGas()
	if average.Cmp(new(big.Int).Div(uint256.MustFromBig(budget.MaxFee).ToBig(), new(big.Int).SetUint64(maxGas))) != 0 {
		t.Fatalf("average fee budget mismatch: %v", average)
	}
	// The average budget is display/sorting-only; the raw tip is the per-gas
	// value exposed by GASPRICE-style callers.
	if got := tx.gasPrice(); got.Cmp(average) != 0 {
		t.Fatalf("display gas price: got %v want average %v", got, average)
	}
	if got := tx.gasFeeCap(); got.Cmp(average) != 0 {
		t.Fatalf("display fee cap: got %v want average %v", got, average)
	}
	if got := tx.gasTipCap(); got.Cmp(tx.Fees.MaxPriorityFeePerGas.ToBig()) != 0 {
		t.Fatalf("raw tip: got %v want %v", got, tx.Fees.MaxPriorityFeePerGas.ToBig())
	}
}

func TestFrameTxEffectiveGasPriceDeterministicFailure(t *testing.T) {
	baseFee := big.NewInt(1)

	// max_fee below required_max_fee cannot produce a GASPRICE value.
	tx := frameFeeTestTx(t, new(big.Int), big.NewInt(1))
	if got := tx.effectiveGasPrice(new(big.Int), baseFee); got.Sign() != 0 {
		t.Fatalf("invalid fee budget produced gas price %v", got)
	}

	// Missing fee fields are likewise reported as zero, not a panic.
	nilFees := testFrameTx()
	nilFees.Fees.MaxFee = nil
	if got := nilFees.effectiveGasPrice(new(big.Int), baseFee); got.Sign() != 0 {
		t.Fatalf("missing max_fee produced gas price %v", got)
	}
	nilTip := testFrameTx()
	nilTip.Fees.MaxPriorityFeePerGas = nil
	if got := NewTx(nilTip).GasTipCap(); got.Sign() != 0 {
		t.Fatalf("missing max_priority_fee_per_gas produced tip %v", got)
	}
}

func TestFrameTxValidateStaticGasCap(t *testing.T) {
	intrinsic, err := testFrameTx().IntrinsicGas()
	if err != nil {
		t.Fatal(err)
	}

	exact := testFrameTx()
	exact.Frames[1].Limits.Execution = 0
	exact.Frames[0].Limits.Execution = params.MaxTxGas - intrinsic
	if err := exact.ValidateStatic(); err != nil {
		t.Fatalf("transaction at exact EIP-7825 cap rejected: %v", err)
	}

	over := testFrameTx()
	over.Frames[1].Limits.Execution = 0
	over.Frames[0].Limits.Execution = params.MaxTxGas - intrinsic + 1
	if err := over.ValidateStatic(); !errors.Is(err, ErrFrameTxGasCapExceeded) {
		t.Fatalf("transaction above EIP-7825 cap: got %v", err)
	}
}

func TestFrameTxGasAccessors(t *testing.T) {
	tx := testFrameTx()
	std := tx.StandardGasLimit()
	maxGas := tx.MaxGas()
	if maxGas != std {
		t.Fatalf("max gas %d != standard gas %d when floor does not bind", maxGas, std)
	}
	if got := NewTx(tx).Gas(); got != maxGas {
		t.Fatalf("Transaction.Gas: got %d want %d", got, maxGas)
	}

	floorBound := testFrameTx()
	floorBound.Frames[1].Data = make([]byte, 100_000)
	std = floorBound.StandardGasLimit()
	maxGas = floorBound.MaxGas()
	if maxGas <= std {
		t.Fatalf("floor should bind: max gas %d standard gas %d", maxGas, std)
	}
	floorTx := NewTx(floorBound)
	if got := floorTx.Gas(); got != maxGas {
		t.Fatalf("floor-bound Transaction.Gas: got %d want %d", got, maxGas)
	}
	data, err := floorTx.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Gas commonmath.HexOrDecimal64 `json:"gas"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if uint64(decoded.Gas) != maxGas {
		t.Fatalf("JSON gas: got %d want %d", decoded.Gas, maxGas)
	}

	overflow := testFrameTx()
	overflow.Frames[0].Limits.Execution = math.MaxUint64
	if _, err := overflow.MaxGasChecked(); !errors.Is(err, ErrFrameTxFeeOverflow) {
		t.Fatalf("MaxGasChecked overflow: got %v", err)
	}
	if got := overflow.MaxGas(); got != math.MaxUint64 {
		t.Fatalf("overflow MaxGas: got %d want saturation", got)
	}
	if got := NewTx(overflow).Gas(); got != math.MaxUint64 {
		t.Fatalf("overflow Transaction.Gas: got %d want saturation", got)
	}
}

func TestFrameTxGasOverflowBoundaries(t *testing.T) {
	tx := testFrameTx()
	tx.Frames[0].Limits.Execution = math.MaxUint64
	if _, err := tx.StandardGasLimitChecked(); !errors.Is(err, ErrFrameTxFeeOverflow) {
		t.Fatalf("StandardGasLimitChecked overflow: got %v", err)
	}
	if got := tx.StandardGasLimit(); got != math.MaxUint64 {
		t.Fatalf("overflow StandardGasLimit: got %d want saturation", got)
	}

	tx.Frames[1].Limits.Execution = 1
	if _, err := tx.TotalExecutionLimitChecked(); !errors.Is(err, ErrFrameTxFeeOverflow) {
		t.Fatalf("TotalExecutionLimitChecked overflow: got %v", err)
	}

	floorState := testFrameTx()
	floorState.Frames[0].Limits.State = math.MaxUint64
	if _, err := floorState.MaxGasChecked(); !errors.Is(err, ErrFrameTxFeeOverflow) {
		t.Fatalf("floor plus state overflow: got %v", err)
	}

	static := testFrameTx()
	static.Frames[0].Limits.Execution = math.MaxUint64
	static.Frames[1].Limits.Execution = math.MaxUint64
	if err := static.ValidateStatic(); !errors.Is(err, ErrFrameTxGasOverflow) {
		t.Fatalf("ValidateStatic total frame gas overflow: got %v", err)
	}
}

func TestFrameTxCostUsesAggregateFeeBudget(t *testing.T) {
	tx := testFrameTx()
	tx.Fees.MaxFee = uint256.NewInt(10_000)
	tx.Fees.MaxPriorityFeePerGas = uint256.NewInt(1)
	want := new(big.Int).Add(big.NewInt(10_000), tx.TotalValue())
	if got := NewTx(tx).Cost(); got.Cmp(want) != 0 {
		t.Fatalf("FrameTx Cost: got %v want %v", got, want)
	}

	// An unvalidated frame transaction with no max_fee must not panic; its
	// cost degrades to the value bound.
	empty := testFrameTx()
	empty.Fees.MaxFee = nil
	if got, want := NewTx(empty).Cost(), empty.TotalValue(); got.Cmp(want) != 0 {
		t.Fatalf("FrameTx Cost without max_fee: got %v want %v", got, want)
	}
}

func TestNonFrameTxCostUnchanged(t *testing.T) {
	to := common.HexToAddress("0x00000000000000000000000000000000deadbeef")

	legacy := NewTransaction(1, to, big.NewInt(7), 21_000, big.NewInt(3), nil)
	tests := []struct {
		name string
		tx   *Transaction
		fee  *big.Int
	}{
		{
			name: "legacy",
			tx:   legacy,
			fee:  big.NewInt(3),
		},
		{
			name: "access list",
			tx: NewTx(&AccessListTx{
				ChainID:  big.NewInt(1),
				Nonce:    1,
				GasPrice: big.NewInt(4),
				Gas:      21_000,
				To:       &to,
				Value:    big.NewInt(7),
			}),
			fee: big.NewInt(4),
		},
		{
			name: "dynamic fee",
			tx: NewTx(&DynamicFeeTx{
				ChainID:   big.NewInt(1),
				Nonce:     1,
				GasTipCap: big.NewInt(2),
				GasFeeCap: big.NewInt(5),
				Gas:       21_000,
				To:        &to,
				Value:     big.NewInt(9),
			}),
			fee: big.NewInt(5),
		},
		{
			name: "set code",
			tx: NewTx(&SetCodeTx{
				ChainID:   uint256.NewInt(1),
				Nonce:     1,
				GasTipCap: uint256.NewInt(2),
				GasFeeCap: uint256.NewInt(6),
				Gas:       21_000,
				To:        to,
				Value:     uint256.NewInt(9),
			}),
			fee: big.NewInt(6),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			want := new(big.Int).Add(new(big.Int).Mul(big.NewInt(21_000), tc.fee), tc.tx.Value())
			if got := tc.tx.Cost(); got.Cmp(want) != 0 {
				t.Fatalf("Cost: got %v want %v", got, want)
			}
		})
	}
}

func TestNonFrameTxEffectiveGasPriceUnchanged(t *testing.T) {
	to := common.HexToAddress("0x00000000000000000000000000000000deadbeef")
	baseFee := big.NewInt(10)

	tests := []struct {
		name string
		tx   *Transaction
		want *big.Int
	}{
		{
			name: "legacy",
			tx:   NewTransaction(1, to, big.NewInt(7), 21_000, big.NewInt(3), nil),
			want: big.NewInt(3),
		},
		{
			name: "access list",
			tx: NewTx(&AccessListTx{
				ChainID:  big.NewInt(1),
				Nonce:    1,
				GasPrice: big.NewInt(4),
				Gas:      21_000,
				To:       &to,
				Value:    big.NewInt(7),
			}),
			want: big.NewInt(4),
		},
		{
			name: "dynamic fee",
			tx: NewTx(&DynamicFeeTx{
				ChainID:   big.NewInt(1),
				Nonce:     1,
				GasTipCap: big.NewInt(3),
				GasFeeCap: big.NewInt(20),
				Gas:       21_000,
				To:        &to,
				Value:     big.NewInt(9),
			}),
			want: big.NewInt(13),
		},
		{
			name: "set code",
			tx: NewTx(&SetCodeTx{
				ChainID:   uint256.NewInt(1),
				Nonce:     1,
				GasTipCap: uint256.NewInt(3),
				GasFeeCap: uint256.NewInt(20),
				Gas:       21_000,
				To:        to,
				Value:     uint256.NewInt(9),
			}),
			want: big.NewInt(13),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.tx.EffectiveGasPrice(new(big.Int), baseFee); got.Cmp(tc.want) != 0 {
				t.Fatalf("EffectiveGasPrice: got %v want %v", got, tc.want)
			}
		})
	}
}
