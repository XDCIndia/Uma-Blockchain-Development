// Copyright 2026 The Erigon Authors
// This file is part of Erigon.
//
// Erigon is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// Stage 6 — FOCIL fork-gated advertisement tests.
//
// The advertisement gate (node/eth/backend.go) and the handshake capability
// negotiation (p2p/sentry) share one fail-closed activation probe:
// chain.XDPoSConfig.IsFOCIL(round). These tests pin the activation matrix —
// pre-fork, boundary (round == FOCILRound), post-fork, nil configuration and
// an unavailable probe — so advertisement and negotiation can never disagree.

package chain

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
)

func focilConfig(round int64) *XDPoSConfig {
	return &XDPoSConfig{
		V2: &XDPoSV2Config{FOCILRound: big.NewInt(round)},
	}
}

// TestXDPoSConfig_IsFOCIL_ActivationMatrix pins the pre-fork / boundary /
// post-fork behavior of the shared activation probe.
func TestXDPoSConfig_IsFOCIL_ActivationMatrix(t *testing.T) {
	const forkRound = 100
	cfg := focilConfig(forkRound)

	// Pre-fork: rounds below FOCILRound are inactive.
	assert.False(t, cfg.IsFOCIL(0), "round 0 must be pre-fork")
	assert.False(t, cfg.IsFOCIL(1), "round 1 must be pre-fork")
	assert.False(t, cfg.IsFOCIL(forkRound-1), "round forkRound-1 must be pre-fork")

	// Activation boundary: round == FOCILRound is ACTIVE (>=).
	assert.True(t, cfg.IsFOCIL(forkRound), "activation boundary round must be active")

	// Post-fork: rounds above FOCILRound are active.
	assert.True(t, cfg.IsFOCIL(forkRound+1), "post-fork round must be active")
}

// TestXDPoSConfig_IsFOCIL_NilConfiguration verifies the fail-closed behavior
// for every missing piece of configuration.
func TestXDPoSConfig_IsFOCIL_NilConfiguration(t *testing.T) {
	// nil config.
	var nilCfg *XDPoSConfig
	assert.False(t, nilCfg.IsFOCIL(1000), "nil config must fail closed")

	// nil V2 sub-config.
	assert.False(t, (&XDPoSConfig{}).IsFOCIL(1000), "nil V2 must fail closed")

	// nil FOCILRound.
	assert.False(t, (&XDPoSConfig{V2: &XDPoSV2Config{}}).IsFOCIL(1000),
		"nil FOCILRound must fail closed")

	// FOCILRound == 0 (explicitly disabled).
	assert.False(t, focilConfig(0).IsFOCIL(0), "FOCILRound==0 must be disabled")
	assert.False(t, focilConfig(0).IsFOCIL(1000), "FOCILRound==0 must be disabled at any round")
}

// TestConfig_IsFOCIL_Delegation verifies the *Config wrapper delegates to
// XDPoSConfig.IsFOCIL and fails closed on a nil / non-XDPoS config.
func TestConfig_IsFOCIL_Delegation(t *testing.T) {
	var nilCfg *Config
	assert.False(t, nilCfg.IsFOCIL(1000), "nil *Config must fail closed")

	// Non-XDPoS chain (XDPoS == nil) — must fail closed.
	assert.False(t, (&Config{}).IsFOCIL(1000), "non-XDPoS chain must fail closed")

	// XDPoS chain with FOCIL active.
	assert.True(t, (&Config{XDPoS: focilConfig(100)}).IsFOCIL(100))
	assert.False(t, (&Config{XDPoS: focilConfig(100)}).IsFOCIL(99))
}
