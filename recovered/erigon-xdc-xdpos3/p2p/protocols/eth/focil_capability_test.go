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

package eth

import (
	"testing"
)

// TestCapabilityFOCILConstant verifies the FOCIL capability bit matches Geth.
func TestCapabilityFOCILConstant(t *testing.T) {
	// Geth: CapabilityFOCIL = 1 << 0
	if CapabilityFOCIL != 1 {
		t.Errorf("CapabilityFOCIL = %d, want 1 (1<<0)", CapabilityFOCIL)
	}
}

// TestCapabilityString verifies human-readable rendering of capability masks.
func TestCapabilityString(t *testing.T) {
	if got := CapabilityString(0); got != "none" {
		t.Errorf("CapabilityString(0) = %q, want %q", got, "none")
	}
	if got := CapabilityString(CapabilityFOCIL); got != "focil" {
		t.Errorf("CapabilityString(CapabilityFOCIL) = %q, want %q", got, "focil")
	}
	if got := CapabilityString(CapabilityFOCIL | 0x2); got != "focil|0x2" {
		t.Errorf("CapabilityString(CapabilityFOCIL|0x2) = %q, want %q", got, "focil|0x2")
	}
}

// TestSupportsFOCIL verifies the SupportsFOCIL helper function.
func TestSupportsFOCIL(t *testing.T) {
	if !SupportsFOCIL(CapabilityFOCIL) {
		t.Error("SupportsFOCIL(CapabilityFOCIL) should be true")
	}
	if SupportsFOCIL(0) {
		t.Error("SupportsFOCIL(0) should be false")
	}
	if SupportsFOCIL(CapabilityFOCIL<<1) {
		t.Error("SupportsFOCIL(CapabilityFOCIL<<1) should be false")
	}
}

// TestPeerCapabilitiesForVersion verifies the canonical mapping from
// negotiated protocol version to capability bitmask, mirroring geth
// XDPoSChain eth/peer.go Handshake().
func TestPeerCapabilitiesForVersion(t *testing.T) {
	if got := PeerCapabilitiesForVersion(XDPOS3); got != CapabilityFOCIL {
		t.Errorf("PeerCapabilitiesForVersion(XDPOS3) = %d, want CapabilityFOCIL", got)
	}
	if got := PeerCapabilitiesForVersion(XDPOS2); got != 0 {
		t.Errorf("PeerCapabilitiesForVersion(XDPOS2) = %d, want 0", got)
	}
	if got := PeerCapabilitiesForVersion(ETH63); got != 0 {
		t.Errorf("PeerCapabilitiesForVersion(ETH63) = %d, want 0", got)
	}
}
