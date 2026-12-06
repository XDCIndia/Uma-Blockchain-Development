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
	"bytes"
	"reflect"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/core/types"
	"github.com/XinFinOrg/XDPoSChain/params"
	"github.com/holiman/uint256"
)

func frameTestContext() *FrameContext {
	sender := common.HexToAddress("0x1111111111111111111111111111111111111111")
	target0 := common.HexToAddress("0x00000000000000000000000000000000000000a0")
	tx := &types.FrameTx{
		ChainID: uint256.NewInt(1),
		Nonce:   7,
		Sender:  sender,
		Frames: []types.Frame{
			{
				Mode:   types.FrameModeVerify,
				Flags:  types.FrameFlagApprovePayment | types.FrameFlagApproveExecution,
				Target: &target0,
				Limits: types.FrameGasLimits{Execution: 111, State: 0},
				Value:  new(uint256.Int),
				Data:   []byte{0x01, 0x02, 0x03, 0x04},
			},
			{
				Mode:   types.FrameModeSender,
				Flags:  types.FrameFlagAtomicBatch,
				Target: nil,
				Limits: types.FrameGasLimits{Execution: 222, State: 0},
				Value:  uint256.NewInt(9),
				Data:   []byte{0x05},
			},
		},
		Signatures: []types.FrameSignature{
			{Scheme: types.SigSchemeSecp256k1, Signature: make([]byte, 65)},
			{Scheme: types.SigSchemeArbitrary, Signature: []byte{0xde, 0xad}},
		},
		Fees: types.FrameTxFees{
			MaxFee:               uint256.NewInt(1_000_000),
			MaxPriorityFeePerGas: uint256.NewInt(2),
		},
	}
	fc := NewFrameContext(tx, []common.Address{target0, sender})
	fc.Current = 1
	fc.Results[0] = FrameResult{Status: FrameStatusSuccess, ExecutionGasUsed: 100}
	fc.StateGasLeft = 0
	return fc
}

func frameTestScope() (*ScopeContext, *Stack) {
	stack := newstack()
	mem := NewMemory()
	contract := NewContract(common.Address{}, common.Address{1}, new(uint256.Int), 0, nil)
	return &ScopeContext{mem, stack, contract}, stack
}

func runFrameOp(t *testing.T, op executionFunc, evm *EVM, scope *ScopeContext) error {
	t.Helper()
	pc := uint64(0)
	_, err := op(&pc, evm, scope)
	return err
}

func TestOpTxParam(t *testing.T) {
	fc := frameTestContext()
	evm := &EVM{FrameCtx: fc}

	pushParam := func(scope *ScopeContext, p uint64) {
		scope.Stack.push(new(uint256.Int).SetUint64(p))
	}
	cases := []struct {
		param uint64
		want  *uint256.Int
	}{
		{0x00, new(uint256.Int).SetUint64(uint64(types.FrameTxType))},
		{0x01, new(uint256.Int).SetUint64(7)},
		{0x02, new(uint256.Int).SetBytes(fc.Tx.Sender.Bytes())},
		{0x03, fc.Tx.Fees.MaxPriorityFeePerGas},
		{0x04, fc.Tx.Fees.MaxFee},
		{0x07, new(uint256.Int)},
		{0x08, new(uint256.Int).SetBytes(fc.Tx.SigHash().Bytes())},
		{0x09, new(uint256.Int).SetUint64(2)},
		{0x0A, new(uint256.Int).SetUint64(1)},
		{0x0B, new(uint256.Int).SetUint64(2)},
		{0x0C, new(uint256.Int)},
	}
	for _, c := range cases {
		scope, stack := frameTestScope()
		pushParam(scope, c.param)
		if err := runFrameOp(t, opTxParam, evm, scope); err != nil {
			t.Fatalf("param %#x: unexpected error: %v", c.param, err)
		}
		if stack.len() != 1 {
			t.Fatalf("param %#x: stack len %d", c.param, stack.len())
		}
		if got := stack.peek(); got.Cmp(c.want) != 0 {
			t.Fatalf("param %#x: got %x want %x", c.param, got, c.want)
		}
	}
	// Undefined param halts.
	scope, _ := frameTestScope()
	pushParam(scope, 0x05)
	if err := runFrameOp(t, opTxParam, evm, scope); err != ErrFrameParamUndefined {
		t.Fatalf("undefined param: got %v", err)
	}
	// Missing frame context halts.
	scope, _ = frameTestScope()
	pushParam(scope, 0x00)
	if err := runFrameOp(t, opTxParam, &EVM{}, scope); err != ErrFrameContextMissing {
		t.Fatalf("missing context: got %v", err)
	}
}

func TestOpFrameDataLoadAndCopy(t *testing.T) {
	evm := &EVM{FrameCtx: frameTestContext()}

	// FRAMEDATALOAD(frameIndex=0, offset=1) -> word starting at byte 1.
	scope, stack := frameTestScope()
	scope.Stack.push(new(uint256.Int))              // frameIndex (lower)
	scope.Stack.push(new(uint256.Int).SetUint64(1)) // offset (top)
	if err := runFrameOp(t, opFrameDataLoad, evm, scope); err != nil {
		t.Fatalf("frame data load: %v", err)
	}
	want := new(uint256.Int).SetBytes(getData([]byte{0x01, 0x02, 0x03, 0x04}, 1, 32))
	if got := stack.peek(); got.Cmp(want) != 0 {
		t.Fatalf("frame data load: got %x want %x", got, want)
	}
	// Out-of-bounds frame index halts.
	scope, _ = frameTestScope()
	scope.Stack.push(new(uint256.Int).SetUint64(5)) // frameIndex (lower)
	scope.Stack.push(new(uint256.Int))              // offset (top)
	if err := runFrameOp(t, opFrameDataLoad, evm, scope); err != ErrFrameIndexOutOfBounds {
		t.Fatalf("oob frame index: got %v", err)
	}

	// FRAMEDATACOPY(frameIndex=0, length=3, dataOffset=1, memOffset=0).
	scope, _ = frameTestScope()
	scope.Memory.Resize(32)
	scope.Stack.push(new(uint256.Int))              // frameIndex (lower)
	scope.Stack.push(new(uint256.Int).SetUint64(3)) // length
	scope.Stack.push(new(uint256.Int).SetUint64(1)) // dataOffset
	scope.Stack.push(new(uint256.Int))              // memOffset (top)
	if err := runFrameOp(t, opFrameDataCopy, evm, scope); err != nil {
		t.Fatalf("frame data copy: %v", err)
	}
	if got := scope.Memory.GetCopy(0, 3); !bytes.Equal(got, []byte{0x02, 0x03, 0x04}) {
		t.Fatalf("frame data copy: got %x", got)
	}
}

func TestOpFrameParam(t *testing.T) {
	fc := frameTestContext()
	evm := &EVM{FrameCtx: fc}

	get := func(frameIdx, param uint64) (*uint256.Int, error) {
		scope, stack := frameTestScope()
		scope.Stack.push(new(uint256.Int).SetUint64(param))    // param (lower)
		scope.Stack.push(new(uint256.Int).SetUint64(frameIdx)) // frameIndex (top)
		err := runFrameOp(t, opFrameParam, evm, scope)
		if err != nil {
			return nil, err
		}
		if stack.len() != 1 {
			t.Fatalf("frame param %#x: stack len %d", param, stack.len())
		}
		return stack.peek(), nil
	}
	target0 := fc.ResolvedTargets[0]
	cases := []struct {
		param uint64
		want  *uint256.Int
	}{
		{0x00, new(uint256.Int).SetBytes(target0.Bytes())},
		{0x01, new(uint256.Int).SetUint64(111)},
		{0x02, new(uint256.Int).SetUint64(uint64(types.FrameModeVerify))},
		{0x03, new(uint256.Int).SetUint64(uint64(fc.Tx.Frames[0].Flags))},
		{0x04, new(uint256.Int).SetUint64(4)},
		{0x05, new(uint256.Int).SetUint64(uint64(FrameStatusSuccess))},
		{0x06, new(uint256.Int).SetUint64(3)},
		{0x07, new(uint256.Int)},
		{0x08, new(uint256.Int)},
		{0x09, new(uint256.Int)},
		{0x0A, new(uint256.Int).SetUint64(100)},
		{0x0B, new(uint256.Int)},
	}
	for _, c := range cases {
		got, err := get(0, c.param)
		if err != nil {
			t.Fatalf("param %#x: %v", c.param, err)
		}
		if got.Cmp(c.want) != 0 {
			t.Fatalf("param %#x: got %x want %x", c.param, got, c.want)
		}
	}
	// Atomic batch on the second (sender) frame.
	if got, err := get(1, 0x07); err != nil || got.Uint64() != 1 {
		t.Fatalf("atomic batch: got %v err %v", got, err)
	}
	// Status of the current/future frame is unavailable.
	if _, err := get(1, 0x05); err != ErrFrameParamUnavailable {
		t.Fatalf("current status: got %v", err)
	}
	if _, err := get(1, 0x0A); err != ErrFrameParamUnavailable {
		t.Fatalf("current gas used: got %v", err)
	}
	// Out-of-bounds frame and undefined param halt.
	if _, err := get(5, 0x00); err != ErrFrameIndexOutOfBounds {
		t.Fatalf("oob frame: got %v", err)
	}
	if _, err := get(0, 0x7f); err != ErrFrameParamUndefined {
		t.Fatalf("undefined param: got %v", err)
	}
}

func TestOpSigParam(t *testing.T) {
	evm := &EVM{FrameCtx: frameTestContext()}
	get := func(sigIdx, param uint64) (*uint256.Int, error) {
		scope, stack := frameTestScope()
		scope.Stack.push(new(uint256.Int).SetUint64(param))  // param (lower)
		scope.Stack.push(new(uint256.Int).SetUint64(sigIdx)) // signatureIndex (top)
		err := runFrameOp(t, opSigParam, evm, scope)
		if err != nil {
			return nil, err
		}
		return stack.peek(), nil
	}
	// Scheme.
	if got, err := get(0, 0x01); err != nil || got.Uint64() != uint64(types.SigSchemeSecp256k1) {
		t.Fatalf("scheme: got %v err %v", got, err)
	}
	// Resolved signer defaults to tx.sender.
	tx := evm.FrameCtx.Tx
	if got, err := get(0, 0x00); err != nil || !bytes.Equal(got.Bytes(), tx.Sender.Bytes()) {
		t.Fatalf("resolved signer: got %v err %v", got, err)
	}
	// MSG is empty -> zero word.
	if got, err := get(0, 0x02); err != nil || !got.IsZero() {
		t.Fatalf("empty msg: got %v err %v", got, err)
	}
	// ARBITRARY signature length is introspectable; protocol schemes are not.
	if got, err := get(1, 0x03); err != nil || got.Uint64() != 2 {
		t.Fatalf("arbitrary length: got %v err %v", got, err)
	}
	if _, err := get(0, 0x03); err != ErrSignatureParamUnavailable {
		t.Fatalf("secp length: got %v", err)
	}
	// ARBITRARY resolved signer is unavailable.
	if _, err := get(1, 0x00); err != ErrSignatureParamUnavailable {
		t.Fatalf("arbitrary signer: got %v", err)
	}
	// Out-of-bounds signature index halts.
	if _, err := get(9, 0x01); err != ErrSignatureIndexOutOfBounds {
		t.Fatalf("oob signature: got %v", err)
	}
}

func TestOpSigDataCopy(t *testing.T) {
	evm := &EVM{FrameCtx: frameTestContext()}

	// ARBITRARY signature bytes are copyable.
	scope, _ := frameTestScope()
	scope.Memory.Resize(32)
	scope.Stack.push(new(uint256.Int).SetUint64(1)) // signatureIndex (lower)
	scope.Stack.push(new(uint256.Int).SetUint64(2)) // length
	scope.Stack.push(new(uint256.Int))              // dataOffset
	scope.Stack.push(new(uint256.Int))              // memOffset (top)
	if err := runFrameOp(t, opSigDataCopy, evm, scope); err != nil {
		t.Fatalf("sig data copy: %v", err)
	}
	if got := scope.Memory.GetCopy(0, 2); !bytes.Equal(got, []byte{0xde, 0xad}) {
		t.Fatalf("sig data copy: got %x", got)
	}
	// Protocol-validated signatures are not copyable.
	scope, _ = frameTestScope()
	scope.Memory.Resize(32)
	scope.Stack.push(new(uint256.Int))              // signatureIndex (lower)
	scope.Stack.push(new(uint256.Int).SetUint64(1)) // length
	scope.Stack.push(new(uint256.Int))              // dataOffset
	scope.Stack.push(new(uint256.Int))              // memOffset (top)
	if err := runFrameOp(t, opSigDataCopy, evm, scope); err != ErrSignatureParamUnavailable {
		t.Fatalf("secp sig copy: got %v", err)
	}
}

func TestP256VerifyInactivePreFork(t *testing.T) {
	// P256VERIFY (0x100) is added only for EIP-8141; it must not be active on
	// pre-fork forks (including Osaka). The precompile implementation and its
	// gas are unchanged; this only pins availability.
	preFork := params.Rules{IsOsaka: true}
	if _, ok := activePrecompiledContracts(preFork)[P256VerifyPrecompileAddress]; ok {
		t.Fatalf("P256VERIFY active pre-fork")
	}
	postFork := params.Rules{IsOsaka: true, IsEIP8141: true}
	if _, ok := activePrecompiledContracts(postFork)[P256VerifyPrecompileAddress]; !ok {
		t.Fatalf("P256VERIFY inactive post-fork")
	}
}

func TestFrameOpcodesPushCopies(t *testing.T) {
	// Introspection opcodes must push fresh copies so later EVM ops cannot
	// mutate transaction/frame objects.
	fc := frameTestContext()
	evm := &EVM{FrameCtx: fc}
	maxFee := new(uint256.Int).Set(fc.Tx.Fees.MaxFee)
	value0 := new(uint256.Int).Set(fc.Tx.Frames[0].Value)

	// TXPARAM max fee.
	scope, stack := frameTestScope()
	scope.Stack.push(new(uint256.Int).SetUint64(0x04))
	if err := runFrameOp(t, opTxParam, evm, scope); err != nil {
		t.Fatalf("txparam max fee: %v", err)
	}
	stack.peek().SetUint64(999999)
	if fc.Tx.Fees.MaxFee.Cmp(maxFee) != 0 {
		t.Fatalf("TXPARAM mutated tx fee: %v", fc.Tx.Fees.MaxFee)
	}

	// FRAMEPARAM value.
	scope, stack = frameTestScope()
	scope.Stack.push(new(uint256.Int).SetUint64(0x08)) // param (lower)
	scope.Stack.push(new(uint256.Int))                 // frameIndex (top)
	if err := runFrameOp(t, opFrameParam, evm, scope); err != nil {
		t.Fatalf("frameparam value: %v", err)
	}
	stack.peek().SetUint64(999999)
	if fc.Tx.Frames[0].Value.Cmp(value0) != 0 {
		t.Fatalf("FRAMEPARAM mutated frame value: %v", fc.Tx.Frames[0].Value)
	}
}

func TestEIP8141JumpTableGating(t *testing.T) {
	isUndefined := func(op *operation) bool {
		return op == nil || reflect.ValueOf(op.execute).Pointer() == reflect.ValueOf(opUndefined).Pointer()
	}
	for _, op := range []OpCode{TXPARAM, FRAMEDATALOAD, FRAMEDATACOPY, FRAMEPARAM, SIGPARAM, SIGDATACOPY} {
		if isUndefined(eip8141InstructionSet[op]) {
			t.Fatalf("opcode %s missing from EIP-8141 jump table", op)
		}
	}
	// APPROVE must remain unregistered in P2.2.
	if !isUndefined(eip8141InstructionSet[APPROVE]) {
		t.Fatalf("APPROVE must not be registered in P2.2")
	}
	// The opcodes are absent from the pre-EIP-8141 Osaka table.
	for _, op := range []OpCode{TXPARAM, FRAMEDATALOAD, FRAMEDATACOPY, FRAMEPARAM, SIGPARAM, SIGDATACOPY} {
		if !isUndefined(osakaInstructionSet[op]) {
			t.Fatalf("opcode %s unexpectedly present pre-EIP-8141", op)
		}
	}
}

func TestFrameOpcodeGasCosts(t *testing.T) {
	cases := []struct {
		op        OpCode
		constant  uint64
		dynamic   bool
		memorySet bool
	}{
		{TXPARAM, GasQuickStep, false, false},
		{FRAMEDATALOAD, GasFastestStep, false, false},
		{FRAMEDATACOPY, GasFastestStep, true, true},
		{FRAMEPARAM, GasQuickStep, false, false},
		{SIGPARAM, GasQuickStep, false, false},
		{SIGDATACOPY, GasFastestStep, true, true},
	}
	for _, c := range cases {
		op := eip8141InstructionSet[c.op]
		if op.constantGas != c.constant {
			t.Fatalf("%s constant gas: got %d want %d", c.op, op.constantGas, c.constant)
		}
		if (op.dynamicGas != nil) != c.dynamic {
			t.Fatalf("%s dynamic gas presence: %v", c.op, op.dynamicGas != nil)
		}
		if (op.memorySize != nil) != c.memorySet {
			t.Fatalf("%s memory size presence: %v", c.op, op.memorySize != nil)
		}
	}
	// Concrete numeric checks.
	if eip8141InstructionSet[TXPARAM].constantGas != 2 || eip8141InstructionSet[FRAMEDATALOAD].constantGas != 3 {
		t.Fatalf("TXPARAM/FRAMEDATALOAD numeric gas mismatch")
	}

	// FRAMEDATACOPY and SIGDATACOPY match CALLDATACOPY dynamic gas exactly.
	for _, op := range []OpCode{FRAMEDATACOPY, SIGDATACOPY} {
		stack := newstack()
		// CALLDATACOPY: length, dataOffset, memOffset. Frame/sig variant adds
		// an index below. Back(2) is length in both layouts.
		stack.push(new(uint256.Int).SetUint64(64)) // length
		stack.push(new(uint256.Int))               // dataOffset
		stack.push(new(uint256.Int))               // memOffset
		ref := eip1559InstructionSet[CALLDATACOPY]
		refStack := newstack()
		refStack.push(new(uint256.Int).SetUint64(64))
		refStack.push(new(uint256.Int))
		refStack.push(new(uint256.Int))

		got, err := eip8141InstructionSet[op].dynamicGas(nil, nil, stack, NewMemory(), 64)
		if err != nil {
			t.Fatalf("%s dynamic gas: %v", op, err)
		}
		want, err := ref.dynamicGas(nil, nil, refStack, NewMemory(), 64)
		if err != nil {
			t.Fatalf("CALLDATACOPY dynamic gas: %v", err)
		}
		if got != want {
			t.Fatalf("%s dynamic gas: got %d want %d", op, got, want)
		}
		// Known value: 2 copy words (3/word) + memory expansion to 64 bytes.
		if got != 12 {
			t.Fatalf("%s dynamic gas numeric: got %d want 12", op, got)
		}
		size, overflow := eip8141InstructionSet[op].memorySize(stack)
		if overflow || size != 64 {
			t.Fatalf("%s memory size: got %d overflow=%v want 64", op, size, overflow)
		}
	}
}

func TestFrameOpcodeMemoryExpansion(t *testing.T) {
	evm := &EVM{FrameCtx: frameTestContext()}

	// FRAMEDATACOPY with source shorter than length zero-fills and grows memory
	// to memOffset+length (gas is charged separately by the EVM).
	scope, _ := frameTestScope()
	scope.Stack.push(new(uint256.Int))              // frameIndex (lower)
	scope.Stack.push(new(uint256.Int).SetUint64(4)) // length
	scope.Stack.push(new(uint256.Int).SetUint64(3)) // dataOffset (past end)
	scope.Stack.push(new(uint256.Int).SetUint64(7)) // memOffset (top)
	size, overflow := memoryCallDataCopy(scope.Stack)
	if overflow || size != 11 {
		t.Fatalf("memory size: got %d overflow=%v want 11", size, overflow)
	}
	scope.Memory.Resize(size)
	if err := runFrameOp(t, opFrameDataCopy, evm, scope); err != nil {
		t.Fatalf("frame data copy: %v", err)
	}
	// Frame data is [1,2,3,4]; dataOffset=3 gives one byte then zero-fill.
	if got := scope.Memory.GetCopy(7, 4); !bytes.Equal(got, []byte{0x04, 0x00, 0x00, 0x00}) {
		t.Fatalf("zero-filled copy: got %x", got)
	}
}

func TestPreForkOpcodesHalt(t *testing.T) {
	// On a pre-EIP-8141 fork the introspection opcodes are opUndefined.
	for _, op := range []OpCode{TXPARAM, FRAMEDATALOAD, FRAMEDATACOPY, FRAMEPARAM, SIGPARAM, SIGDATACOPY} {
		scope, _ := frameTestScope()
		scope.Contract.Code = []byte{byte(op)}
		pc := uint64(0)
		if _, err := osakaInstructionSet[op].execute(&pc, &EVM{}, scope); err == nil {
			t.Fatalf("opcode %s did not halt pre-fork", op)
		} else if _, ok := err.(*ErrInvalidOpCode); !ok {
			t.Fatalf("opcode %s pre-fork error: got %T %v want *ErrInvalidOpCode", op, err, err)
		}
	}
}
