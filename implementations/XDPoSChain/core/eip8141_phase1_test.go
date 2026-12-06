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

package core

import (
	"errors"
	"math/big"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/core/types"
	"github.com/holiman/uint256"
)

func TestFrameTxRejectedFromGenericExecution(t *testing.T) {
	tx := types.NewTx(&types.FrameTx{ChainID: uint256.NewInt(1)})
	if _, err := TransactionToMessage(tx, nil, nil, nil, nil, nil); !errors.Is(err, ErrTxTypeNotSupported) {
		t.Fatalf("TransactionToMessage accepted FrameTx or returned unexpected error: %v", err)
	}
	if _, _, _, err := ApplyTransactionWithEVM(nil, nil, nil, nil, common.Hash{}, tx, nil, nil, nil); !errors.Is(err, ErrTxTypeNotSupported) {
		t.Fatalf("ApplyTransactionWithEVM accepted FrameTx or returned unexpected error: %v", err)
	}
}

func TestFrameTxRejectedBeforeGenericFeeChecks(t *testing.T) {
	// Build a frame tx whose aggregate fee budget covers the base fee while
	// its raw per-gas tip is above the display-only average budget. A generic
	// txpool-style feeCap >= tip check would reject it; the execution guard
	// must reject it as unsupported instead.
	frame := &types.FrameTx{
		ChainID: uint256.NewInt(1),
		Frames: []types.Frame{{
			Mode:  types.FrameModeDefault,
			Value: new(uint256.Int),
		}},
		Fees: types.FrameTxFees{
			MaxPriorityFeePerGas: uint256.NewInt(1_000_000_000_000),
		},
	}
	maxGas, err := frame.MaxGasChecked()
	if err != nil {
		t.Fatal(err)
	}
	// base_fee = 1, so required_max_fee = max_gas.
	frame.Fees.MaxFee = uint256.NewInt(maxGas + 1)
	tx := types.NewTx(frame)
	if tx.GasFeeCapIntCmp(tx.GasTipCap()) >= 0 {
		t.Fatalf("test setup: fee cap %v is not below raw tip %v", tx.GasFeeCap(), tx.GasTipCap())
	}
	_, err = TransactionToMessage(tx, nil, nil, nil, big.NewInt(1), nil)
	if !errors.Is(err, ErrTxTypeNotSupported) {
		t.Fatalf("unexpected error: %v", err)
	}
	if errors.Is(err, ErrTipAboveFeeCap) {
		t.Fatalf("FrameTx reached generic fee-cap validation: %v", err)
	}
}
