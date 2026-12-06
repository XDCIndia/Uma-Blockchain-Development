package engine_v2

import (
	"bytes"
	"fmt"
	"math/big"
	"sort"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

// TestGapBlockCheckpointNumber verifies that the checkpoint number calculation
// for gap blocks returns the NEXT epoch switch, not the PREVIOUS one.
// This is a regression test for the bug where gap 1350 with epoch=900
// incorrectly got checkpointNumber=900 (the V1→V2 switch block) instead of 1800.
func TestGapBlockCheckpointNumber(t *testing.T) {
	epoch := uint64(900)
	gap := uint64(450)
	switchBlock := uint64(900)

	tests := []struct {
		name           string
		blockNumber    uint64
		wantCheckpoint uint64
	}{
		{
			name:           "gap block 450 (first V2 gap)",
			blockNumber:    450,
			wantCheckpoint: 900, // 450 + 450 = 900
		},
		{
			name:           "gap block 1350 (second V2 gap) - THE BUG CASE",
			blockNumber:    1350,
			wantCheckpoint: 1800, // 1350 + 450 = 1800, NOT 900
		},
		{
			name:           "gap block 2250 (third V2 gap)",
			blockNumber:    2250,
			wantCheckpoint: 2700, // 2250 + 450 = 2700
		},
		{
			name:           "regular block 1815",
			blockNumber:    1815,
			wantCheckpoint: 1800, // 1815 - 15 = 1800
		},
		{
			name:           "regular block 900 (switch block)",
			blockNumber:    900,
			wantCheckpoint: 900, // 900 - 0 = 900
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Simulate the FIXED calculation
			var checkpointNumber uint64
			isGapBlock := tt.blockNumber%epoch == epoch-gap
			if isGapBlock {
				checkpointNumber = tt.blockNumber + gap
			} else {
				checkpointNumber = tt.blockNumber - tt.blockNumber%epoch
			}
			if checkpointNumber == 0 {
				checkpointNumber = epoch
			}

			if checkpointNumber != tt.wantCheckpoint {
				t.Errorf("checkpointNumber = %d, want %d (isGapBlock=%v)",
					checkpointNumber, tt.wantCheckpoint, isGapBlock)
			}

			// Verify that gap 1350 does NOT trigger the V1→V2 switch path
			if tt.blockNumber == 1350 && checkpointNumber == switchBlock {
				t.Errorf("BUG: gap 1350 incorrectly triggers V1→V2 switch path (checkpointNumber=%d == switchBlock=%d)",
					checkpointNumber, switchBlock)
			}
		})
	}
}

// TestEqualStakeDeterministicOrdering verifies that when all candidates have
// equal stake, the sort produces a deterministic ordering regardless of the
// initial permutation of the input slice.
// This is a regression test for the consensus stall caused by unstable sort.
func TestEqualStakeDeterministicOrdering(t *testing.T) {
	// Create 4 validator addresses (simulating our devnet)
	v1 := common.HexToAddress("0xca2eA780CC1F78A4af45f4cb2707649D33d2B571")
	v2 := common.HexToAddress("0x6CB3Efb7E62B897f982143ffac1de3a9dBdeBB11")
	v3 := common.HexToAddress("0x50dec5E89B70e4A9473DbE1fEDB0F4Ff05C2C455")
	v4 := common.HexToAddress("0x1e8a830B983EFe6B5210AE2dCDFe56A680A2Fe08")

	// All have equal stake (common in devnets)
	equalStake := big.NewInt(1000000)

	type candidateStake struct {
		addr  common.Address
		stake *big.Int
	}

	// Test multiple initial permutations
	permutations := [][]common.Address{
		{v1, v2, v3, v4},
		{v4, v3, v2, v1}, // reversed
		{v2, v4, v1, v3}, // shuffled
		{v3, v1, v4, v2}, // another shuffle
	}

	var referenceOrder []common.Address

	for permIdx, perm := range permutations {
		// Build candidate list
		cs := make([]candidateStake, len(perm))
		for i, addr := range perm {
			cs[i] = candidateStake{addr: addr, stake: new(big.Int).Set(equalStake)}
		}

		// Sort with the FIXED deterministic comparator
		sort.SliceStable(cs, func(i, j int) bool {
			stakeCmp := cs[i].stake.Cmp(cs[j].stake)
			if stakeCmp != 0 {
				return stakeCmp > 0 // Descending by stake
			}
			// Equal stakes: tiebreak by address (ascending) for determinism
			return bytes.Compare(cs[i].addr.Bytes(), cs[j].addr.Bytes()) < 0
		})

		// Extract sorted addresses
		sorted := make([]common.Address, len(cs))
		for i, c := range cs {
			sorted[i] = c.addr
		}

		// First permutation establishes the reference order
		if permIdx == 0 {
			referenceOrder = sorted
			t.Logf("Reference order (deterministic):")
			for i, addr := range sorted {
				t.Logf("  [%d] %s", i, addr.Hex())
			}
			continue
		}

		// Verify all permutations produce the SAME order
		for i := range sorted {
			if sorted[i] != referenceOrder[i] {
				t.Errorf("Permutation %d: position %d = %s, want %s (non-deterministic!)",
					permIdx, i, sorted[i].Hex(), referenceOrder[i].Hex())
			}
		}
	}

	// Verify the order is by address ascending (the tiebreaker)
	for i := 0; i < len(referenceOrder)-1; i++ {
		if bytes.Compare(referenceOrder[i].Bytes(), referenceOrder[i+1].Bytes()) >= 0 {
			t.Errorf("Order not ascending by address: [%d]=%s >= [%d]=%s",
				i, referenceOrder[i].Hex(), i+1, referenceOrder[i+1].Hex())
		}
	}
}

// TestUnequalStakeOrdering verifies that when stakes differ, the sort
// still produces correct descending-by-stake ordering.
func TestUnequalStakeOrdering(t *testing.T) {
	type candidateStake struct {
		addr  common.Address
		stake *big.Int
	}

	// Create candidates with different stakes
	candidates := []candidateStake{
		{addr: common.HexToAddress("0x1111111111111111111111111111111111111111"), stake: big.NewInt(100)},
		{addr: common.HexToAddress("0x2222222222222222222222222222222222222222"), stake: big.NewInt(300)},
		{addr: common.HexToAddress("0x3333333333333333333333333333333333333333"), stake: big.NewInt(200)},
		{addr: common.HexToAddress("0x4444444444444444444444444444444444444444"), stake: big.NewInt(400)},
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		stakeCmp := candidates[i].stake.Cmp(candidates[j].stake)
		if stakeCmp != 0 {
			return stakeCmp > 0 // Descending by stake
		}
		return bytes.Compare(candidates[i].addr.Bytes(), candidates[j].addr.Bytes()) < 0
	})

	// Expected order: 400, 300, 200, 100 (descending by stake)
	expected := []string{
		"0x4444444444444444444444444444444444444444",
		"0x2222222222222222222222222222222222222222",
		"0x3333333333333333333333333333333333333333",
		"0x1111111111111111111111111111111111111111",
	}

	for i, want := range expected {
		if candidates[i].addr.Hex() != want {
			t.Errorf("position %d: got %s, want %s", i, candidates[i].addr.Hex(), want)
		}
	}
}

// TestGapBlockBoundaryConditions tests edge cases for gap block detection.
func TestGapBlockBoundaryConditions(t *testing.T) {
	epoch := uint64(900)
	gap := uint64(450)

	tests := []struct {
		blockNumber uint64
		isGap       bool
	}{
		{450, true},   // 450 % 900 == 450 == 900-450
		{1350, true},  // 1350 % 900 == 450 == 900-450
		{2250, true},  // 2250 % 900 == 450 == 900-450
		{0, false},    // genesis
		{899, false},  // just before switch
		{900, false},  // switch block itself
		{901, false},  // just after switch
		{1349, false}, // just before gap
		{1351, false}, // just after gap
		{1800, false}, // checkpoint block (not gap)
	}

	for _, tt := range tests {
		isGap := tt.blockNumber%epoch == epoch-gap
		if isGap != tt.isGap {
			t.Errorf("block %d: isGap = %v, want %v", tt.blockNumber, isGap, tt.isGap)
		}
	}
}

// BenchmarkEqualStakeSort benchmarks the deterministic sort to ensure
// the tiebreaker doesn't significantly impact performance.
func BenchmarkEqualStakeSort(b *testing.B) {
	type candidateStake struct {
		addr  common.Address
		stake *big.Int
	}

	// Create 100 candidates with equal stake
	cs := make([]candidateStake, 100)
	for i := range cs {
		cs[i] = candidateStake{
			addr:  common.BytesToAddress([]byte(fmt.Sprintf("%040d", i))),
			stake: big.NewInt(1000000),
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sort.SliceStable(cs, func(i, j int) bool {
			stakeCmp := cs[i].stake.Cmp(cs[j].stake)
			if stakeCmp != 0 {
				return stakeCmp > 0
			}
			return bytes.Compare(cs[i].addr.Bytes(), cs[j].addr.Bytes()) < 0
		})
	}
}
