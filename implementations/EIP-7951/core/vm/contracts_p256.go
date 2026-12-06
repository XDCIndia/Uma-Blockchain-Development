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

package vm

import (
	"math/big"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/crypto"
	"github.com/XinFinOrg/XDPoSChain/params"
)

// P256VerifyPrecompileAddress is the RIP-7212 P256VERIFY precompile address (0x100).
var P256VerifyPrecompileAddress = common.BytesToAddress([]byte{0x01, 0x00})

// p256Verify implements the RIP-7212 P256VERIFY precompile (secp256r1
// signature verification).
//
// Input: 160 bytes = msg(32) || r(32) || s(32) || qx(32) || qy(32)
// Output: 32-byte 0x01 if the signature is valid; empty return otherwise.
//
// Per RIP-7212 the precompile itself accepts both low-s and high-s
// signatures; the EIP-8141 frame transaction signature path enforces the
// low-s restriction separately.
type p256Verify struct{}

func (c *p256Verify) Name() string {
	return "P256VERIFY"
}

func (c *p256Verify) RequiredGas(input []byte) uint64 {
	return params.P256VerifyGas
}

func (c *p256Verify) Run(input []byte) ([]byte, error) {
	const inputLen = 160
	if len(input) != inputLen {
		return nil, nil
	}
	msg := input[0:32]
	r := new(big.Int).SetBytes(input[32:64])
	s := new(big.Int).SetBytes(input[64:96])
	qx := new(big.Int).SetBytes(input[96:128])
	qy := new(big.Int).SetBytes(input[128:160])
	if !crypto.P256Verify(msg, r, s, qx, qy) {
		return nil, nil
	}
	return common.LeftPadBytes([]byte{1}, 32), nil
}
