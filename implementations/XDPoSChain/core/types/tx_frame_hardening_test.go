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
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
)

// frameTxJSONMap returns the JSON object form of a frame transaction so tests
// can mutate individual fields without hand-writing the whole payload.
func frameTxJSONMap(t *testing.T, tx *Transaction) map[string]interface{} {
	t.Helper()
	data, err := tx.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var obj map[string]interface{}
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("decode marshalled JSON: %v", err)
	}
	return obj
}

func unmarshalFrameTxObject(t *testing.T, obj map[string]interface{}) error {
	t.Helper()
	data, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("re-marshal JSON: %v", err)
	}
	var tx Transaction
	return tx.UnmarshalJSON(data)
}

func frameJSONAt(obj map[string]interface{}, i int) map[string]interface{} {
	return obj["frames"].([]interface{})[i].(map[string]interface{})
}

func signatureJSONAt(obj map[string]interface{}, i int) map[string]interface{} {
	return obj["signatures"].([]interface{})[i].(map[string]interface{})
}

func TestFrameTxJSONMaxPriorityFeeOverflow(t *testing.T) {
	overflow := "0x1" + strings.Repeat("0", 64) // 2^256
	maxUint256 := "0x" + strings.Repeat("f", 64)

	for _, field := range []string{"maxPriorityFeePerGas", "maxFee"} {
		obj := frameTxJSONMap(t, NewTx(testFrameTx()))
		obj[field] = overflow
		err := unmarshalFrameTxObject(t, obj)
		if err == nil {
			t.Fatalf("%s: 2^256 value accepted", field)
		}
		if !strings.Contains(err.Error(), "overflows uint256") &&
			!strings.Contains(err.Error(), "> 256 bits") {
			t.Fatalf("%s: unexpected error: %v", field, err)
		}

		obj = frameTxJSONMap(t, NewTx(testFrameTx()))
		obj[field] = maxUint256
		if err := unmarshalFrameTxObject(t, obj); err != nil {
			t.Fatalf("%s: 2^256-1 value rejected: %v", field, err)
		}
	}
}

func TestFrameTxUint256FromJSONOverflow(t *testing.T) {
	huge := new(big.Int).Lsh(big.NewInt(1), 256)
	if _, err := uint256FromJSON(huge, "maxPriorityFeePerGas"); err == nil ||
		!strings.Contains(err.Error(), "overflows uint256") {
		t.Fatalf("2^256 accepted: err=%v", err)
	}
	max := new(big.Int).Sub(huge, big.NewInt(1))
	if got, err := uint256FromJSON(max, "maxPriorityFeePerGas"); err != nil || got == nil {
		t.Fatalf("2^256-1 rejected: %v", err)
	}
	if _, err := uint256FromJSON(nil, "maxFee"); err == nil ||
		!strings.Contains(err.Error(), "missing required field") {
		t.Fatalf("nil value accepted: err=%v", err)
	}
}

func TestFrameTxJSONRejectsEnumOutOfRange(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]interface{})
		want   error
	}{
		{"mode reserved", func(o map[string]interface{}) {
			frameJSONAt(o, 0)["mode"] = "0x3"
		}, ErrFrameTxInvalidMode},
		{"mode exceeds uint8", func(o map[string]interface{}) {
			frameJSONAt(o, 0)["mode"] = "0x100"
		}, ErrFrameTxInvalidMode},
		{"flags reserved", func(o map[string]interface{}) {
			frameJSONAt(o, 0)["flags"] = "0x8"
		}, ErrFrameTxInvalidFlags},
		{"flags exceeds uint8", func(o map[string]interface{}) {
			frameJSONAt(o, 0)["flags"] = "0x100"
		}, ErrFrameTxInvalidFlags},
		{"scheme reserved", func(o map[string]interface{}) {
			signatureJSONAt(o, 0)["scheme"] = "0x3"
		}, ErrFrameTxInvalidSigScheme},
		{"scheme exceeds uint8", func(o map[string]interface{}) {
			signatureJSONAt(o, 0)["scheme"] = "0x100"
		}, ErrFrameTxInvalidSigScheme},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj := frameTxJSONMap(t, NewTx(testFrameTx()))
			tc.mutate(obj)
			err := unmarshalFrameTxObject(t, obj)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestFrameTxJSONAcceptsValidEnumRanges(t *testing.T) {
	for _, mode := range []string{"0x0", "0x1", "0x2"} {
		obj := frameTxJSONMap(t, NewTx(testFrameTx()))
		frameJSONAt(obj, 0)["mode"] = mode
		if err := unmarshalFrameTxObject(t, obj); err != nil {
			t.Fatalf("mode %s rejected: %v", mode, err)
		}
	}
	for flags := 0; flags < 8; flags++ {
		obj := frameTxJSONMap(t, NewTx(testFrameTx()))
		frameJSONAt(obj, 0)["flags"] = "0x" + big.NewInt(int64(flags)).Text(16)
		if err := unmarshalFrameTxObject(t, obj); err != nil {
			t.Fatalf("flags %d rejected: %v", flags, err)
		}
	}
	for _, scheme := range []string{"0x0", "0x1", "0x2"} {
		obj := frameTxJSONMap(t, NewTx(testFrameTx()))
		signatureJSONAt(obj, 0)["scheme"] = scheme
		if err := unmarshalFrameTxObject(t, obj); err != nil {
			t.Fatalf("scheme %s rejected: %v", scheme, err)
		}
	}
}

func TestFrameTxMarshalNilFieldsNoPanic(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*FrameTx)
	}{
		{"nil chain id", func(tx *FrameTx) { tx.ChainID = nil }},
		{"nil fee fields", func(tx *FrameTx) {
			tx.Fees.MaxFee = nil
			tx.Fees.MaxPriorityFeePerGas = nil
		}},
		{"nil frame value", func(tx *FrameTx) { tx.Frames[0].Value = nil }},
		{"empty transaction", func(tx *FrameTx) { *tx = FrameTx{} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame := testFrameTx()
			tc.mutate(frame)
			// Bypass NewTx's copy/normalization so nil fields stay nil.
			data, err := (&Transaction{inner: frame}).MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if len(data) == 0 {
				t.Fatal("MarshalJSON returned empty payload")
			}
		})
	}
}

func TestFrameTxNilJSONMarshallingRejectedOnDecode(t *testing.T) {
	frame := testFrameTx()
	frame.ChainID = nil
	// Bypass NewTx's copy/normalization so the nil field stays nil.
	data, err := (&Transaction{inner: frame}).MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var decoded Transaction
	if err := decoded.UnmarshalJSON(data); err == nil {
		t.Fatal("transaction with nil chain id decoded without error")
	}
}

func TestFrameTxMalformedSignerLengths(t *testing.T) {
	base := testFrameTx()
	for _, scheme := range []uint8{SigSchemeSecp256k1, SigSchemeP256} {
		for _, n := range []int{1, 19, 21, 32} {
			tx := base.copy().(*FrameTx)
			tx.Signatures[0].Scheme = scheme
			tx.Signatures[0].Signer = bytes.Repeat([]byte{0x11}, n)
			if _, ok := tx.ResolvedSigner(&tx.Signatures[0]); ok {
				t.Fatalf("scheme %d: malformed signer length %d resolved", scheme, n)
			}
			if err := tx.ValidateSignatures(); err == nil {
				t.Fatalf("scheme %d: malformed signer length %d accepted", scheme, n)
			}
		}
	}
}

func TestFrameTxResolvedSignerLengths(t *testing.T) {
	tx := testFrameTx()
	tx.Signatures[0].Scheme = SigSchemeSecp256k1

	tx.Signatures[0].Signer = nil
	if got, ok := tx.ResolvedSigner(&tx.Signatures[0]); !ok || got != tx.Sender {
		t.Fatalf("empty signer: got %v ok=%v, want tx.sender %v", got, ok, tx.Sender)
	}

	explicit := common.HexToAddress("0x1234567890123456789012345678901234567890")
	tx.Signatures[0].Signer = explicit.Bytes()
	if got, ok := tx.ResolvedSigner(&tx.Signatures[0]); !ok || got != explicit {
		t.Fatalf("explicit signer: got %v ok=%v, want %v", got, ok, explicit)
	}
}

func TestFrameTxMalformedSignatureData(t *testing.T) {
	for _, scheme := range []uint8{SigSchemeSecp256k1, SigSchemeP256} {
		for _, n := range []int{0, 1, 64, 127, 129} {
			tx := testFrameTx()
			tx.Signatures[0].Scheme = scheme
			tx.Signatures[0].Signer = nil
			tx.Signatures[0].Msg = nil
			tx.Signatures[0].Signature = make([]byte, n)
			if tx.ValidateSignature(&tx.Signatures[0], tx.SigHash()) {
				t.Fatalf("scheme %d: malformed signature length %d accepted", scheme, n)
			}
		}
	}
}

func TestFrameTxMalformedMsgLength(t *testing.T) {
	tx := testFrameTx()
	for _, n := range []int{1, 31, 33} {
		sig := tx.Signatures[0]
		sig.Scheme = SigSchemeSecp256k1
		sig.Msg = make([]byte, n)
		if tx.ValidateSignature(&sig, tx.SigHash()) {
			t.Fatalf("msg length %d accepted", n)
		}
	}
}

func TestFrameTxNoSignaturesValid(t *testing.T) {
	tx := testFrameTx()
	tx.Signatures = nil
	if err := tx.ValidateSignatures(); err != nil {
		t.Fatalf("empty signature list rejected: %v", err)
	}
}

func TestFrameTxNilSignatureRejected(t *testing.T) {
	tx := testFrameTx()
	if tx.ValidateSignature(nil, tx.SigHash()) {
		t.Fatal("nil signature accepted")
	}
	if _, ok := tx.ResolvedSigner(nil); ok {
		t.Fatal("nil signature resolved to a signer")
	}
}

func TestFrameTxSignerNilChainIDNoPanic(t *testing.T) {
	signer := NewPragueSigner(big.NewInt(1))
	tx := NewTx(&FrameTx{})
	if _, err := signer.Sender(tx); !errors.Is(err, ErrInvalidChainId) {
		t.Fatalf("got %v, want ErrInvalidChainId", err)
	}
}
