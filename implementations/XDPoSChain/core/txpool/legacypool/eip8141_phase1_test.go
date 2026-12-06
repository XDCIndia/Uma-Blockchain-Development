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

package legacypool

import (
	"errors"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/core"
	"github.com/XinFinOrg/XDPoSChain/core/types"
	"github.com/holiman/uint256"
)

func TestLegacyPoolStillRejectsFrameTx(t *testing.T) {
	pool, _ := setupPool()
	defer pool.Close()

	tx := types.NewTx(&types.FrameTx{ChainID: uint256.NewInt(1)})
	if err := pool.ValidateTxBasics(tx); !errors.Is(err, core.ErrTxTypeNotSupported) {
		t.Fatalf("legacy pool accepted FrameTx or returned unexpected error: %v", err)
	}
}
