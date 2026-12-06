package eth

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

func TestValidXDCHeaderBatch(t *testing.T) {
	first := &types.Header{Number: big.NewInt(100)}
	second := &types.Header{
		Number:     big.NewInt(101),
		ParentHash: first.Hash(),
	}

	tests := []struct {
		name    string
		headers []*types.Header
		from    uint64
		want    bool
	}{
		{"contiguous", []*types.Header{first, second}, 100, true},
		{"empty response", nil, 100, true},
		{"wrong starting height", []*types.Header{first}, 99, false},
		{"height gap", []*types.Header{first, {Number: big.NewInt(102), ParentHash: first.Hash()}}, 100, false},
		{"wrong parent", []*types.Header{first, {Number: big.NewInt(101), ParentHash: common.Hash{1}}}, 100, false},
		{"nil header", []*types.Header{nil}, 100, false},
		{"nil number", []*types.Header{{}}, 100, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validXDCHeaderBatch(tt.headers, tt.from); got != tt.want {
				t.Fatalf("validXDCHeaderBatch() = %v, want %v", got, tt.want)
			}
		})
	}
}
