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

package crypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"math/big"
)

// p256N is the secp256r1 (NIST P-256) curve order.
var p256N, _ = new(big.Int).SetString("ffffffff00000000ffffffffffffffffbce6faada7179e84f3b9cac2fc632551", 16)

// P256Verify verifies an ECDSA signature over the secp256r1 curve per
// RIP-7212 / EIP-8141 P256 signature validation.
//
// msg is the 32-byte message hash. r, s are the signature scalars. qx, qy are
// the public key coordinates. All inputs must be non-nil.
//
// Note: per the EIP-8141 specification, high-s signatures are accepted by
// P256VERIFY itself; the low-s restriction is enforced by the caller (frame
// transaction signature validation).
func P256Verify(msg []byte, r, s, qx, qy *big.Int) bool {
	if len(msg) != 32 || r == nil || s == nil || qx == nil || qy == nil {
		return false
	}
	// Reject out-of-range scalars.
	if r.Sign() <= 0 || r.Cmp(p256N) >= 0 || s.Sign() <= 0 || s.Cmp(p256N) >= 0 {
		return false
	}
	curve := elliptic.P256()
	if !curve.IsOnCurve(qx, qy) {
		return false
	}
	pub := &ecdsa.PublicKey{Curve: curve, X: qx, Y: qy}
	return ecdsa.Verify(pub, msg, r, s)
}

// P256N returns the secp256r1 curve order.
func P256N() *big.Int {
	return new(big.Int).Set(p256N)
}
