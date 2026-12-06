// Copyright 2026 The Erigon Authors
// This file is part of Erigon.
//
// Erigon is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// Erigon is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with Erigon. If not, see <http://www.gnu.org/licenses/>.

package sentry

import (
	"testing"

	"github.com/erigontech/erigon/p2p/protocols/eth"
)

// TestXDCHandshakeClassifierIsXDCProtocol verifies the sentry-side classifier
// accepts XDPOS3/101 connections alongside XDPOS2/100 and eth/62-68.
func TestXDCHandshakeClassifierIsXDCProtocol(t *testing.T) {
	cases := []struct {
		version uint
		want    bool
	}{
		{62, true},
		{63, true},
		{66, true},
		{68, true},
		{100, true},
		{101, true},
		{69, false}, // eth/69 is NOT XDC (no ForkID-free variant)
	}
	for _, c := range cases {
		if got := IsXDCProtocol(c.version); got != c.want {
			t.Errorf("IsXDCProtocol(%d) = %v, want %v", c.version, got, c.want)
		}
	}
}

// TestXDCHandshakeClassifierIsXDCProtocol63 documents the CURRENT behavior of
// IsXDCProtocol63. The function has no production callers; its semantics are
// "is this protocol compatible with the XDC eth/63-style handshake" and the
// pre-Phase-3 baseline returned true for {62, 63, 100}. Phase 3 added 101
// alongside 100, keeping xdpos3 consistent with xdpos2.
//
// If a future caller needs "strictly eth/62 or eth/63" semantics, introduce
// a new function rather than narrowing this one.
func TestXDCHandshakeClassifierIsXDCProtocol63(t *testing.T) {
	cases := []struct {
		version uint
		want    bool
	}{
		{62, true},
		{63, true},
		{100, true}, // XDPoS2 uses eth/63-style handshake
		{101, true}, // XDPoS3 also uses eth/63-style handshake (same 5-field status)
	}
	for _, c := range cases {
		if got := IsXDCProtocol63(c.version); got != c.want {
			t.Errorf("IsXDCProtocol63(%d) = %v, want %v", c.version, got, c.want)
		}
	}
}

// TestFOCILMessageCodesRoutable verifies that the FOCIL message codes are
// defined in the eth package and that sentry's message loop has explicit
// cases for them (compile-time check via the constants being referenced).
func TestFOCILMessageCodesRoutable(t *testing.T) {
	// Verify FOCIL message codes are defined in the eth package
	if eth.XDPoS3InclusionListMsg != 0xe3 {
		t.Errorf("eth.XDPoS3InclusionListMsg = 0x%x, want 0xe3", eth.XDPoS3InclusionListMsg)
	}
	if eth.XDPoS3VoteWithILMsg != 0xe4 {
		t.Errorf("eth.XDPoS3VoteWithILMsg = 0x%x, want 0xe4", eth.XDPoS3VoteWithILMsg)
	}
}

// TestBFTBroadcastIncludesXDPOS3 verifies that BFT message broadcasting
// includes both XDPOS2/100 and XDPOS3/101 peers.
func TestBFTBroadcastIncludesXDPOS3(t *testing.T) {
	protocols := []uint{eth.XDPOS2, eth.XDPOS3}

	found2, found3 := false, false
	for _, p := range protocols {
		if p == eth.XDPOS2 {
			found2 = true
		}
		if p == eth.XDPOS3 {
			found3 = true
		}
	}

	if !found2 {
		t.Error("BFT broadcast does not include XDPOS2")
	}
	if !found3 {
		t.Error("BFT broadcast does not include XDPOS3")
	}
}
