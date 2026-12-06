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
	"math"

	"github.com/XinFinOrg/XDPoSChain/core/types"
	"github.com/holiman/uint256"
)

// EIP-8141 frame introspection opcodes. These are installed only for the
// EIP-8141 instruction set. Every opcode additionally requires an active
// FrameContext and halts exceptionally outside a frame transaction.

// frameAt returns the frame at index if it is in bounds.
func frameAt(fc *FrameContext, index uint64) (*types.Frame, bool) {
	if fc == nil || index >= uint64(len(fc.Tx.Frames)) {
		return nil, false
	}
	return &fc.Tx.Frames[index], true
}

// pushAddress pushes an address as a 160-bit stack word.
func pushAddress(scope *ScopeContext, addr [20]byte) {
	scope.Stack.push(new(uint256.Int).SetBytes(addr[:]))
}

// opTxParam implements TXPARAM (0xb0).
func opTxParam(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
	fc := evm.FrameCtx
	if fc == nil {
		return nil, ErrFrameContextMissing
	}
	param := scope.Stack.pop()
	p, overflow := param.Uint64WithOverflow()
	if overflow {
		return nil, ErrFrameParamUndefined
	}
	switch p {
	case 0x00: // TXPARAM_TYPE
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(types.FrameTxType)))
	case 0x01: // TXPARAM_NONCE
		scope.Stack.push(new(uint256.Int).SetUint64(fc.Tx.Nonce))
	case 0x02: // TXPARAM_SENDER
		pushAddress(scope, fc.Tx.Sender)
	case 0x03: // TXPARAM_MAX_PRIORITY_FEE_PER_GAS
		scope.Stack.push(new(uint256.Int).Set(fc.Tx.Fees.MaxPriorityFeePerGas))
	case 0x04: // TXPARAM_MAX_FEE
		scope.Stack.push(new(uint256.Int).Set(fc.Tx.Fees.MaxFee))
	case 0x07: // TXPARAM_BLOB_COUNT
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(len(fc.Tx.BlobVersionedHashes))))
	case 0x08: // TXPARAM_SIG_HASH
		h := fc.Tx.SigHash()
		scope.Stack.push(new(uint256.Int).SetBytes(h[:]))
	case 0x09: // TXPARAM_FRAME_COUNT
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(len(fc.Tx.Frames))))
	case 0x0A: // TXPARAM_CURRENT_FRAME_INDEX
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(fc.Current)))
	case 0x0B: // TXPARAM_SIGNATURE_COUNT
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(len(fc.Tx.Signatures))))
	case 0x0C: // TXPARAM_STATE_GAS_LEFT
		scope.Stack.push(new(uint256.Int).SetUint64(fc.StateGasLeft))
	default:
		return nil, ErrFrameParamUndefined
	}
	return nil, nil
}

// opFrameDataLoad implements FRAMEDATALOAD (0xb1).
func opFrameDataLoad(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
	fc := evm.FrameCtx
	if fc == nil {
		return nil, ErrFrameContextMissing
	}
	offset := scope.Stack.pop()
	frameIndex := scope.Stack.pop()
	idx, overflow := frameIndex.Uint64WithOverflow()
	if overflow {
		return nil, ErrFrameIndexOutOfBounds
	}
	frame, ok := frameAt(fc, idx)
	if !ok {
		return nil, ErrFrameIndexOutOfBounds
	}
	off, overflow := offset.Uint64WithOverflow()
	if overflow {
		off = math.MaxUint64
	}
	scope.Stack.push(new(uint256.Int).SetBytes(getData(frame.Data, off, 32)))
	return nil, nil
}

// opFrameDataCopy implements FRAMEDATACOPY (0xb2).
func opFrameDataCopy(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
	fc := evm.FrameCtx
	if fc == nil {
		return nil, ErrFrameContextMissing
	}
	var (
		memOffset  = scope.Stack.pop()
		dataOffset = scope.Stack.pop()
		length     = scope.Stack.pop()
		frameIndex = scope.Stack.pop()
	)
	idx, overflow := frameIndex.Uint64WithOverflow()
	if overflow {
		return nil, ErrFrameIndexOutOfBounds
	}
	frame, ok := frameAt(fc, idx)
	if !ok {
		return nil, ErrFrameIndexOutOfBounds
	}
	dataOffset64, overflow := dataOffset.Uint64WithOverflow()
	if overflow {
		dataOffset64 = math.MaxUint64
	}
	// Values are range-checked by the gas calculation.
	scope.Memory.Set(memOffset.Uint64(), length.Uint64(), getData(frame.Data, dataOffset64, length.Uint64()))
	return nil, nil
}

// opFrameParam implements FRAMEPARAM (0xb3).
func opFrameParam(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
	fc := evm.FrameCtx
	if fc == nil {
		return nil, ErrFrameContextMissing
	}
	frameIndex := scope.Stack.pop()
	param := scope.Stack.pop()
	idx, overflow := frameIndex.Uint64WithOverflow()
	if overflow {
		return nil, ErrFrameIndexOutOfBounds
	}
	frame, ok := frameAt(fc, idx)
	if !ok {
		return nil, ErrFrameIndexOutOfBounds
	}
	p, overflow := param.Uint64WithOverflow()
	if overflow {
		return nil, ErrFrameParamUndefined
	}
	switch p {
	case 0x00: // FRAMEPARAM_RESOLVED_TARGET
		target, ok := fc.ResolvedTarget(int(idx))
		if !ok {
			return nil, ErrFrameIndexOutOfBounds
		}
		pushAddress(scope, target)
	case 0x01: // FRAMEPARAM_EXECUTION_GAS_LIMIT
		scope.Stack.push(new(uint256.Int).SetUint64(frame.Limits.Execution))
	case 0x02: // FRAMEPARAM_MODE
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(frame.Mode)))
	case 0x03: // FRAMEPARAM_FLAGS
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(frame.Flags)))
	case 0x04: // FRAMEPARAM_DATA_LENGTH
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(len(frame.Data))))
	case 0x05: // FRAMEPARAM_STATUS
		result, ok := fc.Result(int(idx))
		if !ok {
			return nil, ErrFrameParamUnavailable
		}
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(result.Status)))
	case 0x06: // FRAMEPARAM_ALLOWED_SCOPE
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(frame.Flags & types.ApproveScopeMask)))
	case 0x07: // FRAMEPARAM_ATOMIC_BATCH
		scope.Stack.push(new(uint256.Int).SetUint64(uint64((frame.Flags & types.FrameFlagAtomicBatch) >> 2)))
	case 0x08: // FRAMEPARAM_VALUE
		if frame.Value != nil {
			scope.Stack.push(new(uint256.Int).Set(frame.Value))
		} else {
			scope.Stack.push(new(uint256.Int))
		}
	case 0x09: // FRAMEPARAM_STATE_GAS_LIMIT
		scope.Stack.push(new(uint256.Int).SetUint64(frame.Limits.State))
	case 0x0A: // FRAMEPARAM_EXECUTION_GAS_USED
		result, ok := fc.Result(int(idx))
		if !ok {
			return nil, ErrFrameParamUnavailable
		}
		scope.Stack.push(new(uint256.Int).SetUint64(result.ExecutionGasUsed))
	case 0x0B: // FRAMEPARAM_STATE_GAS_USED
		result, ok := fc.Result(int(idx))
		if !ok {
			return nil, ErrFrameParamUnavailable
		}
		scope.Stack.push(new(uint256.Int).SetUint64(result.StateGasUsed))
	default:
		return nil, ErrFrameParamUndefined
	}
	return nil, nil
}

// opSigParam implements SIGPARAM (0xb4).
func opSigParam(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
	fc := evm.FrameCtx
	if fc == nil {
		return nil, ErrFrameContextMissing
	}
	sigIndex := scope.Stack.pop()
	param := scope.Stack.pop()
	idx, overflow := sigIndex.Uint64WithOverflow()
	if overflow || idx >= uint64(len(fc.Tx.Signatures)) {
		return nil, ErrSignatureIndexOutOfBounds
	}
	sig := &fc.Tx.Signatures[idx]
	p, overflow := param.Uint64WithOverflow()
	if overflow {
		return nil, ErrFrameParamUndefined
	}
	switch p {
	case 0x00: // SIGPARAM_RESOLVED_SIGNER
		if sig.Scheme == types.SigSchemeArbitrary {
			return nil, ErrSignatureParamUnavailable
		}
		signer, ok := fc.Tx.ResolvedSigner(sig)
		if !ok {
			return nil, ErrSignatureParamUnavailable
		}
		pushAddress(scope, signer)
	case 0x01: // SIGPARAM_SCHEME
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(sig.Scheme)))
	case 0x02: // SIGPARAM_MSG
		scope.Stack.push(new(uint256.Int).SetBytes(sig.Msg))
	case 0x03: // SIGPARAM_SIGNATURE_LENGTH
		if sig.Scheme != types.SigSchemeArbitrary {
			return nil, ErrSignatureParamUnavailable
		}
		scope.Stack.push(new(uint256.Int).SetUint64(uint64(len(sig.Signature))))
	default:
		return nil, ErrFrameParamUndefined
	}
	return nil, nil
}

// opSigDataCopy implements SIGDATACOPY (0xb5).
func opSigDataCopy(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
	fc := evm.FrameCtx
	if fc == nil {
		return nil, ErrFrameContextMissing
	}
	var (
		memOffset  = scope.Stack.pop()
		dataOffset = scope.Stack.pop()
		length     = scope.Stack.pop()
		sigIndex   = scope.Stack.pop()
	)
	idx, overflow := sigIndex.Uint64WithOverflow()
	if overflow || idx >= uint64(len(fc.Tx.Signatures)) {
		return nil, ErrSignatureIndexOutOfBounds
	}
	sig := &fc.Tx.Signatures[idx]
	if sig.Scheme != types.SigSchemeArbitrary {
		return nil, ErrSignatureParamUnavailable
	}
	dataOffset64, overflow := dataOffset.Uint64WithOverflow()
	if overflow {
		dataOffset64 = math.MaxUint64
	}
	scope.Memory.Set(memOffset.Uint64(), length.Uint64(), getData(sig.Signature, dataOffset64, length.Uint64()))
	return nil, nil
}
