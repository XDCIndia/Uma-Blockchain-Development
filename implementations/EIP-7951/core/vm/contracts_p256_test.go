// Copyright 2026 The XDPoSChain Authors
// This file is part of the XDPoSChain library.
//
// The XDPoSChain library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package vm

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/crypto"
	"github.com/XinFinOrg/XDPoSChain/params"
)

func TestP256VerifyPrecompile(t *testing.T) {
	p := &p256Verify{}
	if p.Name() != "P256VERIFY" {
		t.Fatalf("name: %s", p.Name())
	}
	if g := p.RequiredGas(nil); g != params.P256VerifyGas {
		t.Fatalf("gas: %d want %d", g, params.P256VerifyGas)
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	msg := crypto.Keccak256([]byte("hello xdc"))
	r, s, err := ecdsa.Sign(rand.Reader, priv, msg)
	if err != nil {
		t.Fatal(err)
	}

	input := make([]byte, 160)
	copy(input[0:32], msg)
	rb, sb := r.Bytes(), s.Bytes()
	qxb, qyb := priv.PublicKey.X.Bytes(), priv.PublicKey.Y.Bytes()
	copy(input[64-len(rb):64], rb)
	copy(input[96-len(sb):96], sb)
	copy(input[128-len(qxb):128], qxb)
	copy(input[160-len(qyb):160], qyb)

	// Valid signature -> 32-byte 0x01.
	out, err := p.Run(input)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, common.LeftPadBytes([]byte{1}, 32)) {
		t.Fatalf("valid signature not accepted: %x", out)
	}

	// Invalid signature -> empty output.
	input[40] ^= 0x01
	out, err = p.Run(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 0 {
		t.Fatalf("invalid signature accepted: %x", out)
	}

	// Malformed length -> empty output.
	out, err = p.Run(input[:100])
	if err != nil || len(out) != 0 {
		t.Fatalf("malformed input: out=%x err=%v", out, err)
	}

	// Point not on curve -> empty output.
	input2 := make([]byte, 160)
	copy(input2[0:32], msg)
	copy(input2[32:64], input[32:64])
	copy(input2[64:96], input[64:96])
	copy(input2[96:128], bytes.Repeat([]byte{0x01}, 32)) // bogus qx
	copy(input2[128:160], bytes.Repeat([]byte{0x02}, 32))
	out, err = p.Run(input2)
	if err != nil || len(out) != 0 {
		t.Fatalf("off-curve key accepted: out=%x err=%v", out, err)
	}
}

func TestP256VerifyHighSAcceptedByPrecompile(t *testing.T) {
	// RIP-7212 precompile itself accepts high-s (EIP-8141 enforces low-s at
	// the transaction validation layer, not in the precompile).
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	msg := crypto.Keccak256([]byte("high-s"))
	r, s, _ := ecdsa.Sign(rand.Reader, priv, msg)
	n := elliptic.P256().Params().N
	halfN := new(big.Int).Rsh(n, 1)
	if s.Cmp(halfN) <= 0 {
		s = new(big.Int).Sub(n, s) // make it high-s
	}
	input := make([]byte, 160)
	copy(input[0:32], msg)
	rb, sb := r.Bytes(), s.Bytes()
	qxb, qyb := priv.PublicKey.X.Bytes(), priv.PublicKey.Y.Bytes()
	copy(input[64-len(rb):64], rb)
	copy(input[96-len(sb):96], sb)
	copy(input[128-len(qxb):128], qxb)
	copy(input[160-len(qyb):160], qyb)
	p := &p256Verify{}
	out, err := p.Run(input)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, common.LeftPadBytes([]byte{1}, 32)) {
		t.Fatalf("high-s signature should be accepted by precompile: %x", out)
	}
}

// eip7951TestVector mirrors the official EIP-7951 test-vector JSON. The file is
// stored verbatim at testdata/precompiles/eip7951_p256verify.json so the exact
// upstream input, expected output, gas, and name fields are preserved.
//
// Source: https://github.com/ethereum/EIPs/blob/master/assets/eip-7951/test-vectors.json
// Provenance: added in ethereum/EIPs commit d386b29b5a31bd5cfd8d21bbf4e8a0c87734085e
// (2025-07-01), the commit that introduced EIP-7951. The file is unmodified;
// its SHA-256 is 6ed75dffbc0dd70defc7aceb7299df75dfb2a18184fbac229482c0a4b6601d6d.
// The vectors derive from Wycheproof plus explicit invalid-public-key and
// reference-point cases. RIP-7212 predates this file and has no separate JSON
// vector set; EIP-7951 intentionally carries its interface forward.
type eip7951TestVector struct {
	Input       string `json:"Input"`
	Expected    string `json:"Expected"`
	Gas         uint64 `json:"Gas"`
	Name        string `json:"Name"`
	NoBenchmark bool   `json:"NoBenchmark"`
}

func loadEIP7951Vectors(t *testing.T) []eip7951TestVector {
	t.Helper()
	data, err := os.ReadFile("testdata/precompiles/eip7951_p256verify.json")
	if err != nil {
		t.Fatalf("read EIP-7951 test vectors: %v", err)
	}
	var vectors []eip7951TestVector
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatalf("decode EIP-7951 test vectors: %v", err)
	}
	if len(vectors) == 0 {
		t.Fatal("EIP-7951 test-vector file is empty")
	}
	return vectors
}

// TestP256VerifyEIP7951Vectors runs every official EIP-7951 test vector. The
// vector set is the canonical conformance suite referenced by EIP-7951 and is
// derived from Wycheproof plus explicit invalid-public-key/reference-point
// cases. RIP-7212 predates this file and has no separate JSON vector set; its
// interface is intentionally carried forward by EIP-7951.
func TestP256VerifyEIP7951Vectors(t *testing.T) {
	vectors := loadEIP7951Vectors(t)
	p := &p256Verify{}

	// EIP-7951's normative text specifies 6900 gas, but the official vector
	// file still records the RIP-7212 schedule (Gas: 3450). XDC currently
	// implements the RIP-7212 cost (params.P256VerifyGas), so pin that here to
	// make any upstream change in either direction visible.
	for i, v := range vectors {
		if v.Gas != params.P256VerifyGas {
			t.Fatalf("vector %d (%q): gas %d, precompile %d", i, v.Name, v.Gas, params.P256VerifyGas)
		}
	}

	for i, v := range vectors {
		i, v := i, v
		t.Run(fmt.Sprintf("%03d_%s", i, v.Name), func(t *testing.T) {
			input, err := hex.DecodeString(v.Input)
			if err != nil {
				t.Fatalf("decode input: %v", err)
			}
			if len(input) != 160 {
				t.Fatalf("input length %d, want 160", len(input))
			}
			out, err := p.Run(input)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := hex.EncodeToString(out); got != v.Expected {
				t.Fatalf("output %q, want %q", got, v.Expected)
			}
		})
	}
}

// TestP256VerifyEIP7951InputValidation covers the input-validation rules in
// EIP-7951 that the JSON vector file does not exercise directly: exact input
// length, scalar bounds, field-element bounds, and the point-at-infinity
// encoding. Expected outputs are dictated by the EIP specification.
func TestP256VerifyEIP7951InputValidation(t *testing.T) {
	vectors := loadEIP7951Vectors(t)
	var base []byte
	for _, v := range vectors {
		if v.Expected == "0000000000000000000000000000000000000000000000000000000000000001" {
			decoded, err := hex.DecodeString(v.Input)
			if err != nil {
				t.Fatalf("decode base vector: %v", err)
			}
			base = decoded
			break
		}
	}
	if len(base) != 160 {
		t.Fatal("no valid 160-byte base vector found")
	}

	p := &p256Verify{}
	wantValid := common.LeftPadBytes([]byte{1}, 32)
	out, err := p.Run(base)
	if err != nil || !bytes.Equal(out, wantValid) {
		t.Fatalf("base vector invalid: out=%x err=%v", out, err)
	}

	expectFailure := func(t *testing.T, name string, input []byte) {
		t.Helper()
		out, err := p.Run(input)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
		if len(out) != 0 {
			t.Fatalf("%s: expected empty output, got %x", name, out)
		}
	}

	for _, n := range []int{0, 1, 159, 161, 320} {
		input := make([]byte, n)
		copy(input, base)
		expectFailure(t, fmt.Sprintf("length %d", n), input)
	}

	setScalar := func(dst []byte, v *big.Int) {
		for i := range dst {
			dst[i] = 0
		}
		b := v.Bytes()
		copy(dst[len(dst)-len(b):], b)
	}
	mutate := func(name string, f func([]byte)) {
		input := append([]byte(nil), base...)
		f(input)
		expectFailure(t, name, input)
	}

	order := crypto.P256N()
	fieldP := elliptic.P256().Params().P
	mutate("r zero", func(in []byte) { setScalar(in[32:64], new(big.Int)) })
	mutate("r equals order", func(in []byte) { setScalar(in[32:64], order) })
	mutate("s zero", func(in []byte) { setScalar(in[64:96], new(big.Int)) })
	mutate("s equals order", func(in []byte) { setScalar(in[64:96], order) })
	mutate("point at infinity", func(in []byte) {
		setScalar(in[96:128], new(big.Int))
		setScalar(in[128:160], new(big.Int))
	})
	mutate("qx equals field modulus", func(in []byte) { setScalar(in[96:128], fieldP) })
	mutate("qy equals field modulus", func(in []byte) { setScalar(in[128:160], fieldP) })
}
