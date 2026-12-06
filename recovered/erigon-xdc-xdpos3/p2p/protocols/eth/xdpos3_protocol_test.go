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

// TestXDPOS3ProtocolConstants verifies the xdpos3/101 protocol constants
// match the Geth reference implementation.
func TestXDPOS3ProtocolConstants(t *testing.T) {
	if XDPOS3 != 101 {
		t.Errorf("XDPOS3 = %d, want 101", XDPOS3)
	}
	if XDCProtocolLengths[XDPOS3] != 229 {
		t.Errorf("XDCProtocolLengths[XDPOS3] = %d, want 229", XDCProtocolLengths[XDPOS3])
	}
}

// TestXDPOS3FOCILMessageCodes verifies FOCIL message codes match Geth.
func TestXDPOS3FOCILMessageCodes(t *testing.T) {
	// Geth: InclusionListMsg = 0xe3
	if XDPoS3InclusionListMsg != 0xe3 {
		t.Errorf("XDPoS3InclusionListMsg = 0x%x, want 0xe3", XDPoS3InclusionListMsg)
	}
	// Geth: VoteWithILMsg = 0xe4
	if XDPoS3VoteWithILMsg != 0xe4 {
		t.Errorf("XDPoS3VoteWithILMsg = 0x%x, want 0xe4", XDPoS3VoteWithILMsg)
	}
}

// TestIsXDCProtocol verifies protocol classification includes XDPOS3.
func TestIsXDCProtocol(t *testing.T) {
	tests := []struct {
		name    string
		version uint
		want    bool
	}{
		{"XDPOS2/100", XDPOS2, true},
		{"XDPOS3/101", XDPOS3, true},
		{"ETH63", ETH63, true},
		{"ETH62", ETH62, true},
		{"ETH68", ETH68, true},
		{"ETH66", ETH66, true},
		{"ETH69", 69, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsXDCProtocol(tt.version); got != tt.want {
				t.Errorf("IsXDCProtocol(%d) = %v, want %v", tt.version, got, tt.want)
			}
		})
	}
}

// TestXDCProtocolToString verifies protocol string representation.
func TestXDCProtocolToString(t *testing.T) {
	if got := XDCProtocolToString[XDPOS3]; got != "xdpos3" {
		t.Errorf("XDCProtocolToString[XDPOS3] = %q, want %q", got, "xdpos3")
	}
	if got := XDCProtocolToString[XDPOS2]; got != "xdpos2" {
		t.Errorf("XDCProtocolToString[XDPOS2] = %q, want %q", got, "xdpos2")
	}
}

// TestProtocolVersionInequality verifies that XDPOS3 != XDPOS2 (no collision).
func TestProtocolVersionInequality(t *testing.T) {
	if XDPOS3 == XDPOS2 {
		t.Error("XDPOS3 and XDPOS2 must not be equal")
	}
	if XDPOS3 <= XDPOS2 {
		t.Errorf("XDPOS3 (%d) should be > XDPOS2 (%d)", XDPOS3, XDPOS2)
	}
}
