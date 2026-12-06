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

package vm

import (
	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/core/types"
)

// FrameStatus is the EIP-8141 execution status recorded for a frame.
type FrameStatus uint8

const (
	// FrameStatusFailure indicates the frame reverted or halted exceptionally.
	FrameStatusFailure FrameStatus = 0
	// FrameStatusSuccess indicates the frame completed successfully.
	FrameStatusSuccess FrameStatus = 1
	// FrameStatusSkipped indicates the frame was skipped because an earlier frame
	// in the same atomic batch failed.
	FrameStatusSkipped FrameStatus = 2
)

// FrameResult is the per-frame outcome tracked by the frame execution engine.
// It mirrors the frame receipt fields exposed through the FRAMEPARAM opcode.
type FrameResult struct {
	Status           FrameStatus
	ExecutionGasUsed uint64
	StateGasUsed     uint64
	Logs             []*types.Log
}

// FrameContext carries EIP-8141 frame execution state through the EVM. It is
// installed on the EVM only while a frame transaction is executing; the
// introspection opcodes halt exceptionally when it is absent.
//
// FrameContext is owned by the frame execution engine (package core). The VM
// only reads it. The engine advances Current, records Results, and updates
// StateGasLeft as frames complete.
type FrameContext struct {
	// Tx is the frame transaction being executed.
	Tx *types.FrameTx
	// Current is the index of the frame currently executing.
	Current int
	// StateGasLeft is the state gas remaining in the currently executing frame.
	// Under XDC deviation D-A state gas is inactive and this stays zero.
	StateGasLeft uint64
	// ResolvedTargets[i] is frame i's resolved target (frame.target or tx.sender).
	ResolvedTargets []common.Address
	// Results holds the outcome of completed frames. Entries for frames that have
	// not completed yet are ignored.
	Results []FrameResult
}

// NewFrameContext creates a frame context for tx. targets must have one entry
// per frame and hold each frame's resolved target.
func NewFrameContext(tx *types.FrameTx, targets []common.Address) *FrameContext {
	return &FrameContext{
		Tx:              tx,
		ResolvedTargets: targets,
		Results:         make([]FrameResult, len(tx.Frames)),
	}
}

// FrameCount returns the number of frames in the transaction.
func (fc *FrameContext) FrameCount() int {
	return len(fc.Tx.Frames)
}

// CurrentFrame returns the frame currently executing. It panics if Current is
// out of range, which indicates an engine programming error.
func (fc *FrameContext) CurrentFrame() *types.Frame {
	return &fc.Tx.Frames[fc.Current]
}

// ResolvedTarget returns the resolved target of frame index.
func (fc *FrameContext) ResolvedTarget(index int) (common.Address, bool) {
	if index < 0 || index >= len(fc.ResolvedTargets) {
		return common.Address{}, false
	}
	return fc.ResolvedTargets[index], true
}

// Result returns the recorded result of frame index if it has completed.
// Frames at or after the current index are not complete.
func (fc *FrameContext) Result(index int) (FrameResult, bool) {
	if index < 0 || index >= fc.Current || index >= len(fc.Results) {
		return FrameResult{}, false
	}
	return fc.Results[index], true
}

// SetResult records the result of a completed frame.
func (fc *FrameContext) SetResult(index int, result FrameResult) {
	if index < 0 || index >= len(fc.Results) {
		return
	}
	fc.Results[index] = result
}
