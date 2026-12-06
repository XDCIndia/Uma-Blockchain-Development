// Copyright 2026 The XDPoSChain Authors
// This file is part of the XDPoSChain library.
//
// The XDPoSChain library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package types

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"math/big"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/crypto"
	"github.com/holiman/uint256"
)

func testFrameTx() *FrameTx {
	target := common.HexToAddress("0x00000000000000000000000000000000deadbeef")
	return &FrameTx{
		ChainID: uint256.NewInt(8669409671),
		Nonce:   7,
		Sender:  common.HexToAddress("0x1111111111111111111111111111111111111111"),
		Frames: []Frame{
			{
				Mode:   FrameModeVerify,
				Flags:  FrameFlagApprovePayment | FrameFlagApproveExecution,
				Target: nil,
				Limits: FrameGasLimits{Execution: 100000, State: 0},
				Value:  new(uint256.Int),
				Data:   []byte{},
			},
			{
				Mode:   FrameModeSender,
				Flags:  0,
				Target: &target,
				Limits: FrameGasLimits{Execution: 50000, State: 0},
				Value:  uint256.NewInt(1000),
				Data:   []byte{0x01, 0x02, 0x03},
			},
		},
		Signatures: []FrameSignature{
			{
				Scheme:    SigSchemeSecp256k1,
				Signer:    nil,
				Msg:       nil,
				Signature: make([]byte, 65),
			},
		},
		Fees: FrameTxFees{
			MaxFee:               uint256.NewInt(1_000_000_000_000),
			MaxPriorityFeePerGas: uint256.NewInt(2_000_000_000),
		},
		BlobVersionedHashes: nil,
	}
}

func TestFrameTxRLPRoundTrip(t *testing.T) {
	orig := testFrameTx()
	tx := NewTx(orig)

	// Binary round-trip.
	enc, err := tx.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary: %v", err)
	}
	if enc[0] != FrameTxType {
		t.Fatalf("expected type byte 0x06, got 0x%02x", enc[0])
	}
	var decoded Transaction
	if err := decoded.UnmarshalBinary(enc); err != nil {
		t.Fatalf("UnmarshalBinary: %v", err)
	}
	ft := decoded.inner.(*FrameTx)
	if ft.Nonce != orig.Nonce || ft.Sender != orig.Sender {
		t.Fatalf("header fields mismatch")
	}
	if ft.ChainID.Cmp(orig.ChainID) != 0 {
		t.Fatalf("chain id mismatch")
	}
	if len(ft.Frames) != 2 {
		t.Fatalf("frame count mismatch: %d", len(ft.Frames))
	}
	if ft.Frames[0].Target != nil {
		t.Fatalf("frame 0 target should be nil")
	}
	wantTarget := common.HexToAddress("0x00000000000000000000000000000000deadbeef")
	if ft.Frames[1].Target == nil || *ft.Frames[1].Target != wantTarget {
		t.Fatalf("frame 1 target mismatch")
	}
	if ft.Frames[1].Value.Uint64() != 1000 {
		t.Fatalf("frame 1 value mismatch")
	}
	if !bytes.Equal(ft.Frames[1].Data, []byte{0x01, 0x02, 0x03}) {
		t.Fatalf("frame 1 data mismatch")
	}
	if ft.Fees.MaxFee.Cmp(orig.Fees.MaxFee) != 0 {
		t.Fatalf("maxFee mismatch")
	}
	if len(ft.Signatures) != 1 || ft.Signatures[0].Scheme != SigSchemeSecp256k1 {
		t.Fatalf("signature mismatch")
	}
	// Hash stability across encode/decode.
	if tx.Hash() != decoded.Hash() {
		t.Fatalf("hash mismatch after round-trip")
	}
}

func TestFrameTxJSONRoundTrip(t *testing.T) {
	tx := NewTx(testFrameTx())
	data, err := tx.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var decoded Transaction
	if err := decoded.UnmarshalJSON(data); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	ft := decoded.inner.(*FrameTx)
	if ft.Sender != testFrameTx().Sender || ft.Nonce != 7 {
		t.Fatalf("JSON round-trip field mismatch")
	}
	if len(ft.Frames) != 2 || ft.Frames[1].Limits.Execution != 50000 {
		t.Fatalf("JSON frame mismatch")
	}
}

func TestFrameTxStaticValidation(t *testing.T) {
	ok := testFrameTx()
	if err := ok.ValidateStatic(); err != nil {
		t.Fatalf("valid tx rejected: %v", err)
	}

	mutate := func(f func(*FrameTx)) *FrameTx {
		tx := testFrameTx().copy().(*FrameTx)
		f(tx)
		return tx
	}
	cases := []struct {
		name string
		tx   *FrameTx
		want error
	}{
		{"no frames", mutate(func(tx *FrameTx) { tx.Frames = nil }), ErrFrameTxNoFrames},
		{"too many frames", mutate(func(tx *FrameTx) {
			tx.Frames = make([]Frame, 65)
			for i := range tx.Frames {
				tx.Frames[i] = Frame{Mode: FrameModeDefault, Value: new(uint256.Int)}
			}
		}), ErrFrameTxTooManyFrames},
		{"bad mode", mutate(func(tx *FrameTx) { tx.Frames[0].Mode = 3 }), ErrFrameTxInvalidMode},
		{"bad flags", mutate(func(tx *FrameTx) { tx.Frames[0].Flags = 8 }), ErrFrameTxInvalidFlags},
		{"value in verify", mutate(func(tx *FrameTx) {
			tx.Frames[0].Value = uint256.NewInt(1)
		}), ErrFrameTxValueInNonSender},
		{"state gas nonzero", mutate(func(tx *FrameTx) {
			tx.Frames[0].Limits.State = 1
		}), ErrFrameTxStateGas},
		{"blobs rejected", mutate(func(tx *FrameTx) {
			tx.BlobVersionedHashes = []common.Hash{{0x01}}
		}), ErrFrameTxBlobHashes},
		{"approve-exec wrong target", mutate(func(tx *FrameTx) {
			other := common.HexToAddress("0x2222222222222222222222222222222222222222")
			tx.Frames[0].Target = &other
		}), ErrFrameTxApproveScopeTarget},
		{"atomic on verify", mutate(func(tx *FrameTx) {
			tx.Frames[0].Flags |= FrameFlagAtomicBatch
		}), ErrFrameTxAtomicVerify},
		{"atomic on last", mutate(func(tx *FrameTx) {
			tx.Frames[1].Flags |= FrameFlagAtomicBatch
		}), ErrFrameTxAtomicLast},
		{"bad sig scheme", mutate(func(tx *FrameTx) {
			tx.Signatures[0].Scheme = 9
		}), ErrFrameTxInvalidSigScheme},
		{"arbitrary with signer", mutate(func(tx *FrameTx) {
			tx.Signatures[0].Scheme = SigSchemeArbitrary
			tx.Signatures[0].Signer = make([]byte, 20)
		}), ErrFrameTxInvalidSigSigner},
		{"bad msg length", mutate(func(tx *FrameTx) {
			tx.Signatures[0].Msg = make([]byte, 16)
		}), ErrFrameTxInvalidSigMsg},
		{"zero msg digest", mutate(func(tx *FrameTx) {
			tx.Signatures[0].Msg = make([]byte, 32)
		}), ErrFrameTxZeroMsgDigest},
	}
	for _, tc := range cases {
		if err := tc.tx.ValidateStatic(); !errorsIs(err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
}

func errorsIs(err, target error) bool {
	if target == nil {
		return err == nil
	}
	if err == nil {
		return false
	}
	return bytes.Contains([]byte(err.Error()), []byte(target.Error()))
}

func TestFrameTxSigHashElision(t *testing.T) {
	tx := testFrameTx()
	// Empty-msg signature bytes must be elided to their length in the hash.
	h1 := tx.SigHash()

	// Same tx but signature bytes differ (same length) -> same hash.
	tx2 := testFrameTx()
	tx2.Signatures[0].Signature = make([]byte, 65)
	for i := range tx2.Signatures[0].Signature {
		tx2.Signatures[0].Signature[i] = 0xff
	}
	if h1 != tx2.SigHash() {
		t.Fatalf("elided signature bytes must not change the sig hash")
	}
	// Different length -> different hash.
	tx3 := testFrameTx()
	tx3.Signatures[0].Signature = make([]byte, 64)
	if h1 == tx3.SigHash() {
		t.Fatalf("signature length must be committed in the sig hash")
	}
	// Explicit msg -> raw bytes committed.
	tx4 := testFrameTx()
	tx4.Signatures[0].Msg = bytes.Repeat([]byte{0x42}, 32)
	tx5 := testFrameTx()
	tx5.Signatures[0].Msg = bytes.Repeat([]byte{0x42}, 32)
	tx5.Signatures[0].Signature[0] = 0xaa
	if tx4.SigHash() == tx5.SigHash() {
		t.Fatalf("explicit-msg signature bytes must change the sig hash")
	}
}

func signFrameTxK1(t *testing.T, tx *FrameTx, key *ecdsa.PrivateKey) []byte {
	t.Helper()
	h := tx.SigHash()
	sig, err := crypto.Sign(h[:], key)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	// Normalize to low-s per EIP-2 (flip recovery id when negating s).
	sBig := new(big.Int).SetBytes(sig[32:64])
	halfN := new(big.Int).Rsh(secp256k1N, 1)
	if sBig.Cmp(halfN) > 0 {
		sBig.Sub(secp256k1N, sBig)
		sBytes := sBig.Bytes()
		for i := 32; i < 64; i++ {
			sig[i] = 0
		}
		copy(sig[64-len(sBytes):64], sBytes)
		sig[64] ^= 1
	}
	// EIP-8141 layout: v || r || s
	out := make([]byte, 65)
	out[0] = sig[64]
	copy(out[1:33], sig[0:32])
	copy(out[33:65], sig[32:64])
	return out
}

func TestFrameTxSecp256k1Validation(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	tx := testFrameTx()
	tx.Sender = sender
	tx.Signatures = []FrameSignature{{
		Scheme:    SigSchemeSecp256k1,
		Signature: signFrameTxK1(t, tx, key),
	}}
	if err := tx.ValidateSignatures(); err != nil {
		t.Fatalf("valid secp256k1 signature rejected: %v", err)
	}

	// Wrong signer (explicit signer not matching key).
	bad := tx.copy().(*FrameTx)
	bad.Signatures[0].Signer = common.HexToAddress("0x9999999999999999999999999999999999999999").Bytes()
	if err := bad.ValidateSignatures(); err == nil {
		t.Fatalf("wrong-signer signature accepted")
	}
	// Corrupted signature.
	bad2 := tx.copy().(*FrameTx)
	bad2.Signatures[0].Signature[10] ^= 0xff
	if err := bad2.ValidateSignatures(); err == nil {
		t.Fatalf("corrupted signature accepted")
	}
	// Wrong length.
	bad3 := tx.copy().(*FrameTx)
	bad3.Signatures[0].Signature = bad3.Signatures[0].Signature[:64]
	if err := bad3.ValidateSignatures(); err == nil {
		t.Fatalf("64-byte secp256k1 signature accepted")
	}
	// High-s rejected: craft sig with s > N/2.
	bad4 := tx.copy().(*FrameTx)
	sBig := new(big.Int).Rsh(secp256k1N, 1)
	sBig.Add(sBig, common.Big1) // N/2 + 1
	sB := sBig.Bytes()
	for i := range bad4.Signatures[0].Signature[33:65] {
		bad4.Signatures[0].Signature[33+i] = 0
	}
	copy(bad4.Signatures[0].Signature[65-len(sB):], sB)
	if err := bad4.ValidateSignatures(); err == nil {
		t.Fatalf("high-s secp256k1 signature accepted")
	}
}

func TestFrameTxP256Validation(t *testing.T) {
	// Generate a P256 key, sign the tx sig hash.
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	qx := priv.PublicKey.X.Bytes()
	qy := priv.PublicKey.Y.Bytes()
	qx = append(make([]byte, 32-len(qx)), qx...)
	qy = append(make([]byte, 32-len(qy)), qy...)
	signer := common.BytesToAddress(crypto.Keccak256(append(qx, qy...))[12:])

	tx := testFrameTx()
	tx.Sender = signer
	// Assign the P256 signature slot BEFORE hashing: the elided signature
	// length (128 vs 65) is committed in the canonical signature hash.
	tx.Signatures = []FrameSignature{{
		Scheme:    SigSchemeP256,
		Signature: make([]byte, 128),
	}}
	hash := tx.SigHash()
	r, s, err := ecdsa.Sign(rand.Reader, priv, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	// Enforce low-s.
	halfN := new(big.Int).Rsh(p256OrderN, 1)
	if s.Cmp(halfN) > 0 {
		s.Sub(p256OrderN, s)
	}
	sigBytes := make([]byte, 128)
	rb, sb := r.Bytes(), s.Bytes()
	copy(sigBytes[32-len(rb):32], rb)
	copy(sigBytes[64-len(sb):64], sb)
	copy(sigBytes[64:96], qx)
	copy(sigBytes[96:128], qy)
	copy(tx.Signatures[0].Signature, sigBytes)
	if err := tx.ValidateSignatures(); err != nil {
		t.Fatalf("valid P256 signature rejected: %v", err)
	}

	// Tampered.
	bad := tx.copy().(*FrameTx)
	bad.Signatures[0].Signature[5] ^= 0x01
	if err := bad.ValidateSignatures(); err == nil {
		t.Fatalf("tampered P256 signature accepted")
	}
	// Wrong signer binding.
	bad2 := tx.copy().(*FrameTx)
	bad2.Sender = common.HexToAddress("0x8888888888888888888888888888888888888888")
	if err := bad2.ValidateSignatures(); err == nil {
		t.Fatalf("P256 signature with mismatched signer accepted")
	}
}

func TestFrameTxGasComputations(t *testing.T) {
	tx := testFrameTx()
	intrinsic, err := tx.IntrinsicGas()
	if err != nil {
		t.Fatal(err)
	}
	// 12000 + 2*475 + frame data (3 bytes, nonzero: 3*4*4=48)
	// + sig data: signer(0) + msg(0) + signature(65 bytes elided: floor 4*65=260 tokens * 4 = 1040)
	// + sig verify (secp256k1 = 2800) + value transfer (6000)
	want := uint64(12000) + 2*475 + 48 + 1040 + 2800 + 6000
	if intrinsic != want {
		t.Fatalf("intrinsic gas: got %d want %d", intrinsic, want)
	}
	floor, err := tx.CalldataFloorGas()
	if err != nil {
		t.Fatal(err)
	}
	// floor: 12000 + 950 + 2800 + 6000 + 16*floorTokens
	// floorTokens = 4*(data 3 + signer 0 + msg 0 + sig 65) = 272
	wantFloor := uint64(12000) + 950 + 2800 + 6000 + 16*272
	if floor != wantFloor {
		t.Fatalf("floor gas: got %d want %d", floor, wantFloor)
	}
	std := tx.StandardGasLimit()
	if std != intrinsic+100000+50000 {
		t.Fatalf("standard gas limit: got %d", std)
	}
	if tx.MaxGas() != std {
		t.Fatalf("max gas should be standard limit when no state gas: got %d", tx.MaxGas())
	}
}

func TestFrameTxSignerIntegration(t *testing.T) {
	key, _ := crypto.GenerateKey()
	sender := crypto.PubkeyToAddress(key.PublicKey)
	chainID := big.NewInt(8669409671)
	tx := NewTx(testFrameTx())
	ft := tx.inner.(*FrameTx)
	ft.Sender = sender
	ft.ChainID = uint256.MustFromBig(chainID)
	ft.Signatures[0].Signature = signFrameTxK1(t, ft, key)

	signer := LatestSignerForChainID(chainID)
	from, err := Sender(signer, tx)
	if err != nil {
		t.Fatalf("Sender: %v", err)
	}
	if from != sender {
		t.Fatalf("sender mismatch: %v != %v", from, sender)
	}
	// Signer hash must equal SigHash.
	if signer.Hash(tx) != ft.SigHash() {
		t.Fatalf("signer hash != SigHash")
	}
}
