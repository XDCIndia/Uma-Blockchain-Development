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

package params

import (
	"math/big"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
)

func TestBuiltInConfigsDoNotEnableEIP8141(t *testing.T) {
	configs := map[string]*ChainConfig{
		"XDCMainnetChainConfig":      XDCMainnetChainConfig,
		"MainnetChainConfig":         MainnetChainConfig,
		"TestnetChainConfig":         TestnetChainConfig,
		"DevnetChainConfig":          DevnetChainConfig,
		"LocalnetChainConfig":        LocalnetChainConfig,
		"AllEthashProtocolChanges":   AllEthashProtocolChanges,
		"AllDevChainProtocolChanges": AllDevChainProtocolChanges,
		"AllCliqueProtocolChanges":   AllCliqueProtocolChanges,
		"TestXDPoSMockChainConfig":   TestXDPoSMockChainConfig,
		"TestChainConfig":            TestChainConfig,
		"MergedTestChainConfig":      MergedTestChainConfig,
	}
	for name, cfg := range configs {
		if cfg == nil {
			t.Fatalf("%s is nil", name)
		}
		if cfg.EIP8141Block != nil {
			t.Fatalf("%s enables EIP8141Block at %v", name, cfg.EIP8141Block)
		}
		for _, num := range []*big.Int{common.Big0, big.NewInt(1), big.NewInt(1 << 20)} {
			if cfg.IsEIP8141(num) {
				t.Fatalf("%s reports EIP8141 active at block %v", name, num)
			}
		}
	}
}
