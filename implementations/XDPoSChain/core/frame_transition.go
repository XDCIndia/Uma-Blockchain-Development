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

package core

import (
	"errors"
	"fmt"
	"math/big"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/core/types"
	"github.com/XinFinOrg/XDPoSChain/core/vm"
	"github.com/XinFinOrg/XDPoSChain/params"
	"github.com/holiman/uint256"
)

// EIP-8141 P2.2 frame execution engine.
//
// This file implements the frame execution engine only. It deliberately does
// NOT implement APPROVE, payer selection, fee settlement, receipts, or block
// integration. The production approval seam (rejectAllApproval) always rejects,
// so this engine cannot produce a transaction that settles fees and therefore
// cannot be reached from block processing. See EIP8141-P2.2.md for the exact
// scope boundaries and dormancy guarantees. Fee debiting and receipts belong
// to P2.4/P2.5.
//
// P2.2 dormancy / why no valid transaction can be produced here:
//   - EIP-8141 is not active in any bundled chain configuration; EIP8141Block
//     is nil unless a caller explicitly opts in for testing, and P2.2 does not
//     add fork activation.
//   - The production approval seam is rejectAllApproval. It always returns
//     false/nil for sender-approved/payer and returns ErrFrameTxApprovalUnimplemented
//     from Approve. APPROVE is not registered as an EVM opcode. Consequently no
//     frame can set payer in production, execute() returns ErrFrameTxPayerUnset,
//     and the transaction is invalid with all frame effects reverted.
//   - ApplyFrameTransaction only runs a standalone frame transaction; it never
//     debits/credits fees, moves value outside ordinary frame value transfers,
//     emits receipts, or updates block gas. The GasPool reservation is released
//     on invalidity and `maxGas - used` is returned on success without any fee
//     settlement.
//   - Generic execution is closed off: TransactionToMessage rejects FrameTx,
//     ApplyTransactionWithEVM rejects FrameTx, the legacy txpool does not accept
//     FrameTxType, and state_processor.go does not route frame transactions
//     through generic state transition. The P2.2 engine is not called from
//     block processing.
//   - No EIP-8037 state gas is introduced; limits.state must be zero and
//     StateGasUsed is zero. No receipt type 0x06 is produced. No txpool
//     admission is added.
//
// P2.3 completes APPROVE integration:
//   - register and implement APPROVE in the VM; journal sender_approved/payer
//     changes alongside frame and atomic-batch reversal; enforce scope, target,
//     balance, duplicate-approval, and nonce rules; select a payer; implement
//     real frameApproval instead of rejectAllApproval; keep VERIFY static while
//     permitting APPROVE's specified context changes; and only then allow a
//     valid frame transaction to reach settlement.
//
// P2.4 completes fee settlement:
//   - after `payer` is set, collect/restore `max_cost`, compute `payer_refund`,
//     `base_fee_paid`, `priority_fee_paid`, and final `gas_used`, apply the
//     applied refund/calldata-floor rules to real balances, pay coinbase/burn
//     per fork, return unused reservation to the pool, and integrate gas limits.
//
// P2.5 wires consensus/block processing:
//   - call this engine from state processing under rules.IsEIP8141, emit the
//     EIP-8141 receipt (0x06) with per-frame results, integrate block gas,
//     preserve transaction ordering/atomicity, and run full consensus tests.
//     No block integration is present in P2.2.

var (
	// ErrFrameTxApprovalUnimplemented is returned by the production approval
	// seam. APPROVE semantics land in P2.3.
	ErrFrameTxApprovalUnimplemented = errors.New("frame transaction: APPROVE is not implemented in P2.2")
	// ErrFrameTxNotActive is returned when EIP-8141 is not active for the block.
	ErrFrameTxNotActive = errors.New("frame transaction: EIP-8141 not active")
	// ErrFrameTxNonceMismatch is returned when tx.nonce != state[tx.sender].nonce.
	ErrFrameTxNonceMismatch = errors.New("frame transaction: nonce mismatch")
	// ErrFrameTxPayerUnset is returned when no frame approved payment.
	ErrFrameTxPayerUnset = errors.New("frame transaction: payer not set (no APPROVE_PAYMENT)")
	// ErrFrameTxSenderNotApproved is returned when a SENDER frame runs before
	// the sender has been approved.
	ErrFrameTxSenderNotApproved = errors.New("frame transaction: SENDER frame before sender approval")
	// ErrFrameTxVerifyFailed is returned when a VERIFY frame reverts or halts.
	// The whole transaction is invalid.
	ErrFrameTxVerifyFailed = errors.New("frame transaction: VERIFY frame failed")
	// ErrFrameTxNilTransaction is returned for a nil transaction.
	ErrFrameTxNilTransaction = errors.New("frame transaction: nil transaction")
)

// frameApproval is the P2.2 approval seam. Production code installs
// rejectAllApproval; tests (and later P2.3) provide an implementation.
type frameApproval interface {
	// SenderApproved reports whether a frame has successfully approved the sender.
	SenderApproved() bool
	// Payer returns the approved payer, or nil if no frame has approved payment.
	Payer() *common.Address
	// Approve requests approval with the given scope for the frame at frameIndex,
	// executing at target. Implementations must not assume any gas accounting.
	Approve(scope uint8, frameIndex int, target common.Address) error
}

// rejectAllApproval is the production placeholder. It always rejects, which
// keeps P2.2 dormant: no frame transaction can set a payer.
type rejectAllApproval struct{}

func (rejectAllApproval) SenderApproved() bool   { return false }
func (rejectAllApproval) Payer() *common.Address { return nil }
func (rejectAllApproval) Approve(uint8, int, common.Address) error {
	return ErrFrameTxApprovalUnimplemented
}

// FrameExecutionResult reports the outcome of executing a frame transaction.
// It contains gas accounting only; it performs no fee settlement.
type FrameExecutionResult struct {
	// UsedGas is the final execution gas charged (post-refund, floor applied).
	UsedGas uint64
	// GasUsedBeforeRefund is standard_gas_limit - tx_unused_gas.
	GasUsedBeforeRefund uint64
	// AppliedRefund is the capped storage refund applied at settlement.
	AppliedRefund uint64
	// ExecutionGasUsed is the post-refund execution gas after the calldata floor.
	ExecutionGasUsed uint64
	// StateGasUsed is the sum of attributed state gas (always zero under D-A).
	StateGasUsed uint64
	// Frames holds the per-frame results in order.
	Frames []vm.FrameResult
}

// ApplyFrameTransaction executes tx against evm using the production (rejecting)
// approval seam. It returns the gas accounting and an error. It never moves
// money. State is left at the post-execution state on success.
func ApplyFrameTransaction(evm *vm.EVM, tx *types.FrameTx, gp *GasPool) (*FrameExecutionResult, error) {
	return applyFrameTransaction(evm, tx, gp, rejectAllApproval{})
}

// applyFrameTransaction is the internal entry point used by tests (and later
// milestones) to inject an approval implementation.
func applyFrameTransaction(evm *vm.EVM, tx *types.FrameTx, gp *GasPool, approval frameApproval) (*FrameExecutionResult, error) {
	if tx == nil {
		return nil, ErrFrameTxNilTransaction
	}
	rules := evm.ChainConfig().Rules(evm.Context.BlockNumber)
	if !rules.IsEIP8141 {
		return nil, ErrFrameTxNotActive
	}
	if err := tx.ValidateStatic(); err != nil {
		return nil, err
	}
	if nonce := evm.StateDB.GetNonce(tx.Sender); nonce != tx.Nonce {
		return nil, fmt.Errorf("%w: have %d want %d", ErrFrameTxNonceMismatch, nonce, tx.Nonce)
	}
	if err := tx.ValidateSignatures(); err != nil {
		return nil, err
	}
	baseFee := evm.Context.BaseFee
	if baseFee == nil {
		baseFee = new(big.Int)
	}
	// Fee-budget validity is a state-independent preflight check; P2.2 does not
	// collect or refund any fee.
	if err := tx.ValidateFeeBudget(baseFee, new(big.Int), 0); err != nil {
		return nil, err
	}
	maxGas, err := tx.MaxGasChecked()
	if err != nil {
		return nil, err
	}
	floor, err := tx.CalldataFloorGas()
	if err != nil {
		return nil, err
	}
	standard, err := tx.StandardGasLimitChecked()
	if err != nil {
		return nil, err
	}
	gasPrice, err := tx.EffectiveGasPrice(baseFee)
	if err != nil {
		return nil, err
	}
	// Reserve the worst-case gas up front; unused gas is returned on success.
	if err := gp.SubGas(maxGas); err != nil {
		return nil, err
	}

	// Prepare resets the access list (warming sender, coinbase, precompiles) and
	// transient storage once per transaction.
	evm.StateDB.Prepare(rules, tx.Sender, evm.Context.Coinbase, nil, vm.ActivePrecompiles(rules), nil)
	txSnapshot := evm.StateDB.Snapshot()

	ft := &frameTransition{
		evm:      evm,
		tx:       tx,
		approval: approval,
		rules:    rules,
		gasPrice: gasPrice,
		floor:    floor,
		standard: standard,
		results:  make([]vm.FrameResult, len(tx.Frames)),
	}
	if err := ft.execute(); err != nil {
		// The transaction is invalid; unroll all frame effects. The gas pool
		// reservation is released because the transaction cannot be included.
		evm.StateDB.RevertToSnapshot(txSnapshot)
		gp.AddGas(maxGas)
		return nil, err
	}

	result := ft.settle()
	gp.AddGas(maxGas - result.UsedGas)
	return result, nil
}

// frameTransition holds the state of one frame transaction execution.
type frameTransition struct {
	evm      *vm.EVM
	tx       *types.FrameTx
	approval frameApproval
	rules    params.Rules
	gasPrice *big.Int
	floor    uint64
	standard uint64
	ctx      *vm.FrameContext
	results  []vm.FrameResult
}

// resolveTargets returns each frame's resolved target (frame.target or tx.sender).
func resolveTargets(tx *types.FrameTx) []common.Address {
	targets := make([]common.Address, len(tx.Frames))
	for i := range tx.Frames {
		if tx.Frames[i].Target != nil {
			targets[i] = *tx.Frames[i].Target
		} else {
			targets[i] = tx.Sender
		}
	}
	return targets
}

// execute runs all frames and the atomic-batch grouping.
func (ft *frameTransition) execute() error {
	n := len(ft.tx.Frames)
	ft.ctx = vm.NewFrameContext(ft.tx, resolveTargets(ft.tx))
	ft.evm.SetFrameContext(ft.ctx)
	defer ft.evm.ClearFrameContext()

	for i := 0; i < n; {
		if ft.tx.Frames[i].Flags&types.FrameFlagAtomicBatch == 0 {
			if err := ft.executeStandalone(i); err != nil {
				return err
			}
			i++
			continue
		}
		// Atomic batch [i, j]: frames i..j-1 carry the flag, frame j does not.
		// Static validation guarantees j exists and is not a VERIFY frame.
		j := i + 1
		for j < n && ft.tx.Frames[j].Flags&types.FrameFlagAtomicBatch != 0 {
			j++
		}
		if err := ft.executeBatch(i, j); err != nil {
			return err
		}
		i = j + 1
	}
	if ft.approval.Payer() == nil {
		return ErrFrameTxPayerUnset
	}
	return nil
}

// executeStandalone executes a single frame that is not part of an atomic batch.
func (ft *frameTransition) executeStandalone(i int) error {
	ft.evm.StateDB.ClearTransientStorage()
	return ft.runFrame(i)
}

// executeBatch executes an atomic batch [start, end]. On failure it unrolls the
// batch state, keeps the executed frames' status and execution gas (with empty
// logs and zero state gas), and marks the remaining frames skipped.
func (ft *frameTransition) executeBatch(start, end int) error {
	// Discard transient storage at the batch's first frame, then snapshot the
	// all-or-nothing boundary.
	ft.evm.StateDB.ClearTransientStorage()
	batchSnapshot := ft.evm.StateDB.Snapshot()

	failed := false
	failIdx := -1
	for k := start; k <= end; k++ {
		if k > start {
			ft.evm.StateDB.ClearTransientStorage()
		}
		if failed {
			ft.setResult(k, vm.FrameResult{Status: vm.FrameStatusSkipped})
			continue
		}
		if err := ft.runFrame(k); err != nil {
			return err
		}
		if ft.results[k].Status == vm.FrameStatusFailure {
			failed = true
			failIdx = k
		}
	}
	if !failed {
		return nil
	}
	// Unroll the batch state. Executed frames i..failIdx retain status and
	// execution gas but lose logs and state gas; later frames are skipped.
	ft.evm.StateDB.RevertToSnapshot(batchSnapshot)
	for k := start; k <= end; k++ {
		if k <= failIdx {
			r := ft.results[k]
			r.Logs = nil
			r.StateGasUsed = 0
			ft.setResult(k, r)
		} else {
			ft.setResult(k, vm.FrameResult{Status: vm.FrameStatusSkipped})
		}
	}
	return nil
}

// setResult records a frame result on both the local slice and the frame context.
func (ft *frameTransition) setResult(i int, result vm.FrameResult) {
	ft.results[i] = result
	ft.ctx.SetResult(i, result)
}

// runFrame executes frame i. It returns an error only for conditions that
// invalidate the whole transaction (VERIFY failure, SENDER before approval).
func (ft *frameTransition) runFrame(i int) error {
	frame := &ft.tx.Frames[i]
	ft.ctx.Current = i
	ft.ctx.StateGasLeft = frame.Limits.State // always zero under D-A

	target := ft.ctx.ResolvedTargets[i]

	var caller common.Address
	switch frame.Mode {
	case types.FrameModeSender:
		if !ft.approval.SenderApproved() {
			return ErrFrameTxSenderNotApproved
		}
		caller = ft.tx.Sender
	case types.FrameModeDefault, types.FrameModeVerify:
		caller = types.EntryPointAddress
	default:
		return fmt.Errorf("%w: frame %d mode %d", types.ErrFrameTxInvalidMode, i, frame.Mode)
	}

	// Frame entry: charge the resolved target's warm/cold access from the frame's
	// execution gas, before the balance check and dispatch.
	frameSnapshot := ft.evm.StateDB.Snapshot()
	gasLeft, ok := ft.chargeEntryAccess(target, frame.Limits.Execution)
	if !ok {
		// Exceptional halt: the entire execution pool is consumed.
		ft.setResult(i, vm.FrameResult{Status: vm.FrameStatusFailure, ExecutionGasUsed: frame.Limits.Execution})
		if frame.Mode == types.FrameModeVerify {
			return fmt.Errorf("%w: frame %d entry access out of gas", ErrFrameTxVerifyFailed, i)
		}
		return nil
	}

	ft.evm.SetTxContext(vm.TxContext{Origin: caller, GasPrice: ft.gasPrice})
	logStart := ft.evm.StateDB.LogCount()

	leftOverGas, vmErr := ft.dispatch(frame, i, caller, target, gasLeft)
	used := frame.Limits.Execution - leftOverGas

	if vmErr != nil {
		// Undo the entry-access warming and any partial state changes.
		ft.evm.StateDB.RevertToSnapshot(frameSnapshot)
		ft.setResult(i, vm.FrameResult{Status: vm.FrameStatusFailure, ExecutionGasUsed: used})
		if frame.Mode == types.FrameModeVerify {
			return fmt.Errorf("%w: frame %d: %v", ErrFrameTxVerifyFailed, i, vmErr)
		}
		return nil
	}

	logs := ft.evm.StateDB.LogsSince(logStart)
	ft.setResult(i, vm.FrameResult{
		Status:           vm.FrameStatusSuccess,
		ExecutionGasUsed: used,
		StateGasUsed:     0,
		Logs:             logs,
	})
	return nil
}

// chargeEntryAccess deducts the warm/cold account access cost for target from
// gasLeft. It returns the remaining gas and whether the charge fit. On success
// a cold access is added to the shared access list.
func (ft *frameTransition) chargeEntryAccess(target common.Address, gasLeft uint64) (uint64, bool) {
	if ft.evm.StateDB.AddressInAccessList(target) {
		if gasLeft < params.WarmStorageReadCostEIP2929 {
			return 0, false
		}
		return gasLeft - params.WarmStorageReadCostEIP2929, true
	}
	if gasLeft < params.ColdAccountAccessCostEIP2929 {
		return 0, false
	}
	ft.evm.StateDB.AddAddressToAccessList(target)
	return gasLeft - params.ColdAccountAccessCostEIP2929, true
}

// dispatch sends the frame to the correct execution path. It returns the gas
// left after the call and the VM error (if any). Default code draws no
// execution gas of its own.
func (ft *frameTransition) dispatch(frame *types.Frame, index int, caller, target common.Address, gas uint64) (uint64, error) {
	// Expiry verifier frames run the canonical bytecode regardless of on-chain
	// code, so an absent contract cannot make expiry checks vacuously succeed.
	if frame.IsExpiryVerifierFrame() {
		_, left, err := ft.evm.StaticCallCode(caller, target, types.ExpiryVerifierRuntimeCode, frame.Data, gas)
		return left, err
	}
	if ft.evm.IsPrecompile(target) {
		if frame.Mode == types.FrameModeVerify {
			_, left, err := ft.evm.FrameStaticCall(caller, target, frame.Data, gas)
			return left, err
		}
		_, left, err := ft.evm.Call(caller, target, frame.Data, gas, frameValue(frame))
		return left, err
	}
	// Empty code (including a non-existent account) dispatches the EIP-8141
	// default code. Delegation designators are non-empty and are resolved by the
	// normal call path.
	if len(ft.evm.StateDB.GetCode(target)) == 0 {
		return ft.runDefaultCode(frame, index, caller, target, gas)
	}
	if frame.Mode == types.FrameModeVerify {
		_, left, err := ft.evm.FrameStaticCall(caller, target, frame.Data, gas)
		return left, err
	}
	_, left, err := ft.evm.Call(caller, target, frame.Data, gas, frameValue(frame))
	return left, err
}

// frameValue returns the frame value as a uint256, treating nil as zero.
func frameValue(frame *types.Frame) *uint256.Int {
	if frame.Value == nil {
		return new(uint256.Int)
	}
	return frame.Value
}

// runDefaultCode implements the EIP-8141 default code path for accounts without
// deployed code (and without an EIP-7702 delegation indicator).
func (ft *frameTransition) runDefaultCode(frame *types.Frame, index int, caller, target common.Address, gas uint64) (uint64, error) {
	// A value-carrying frame still performs the top-level value transfer, even
	// when the target has no code.
	if v := frameValue(frame); v.Sign() > 0 {
		if !ft.evm.Context.CanTransfer(ft.evm.StateDB, caller, v) {
			return gas, vm.ErrInsufficientBalance
		}
		ft.evm.Context.Transfer(ft.evm.StateDB, caller, target, v)
	}
	if frame.Mode != types.FrameModeVerify {
		// DEFAULT and SENDER default code succeed as if calling empty code.
		return gas, nil
	}
	// VERIFY default code: validate the approval signature and request approval.
	allowed := frame.Flags & types.ApproveScopeMask
	if allowed == types.ApproveScopeNone {
		return gas, errors.New("frame transaction: default VERIFY code with no approval scope")
	}
	sigIndex := 1
	if allowed&types.ApproveScopeExecution != 0 {
		sigIndex = 0
	}
	if sigIndex >= len(ft.tx.Signatures) {
		return gas, fmt.Errorf("frame transaction: default VERIFY code missing signature index %d", sigIndex)
	}
	sig := &ft.tx.Signatures[sigIndex]
	if sig.Scheme != types.SigSchemeSecp256k1 || len(sig.Msg) != 0 {
		return gas, errors.New("frame transaction: default VERIFY code requires an empty-msg SECP256K1 signature")
	}
	signer, ok := ft.tx.ResolvedSigner(sig)
	if !ok || signer != target {
		return gas, errors.New("frame transaction: default VERIFY code signer mismatch")
	}
	if err := ft.approval.Approve(allowed, index, target); err != nil {
		return gas, err
	}
	return gas, nil
}

// settle computes the EIP-8141 gas accounting under XDC deviations D-A (no
// state gas) and D-D (1D post-refund block accounting). It moves no money.
func (ft *frameTransition) settle() *FrameExecutionResult {
	var txUnusedGas uint64
	var txStateGas uint64
	for i, frame := range ft.tx.Frames {
		r := ft.results[i]
		txUnusedGas += frame.Limits.Execution - r.ExecutionGasUsed
		txStateGas += r.StateGasUsed
	}
	gasUsedBeforeRefund := ft.standard - txUnusedGas

	refund := ft.evm.StateDB.GetRefund()
	appliedRefund := refund
	if maxRefund := gasUsedBeforeRefund / params.RefundQuotientEIP3529; appliedRefund > maxRefund {
		appliedRefund = maxRefund
	}
	gasUsedAfterRefund := gasUsedBeforeRefund - appliedRefund

	// Under D-A the state dimension is zero, so tx_execution_gas is the total.
	executionGas := gasUsedAfterRefund
	if executionGas < ft.floor {
		executionGas = ft.floor
	}
	// The uint64 subtraction above is safe: gasUsedBeforeRefund is derived from
	// the transaction's standard limit and per-frame usage bounded by it.
	if txStateGas > executionGas {
		// Defensive: should never happen under D-A.
		txStateGas = 0
	}
	return &FrameExecutionResult{
		UsedGas:             executionGas,
		GasUsedBeforeRefund: gasUsedBeforeRefund,
		AppliedRefund:       appliedRefund,
		ExecutionGasUsed:    executionGas,
		StateGasUsed:        txStateGas,
		Frames:              append([]vm.FrameResult(nil), ft.results...),
	}
}
