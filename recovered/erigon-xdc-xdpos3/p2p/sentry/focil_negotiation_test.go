// Copyright 2026 The Erigon Authors
// This file is part of Erigon.
//
// Erigon is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// Stage 5 — FOCIL capability negotiation tests.
//
// The negotiation mirrors geth eth/handler.go + eth/peer.go:
//
//	remoteCapabilities = CapabilityFOCIL  if negotiatedVersion == xdpos3 (101)
//	peerCapabilities   = ourCapabilities & remoteCapabilities
//
// where ourCapabilities = CapabilityFOCIL iff the local chain's FOCIL fork
// is active. There is NO capability field on the wire: the 5-field legacy
// statusData packet is unchanged, so xdpos2/100 (and all legacy eth) peers
// are backward-compatible — they simply never set the bit.

package sentry

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erigontech/erigon/p2p/protocols/eth"
)

// resetFOCILHook restores the global FOCIL activation probe after a test.
func resetFOCILHook(t *testing.T) {
	t.Helper()
	focilActiveMu.RLock()
	prev := focilActiveFn
	focilActiveMu.RUnlock()
	SetFOCILActiveFunc(prev)
}

// withFOCIL sets the local FOCIL activation probe for the duration of a test.
func withFOCIL(t *testing.T, active bool) {
	t.Helper()
	SetFOCILActiveFunc(func() bool { return active })
	t.Cleanup(func() { resetFOCILHook(t) })
}

// TestNegotiateCapabilities_LocalActive verifies the matrix when the local
// chain has FOCIL active: the bit is set only for xdpos3/101 peers.
func TestNegotiateCapabilities_LocalActive(t *testing.T) {
	withFOCIL(t, true)

	assert.Equal(t, eth.CapabilityFOCIL, NegotiateCapabilities(eth.XDPOS3),
		"xdpos3/101 peer on a FOCIL-active chain must negotiate CapabilityFOCIL")

	// Legacy and standard eth versions must NOT negotiate FOCIL.
	for _, v := range []uint{eth.XDPOS2, 68, 69} {
		assert.Equal(t, uint32(0), NegotiateCapabilities(v),
			"version %d must not negotiate FOCIL even when the local chain is active", v)
	}
}

// TestNegotiateCapabilities_LocalInactive verifies the backward-compatibility
// guarantee: a pre-FOCIL chain never advertises the capability, even to
// xdpos3/101 peers.
func TestNegotiateCapabilities_LocalInactive(t *testing.T) {
	withFOCIL(t, false)

	assert.Equal(t, uint32(0), NegotiateCapabilities(eth.XDPOS3),
		"xdpos3/101 peer on a pre-FOCIL chain must NOT negotiate CapabilityFOCIL")
	for _, v := range []uint{eth.XDPOS2, 68, 69} {
		assert.Equal(t, uint32(0), NegotiateCapabilities(v))
	}
}

// TestNegotiateCapabilities_NilHookDefaultsInactive verifies that an
// uninstalled hook (nil) is treated as FOCIL-inactive — the safe default for
// chains with no FOCILRound configured, e.g. during early startup or on
// non-XDC chains.
func TestNegotiateCapabilities_NilHookDefaultsInactive(t *testing.T) {
	SetFOCILActiveFunc(nil)
	t.Cleanup(func() { resetFOCILHook(t) })

	assert.Equal(t, uint32(0), NegotiateCapabilities(eth.XDPOS3),
		"nil FOCIL hook must default to inactive (capabilities=0)")
}

// TestPeerInfo_SupportsFOCIL verifies the per-peer capability accessors used
// by the broadcast routing path.
func TestPeerInfo_SupportsFOCIL(t *testing.T) {
	pi := &PeerInfo{}
	require.Equal(t, uint32(0), pi.Capabilities(), "zero-value PeerInfo has no capabilities")
	require.False(t, pi.SupportsFOCIL())

	pi.SetCapabilities(eth.CapabilityFOCIL)
	assert.Equal(t, eth.CapabilityFOCIL, pi.Capabilities())
	assert.True(t, pi.SupportsFOCIL())
}

// TestLocalFOCILActive_UnavailableProbe verifies the fail-closed behavior of
// the shared activation probe: a nil probe (unavailable, e.g. non-XDC chain or
// pre-startup) reports false, so neither advertisement nor negotiation can
// ever claim FOCIL support without a working probe.
func TestLocalFOCILActive_UnavailableProbe(t *testing.T) {
	SetFOCILActiveFunc(nil)
	t.Cleanup(func() { resetFOCILHook(t) })

	assert.False(t, localFOCILActive(), "nil probe must fail closed (localFOCILActive)")
	assert.False(t, LocalFOCILActive(), "nil probe must fail closed (exported LocalFOCILActive)")
	// And the negotiation that consumes it must therefore yield no capability
	// even for an xdpos3/101 peer.
	assert.Equal(t, uint32(0), NegotiateCapabilities(eth.XDPOS3),
		"unavailable probe must yield capabilities=0 even for xdpos3/101")
}

// TestAdvertisementNegotiationConsistency pins the Stage-6 invariant: the
// advertisement gate (backend.go, via LocalFOCILActive) and the handshake
// negotiation (NegotiateCapabilities) consult the SAME probe, so a peer only
// ever sees CapabilityFOCIL when the advertisement gate would also have
// advertised xdpos3/101. They cannot disagree.
func TestAdvertisementNegotiationConsistency(t *testing.T) {
	cases := []struct {
		name        string
		localActive bool
		version     uint
		advertise   bool // whether xdpos3/101 is in the advertised set
		negotiated  uint32
	}{
		{"active+101", true, eth.XDPOS3, true, eth.CapabilityFOCIL},
		{"active+100", true, eth.XDPOS2, true, 0},
		{"inactive+101", false, eth.XDPOS3, false, 0},
		{"inactive+100", false, eth.XDPOS2, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withFOCIL(t, tc.localActive)
			// Advertisement decision (mirrors backend gate): advertise 101 iff
			// LocalFOCILActive().
			advertised := LocalFOCILActive()
			assert.Equal(t, tc.advertise, advertised, "advertisement gate")
			// Negotiation decision: only an xdpos3/101 peer on an active chain
			// gets the capability.
			assert.Equal(t, tc.negotiated, NegotiateCapabilities(tc.version), "negotiation")
			// Consistency: if 101 is advertised but the peer negotiated a
			// non-101 version, no capability is granted (pre-fork peers).
			if advertised && tc.version != eth.XDPOS3 {
				assert.Equal(t, uint32(0), NegotiateCapabilities(tc.version),
					"non-101 peer must not receive CapabilityFOCIL even when active")
			}
		})
	}
}
