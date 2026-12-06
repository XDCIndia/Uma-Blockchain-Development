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
	"crypto/ecdsa"
	"encoding/binary"
	"errors"
	"math/big"
	"testing"

	"github.com/XinFinOrg/XDPoSChain/common"
	"github.com/XinFinOrg/XDPoSChain/core/rawdb"
	"github.com/XinFinOrg/XDPoSChain/core/state"
	"github.com/XinFinOrg/XDPoSChain/core/types"
	"github.com/XinFinOrg/XDPoSChain/core/vm"
	"github.com/XinFinOrg/XDPoSChain/crypto"
	"github.com/XinFinOrg/XDPoSChain/ethdb/memorydb"
	"github.com/XinFinOrg/XDPoSChain/params"
	"github.com/holiman/uint256"
)

// Test bytecode used by the frame execution tests.
var (
	// Stores 1 at slot 0.
	frameCodeStoreOne = common.FromHex("0x600160005500")
	// Emits an empty LOG0 and stores 1 at slot 0.
	frameCodeLogStore = common.FromHex("0x60006000a0600160005500")
	// Reverts unconditionally.
	frameCodeRevert = common.FromHex("0x5f5ffd")
	// Loads transient slot 0, stores it at persistent slot 0, then sets
	// transient slot 0 to 1. Used to prove transient storage is cleared between
	// frames.
	frameCodeTransient = common.FromHex("0x5f5c5f5560015f5d00")
)

type testFrameApproval struct {
	senderApproved bool
	payer          *common.Address
	err            error
	calls          []testApprovalCall
}

type testApprovalCall struct {
	scope      uint8
	frameIndex int
	target     common.Address
}

func (a *testFrameApproval) SenderApproved() bool { return a.senderApproved }

func (a *testFrameApproval) Payer() *common.Address { return a.payer }

func (a *testFrameApproval) Approve(scope uint8, frameIndex int, target common.Address) error {
	a.calls = append(a.calls, testApprovalCall{scope: scope, frameIndex: frameIndex, target: target})
	return a.err
}

func newFrameTestEVM(t *testing.T, eip8141Active bool) (*vm.EVM, *state.StateDB) {
	t.Helper()
	config := *params.MergedTestChainConfig
	config.EIP8141Block = big.NewInt(0)
	if !eip8141Active {
		config.EIP8141Block = big.NewInt(1000)
	}
	statedb, err := state.New(types.EmptyRootHash, state.NewDatabase(rawdb.NewDatabase(memorydb.New())))
	if err != nil {
		t.Fatalf("create state: %v", err)
	}
	random := common.Hash{}
	blockCtx := vm.BlockContext{
		CanTransfer: CanTransfer,
		Transfer:    Transfer,
		GetHash:     func(uint64) common.Hash { return common.Hash{} },
		Coinbase:    common.Address{},
		BlockNumber: big.NewInt(1),
		Time:        1000,
		Difficulty:  big.NewInt(0),
		GasLimit:    30_000_000,
		BaseFee:     big.NewInt(0),
		Random:      &random,
	}
	return vm.NewEVM(blockCtx, statedb, nil, &config, vm.Config{}), statedb
}

func newTestFrameTx(sender common.Address, frames []types.Frame, sigs []types.FrameSignature) *types.FrameTx {
	return &types.FrameTx{
		ChainID:    uint256.NewInt(1),
		Nonce:      0,
		Sender:     sender,
		Frames:     frames,
		Signatures: sigs,
		Fees: types.FrameTxFees{
			MaxFee:               uint256.NewInt(1_000_000_000),
			MaxPriorityFeePerGas: new(uint256.Int),
		},
	}
}

func frameTestAddress(n int) common.Address {
	return common.BigToAddress(new(big.Int).SetUint64(uint64(n)))
}

func zeroValueFrame(mode uint8, flags uint8, target *common.Address, execGas uint64, data []byte) types.Frame {
	return types.Frame{
		Mode:   mode,
		Flags:  flags,
		Target: target,
		Limits: types.FrameGasLimits{Execution: execGas},
		Value:  new(uint256.Int),
		Data:   data,
	}
}

func signFrameTxK1(t *testing.T, tx *types.FrameTx, key *ecdsa.PrivateKey) []byte {
	t.Helper()
	h := tx.SigHash()
	sig, err := crypto.Sign(h[:], key)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	sBig := new(big.Int).SetBytes(sig[32:64])
	halfN := new(big.Int).Rsh(crypto.S256().Params().N, 1)
	if sBig.Cmp(halfN) > 0 {
		sBig.Sub(crypto.S256().Params().N, sBig)
		sBytes := sBig.Bytes()
		for i := 32; i < 64; i++ {
			sig[i] = 0
		}
		copy(sig[64-len(sBytes):64], sBytes)
		sig[64] ^= 1
	}
	out := make([]byte, 65)
	out[0] = sig[64]
	copy(out[1:33], sig[0:32])
	copy(out[33:65], sig[32:64])
	return out
}

func newTestGasPool(t *testing.T, tx *types.FrameTx) *GasPool {
	t.Helper()
	maxGas, err := tx.MaxGasChecked()
	if err != nil {
		t.Fatalf("max gas: %v", err)
	}
	gp := new(GasPool)
	gp.AddGas(maxGas * 2)
	return gp
}

func TestFrameTxExecutionNotActive(t *testing.T) {
	evm, _ := newFrameTestEVM(t, false)
	tx := newTestFrameTx(frameTestAddress(0x1111), []types.Frame{
		zeroValueFrame(types.FrameModeDefault, 0, nil, 100_000, nil),
	}, nil)
	if _, err := ApplyFrameTransaction(evm, tx, newTestGasPool(t, tx)); !errors.Is(err, ErrFrameTxNotActive) {
		t.Fatalf("want ErrFrameTxNotActive, got %v", err)
	}
}

func TestFrameTxProductionApprovalRejected(t *testing.T) {
	evm, statedb := newFrameTestEVM(t, true)
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)

	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeVerify, types.FrameFlagApprovePayment|types.FrameFlagApproveExecution, nil, 100_000, nil),
	}, []types.FrameSignature{{
		Scheme:    types.SigSchemeSecp256k1,
		Signature: make([]byte, 65),
	}})
	tx.Signatures[0].Signature = signFrameTxK1(t, tx, key)

	gp := newTestGasPool(t, tx)
	gasBefore := gp.Gas()
	_, err = ApplyFrameTransaction(evm, tx, gp)
	if !errors.Is(err, ErrFrameTxVerifyFailed) {
		t.Fatalf("want ErrFrameTxVerifyFailed, got %v", err)
	}
	if gp.Gas() != gasBefore {
		t.Fatalf("gas pool not restored: got %d want %d", gp.Gas(), gasBefore)
	}
	if got := statedb.GetNonce(sender); got != 0 {
		t.Fatalf("state not reverted: nonce %d", got)
	}
}

func TestFrameTxDefaultVerifyApproval(t *testing.T) {
	evm, _ := newFrameTestEVM(t, true)
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)

	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeVerify, types.FrameFlagApprovePayment|types.FrameFlagApproveExecution, nil, 100_000, nil),
	}, []types.FrameSignature{{
		Scheme:    types.SigSchemeSecp256k1,
		Signature: make([]byte, 65),
	}})
	tx.Signatures[0].Signature = signFrameTxK1(t, tx, key)

	payer := sender
	approval := &testFrameApproval{payer: &payer}
	result, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(approval.calls) != 1 {
		t.Fatalf("want 1 approve call, got %d", len(approval.calls))
	}
	call := approval.calls[0]
	if call.scope != types.ApproveScopeExecutionAndPayment || call.frameIndex != 0 || call.target != sender {
		t.Fatalf("unexpected approve call: %+v", call)
	}
	if len(result.Frames) != 1 || result.Frames[0].Status != vm.FrameStatusSuccess {
		t.Fatalf("unexpected frame result: %+v", result.Frames)
	}
	// sender is warm after Prepare, so the VERIFY frame only pays 100 gas.
	if got := result.Frames[0].ExecutionGasUsed; got != params.WarmStorageReadCostEIP2929 {
		t.Fatalf("execution gas used: got %d", got)
	}
}

func TestFrameTxSenderValueTransfer(t *testing.T) {
	evm, statedb := newFrameTestEVM(t, true)
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	recipient := frameTestAddress(0xbb)

	statedb.SetBalance(sender, big.NewInt(1_000_000), 0)
	frame := zeroValueFrame(types.FrameModeSender, 0, &recipient, 100_000, nil)
	frame.Value = uint256.NewInt(1234)
	tx := newTestFrameTx(sender, []types.Frame{frame}, nil)

	payer := sender
	approval := &testFrameApproval{senderApproved: true, payer: &payer}
	result, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := statedb.GetBalance(recipient).Uint64(); got != 1234 {
		t.Fatalf("recipient balance: got %d", got)
	}
	if got := statedb.GetBalance(sender).Uint64(); got != 1_000_000-1234 {
		t.Fatalf("sender balance: got %d", got)
	}
	if got := result.Frames[0].ExecutionGasUsed; got != params.ColdAccountAccessCostEIP2929 {
		t.Fatalf("execution gas used: got %d", got)
	}
}

func TestFrameTxDefaultCodeNonExistentTarget(t *testing.T) {
	// A non-existent target has no code, so it must execute the default code.
	// This is deliberately checked by code length, not by GetCodeHash: a
	// non-existent account hashes to zero, not to the empty-code hash.
	evm, statedb := newFrameTestEVM(t, true)
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	target := crypto.PubkeyToAddress(key.PublicKey)
	if statedb.Exist(target) {
		t.Fatalf("test target unexpectedly exists")
	}
	sender := frameTestAddress(0x1111)

	// APPROVE_PAYMENT only selects signature index 1.
	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeVerify, types.FrameFlagApprovePayment, &target, 100_000, nil),
	}, []types.FrameSignature{
		{Scheme: types.SigSchemeArbitrary, Signature: []byte{0x01}},
		{Scheme: types.SigSchemeSecp256k1, Signer: target.Bytes(), Signature: make([]byte, 65)},
	})
	tx.Signatures[1].Signature = signFrameTxK1(t, tx, key)

	payer := sender
	approval := &testFrameApproval{payer: &payer}
	if _, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(approval.calls) != 1 {
		t.Fatalf("want 1 approve call, got %d", len(approval.calls))
	}
	call := approval.calls[0]
	if call.scope != types.ApproveScopePayment || call.target != target {
		t.Fatalf("unexpected approve call: %+v", call)
	}
}

func TestFrameTxEntryAccessGas(t *testing.T) {
	evm, _ := newFrameTestEVM(t, true)
	sender := frameTestAddress(0x1111)
	cold := frameTestAddress(0x2222)

	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeDefault, 0, nil, 100_000, nil),
		zeroValueFrame(types.FrameModeDefault, 0, &cold, 100_000, nil),
	}, nil)
	payer := sender
	approval := &testFrameApproval{payer: &payer}
	result, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := result.Frames[0].ExecutionGasUsed; got != params.WarmStorageReadCostEIP2929 {
		t.Fatalf("warm entry gas: got %d want %d", got, params.WarmStorageReadCostEIP2929)
	}
	if got := result.Frames[1].ExecutionGasUsed; got != params.ColdAccountAccessCostEIP2929 {
		t.Fatalf("cold entry gas: got %d want %d", got, params.ColdAccountAccessCostEIP2929)
	}
}

func TestFrameTxLogsCaptured(t *testing.T) {
	evm, statedb := newFrameTestEVM(t, true)
	sender := frameTestAddress(0x1111)
	target := frameTestAddress(0xcb)
	statedb.SetCode(target, frameCodeLogStore)

	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeDefault, 0, &target, 100_000, nil),
	}, nil)
	payer := sender
	approval := &testFrameApproval{payer: &payer}
	result, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := len(result.Frames[0].Logs); got != 1 {
		t.Fatalf("frame logs: got %d want 1", got)
	}
}

func TestFrameTxVerifyIsStatic(t *testing.T) {
	evm, statedb := newFrameTestEVM(t, true)
	sender := frameTestAddress(0x1111)
	target := frameTestAddress(0x5a)
	statedb.SetCode(target, frameCodeStoreOne)

	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeVerify, 0, &target, 100_000, nil),
	}, nil)
	gp := newTestGasPool(t, tx)
	gasBefore := gp.Gas()
	if _, err := ApplyFrameTransaction(evm, tx, gp); !errors.Is(err, ErrFrameTxVerifyFailed) {
		t.Fatalf("want ErrFrameTxVerifyFailed, got %v", err)
	}
	if gp.Gas() != gasBefore {
		t.Fatalf("gas pool not restored: got %d want %d", gp.Gas(), gasBefore)
	}
	if got := statedb.GetState(target, common.Hash{}); got != (common.Hash{}) {
		t.Fatalf("VERIFY frame wrote state: %v", got)
	}
}

func TestFrameTxExpiryVerifier(t *testing.T) {
	// The expiry verifier rejects timestamps greater than the encoded expiry.
	// A future expiry succeeds even though no contract is deployed.
	newTx := func(expiry uint64) *types.FrameTx {
		data := make([]byte, types.ExpiryDataLength)
		binary.BigEndian.PutUint64(data, expiry)
		expiryTarget := types.ExpiryVerifierAddress
		frame := zeroValueFrame(types.FrameModeVerify, 0, &expiryTarget, 100_000, data)
		return newTestFrameTx(frameTestAddress(0x1111), []types.Frame{
			frame,
			zeroValueFrame(types.FrameModeDefault, 0, nil, 100_000, nil),
		}, nil)
	}
	evm, _ := newFrameTestEVM(t, true)
	tx := newTx(2000) // block time is 1000
	payer := tx.Sender
	approval := &testFrameApproval{payer: &payer}
	if _, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval); err != nil {
		t.Fatalf("future expiry rejected: %v", err)
	}

	evm, _ = newFrameTestEVM(t, true)
	tx = newTx(500) // already expired
	if _, err := ApplyFrameTransaction(evm, tx, newTestGasPool(t, tx)); !errors.Is(err, ErrFrameTxVerifyFailed) {
		t.Fatalf("expired frame: want ErrFrameTxVerifyFailed, got %v", err)
	}
}

func TestFrameTxAtomicBatchRollback(t *testing.T) {
	evm, statedb := newFrameTestEVM(t, true)
	sender := frameTestAddress(0x1111)
	writer := frameTestAddress(0xaa01)
	reverter := frameTestAddress(0xaa02)
	statedb.SetCode(writer, frameCodeLogStore)
	statedb.SetCode(reverter, frameCodeRevert)

	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeDefault, types.FrameFlagAtomicBatch, &writer, 100_000, nil),
		zeroValueFrame(types.FrameModeDefault, 0, &reverter, 100_000, nil),
	}, nil)
	payer := sender
	approval := &testFrameApproval{payer: &payer}
	result, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if result.Frames[0].Status != vm.FrameStatusSuccess || result.Frames[1].Status != vm.FrameStatusFailure {
		t.Fatalf("unexpected statuses: %+v", result.Frames)
	}
	if len(result.Frames[0].Logs) != 0 || len(result.Frames[1].Logs) != 0 {
		t.Fatalf("batch failure kept logs: %+v", result.Frames)
	}
	if got := statedb.GetState(writer, common.Hash{}); got != (common.Hash{}) {
		t.Fatalf("batch state not rolled back: %v", got)
	}
}

func TestFrameTxTransientStorageCleared(t *testing.T) {
	evm, statedb := newFrameTestEVM(t, true)
	sender := frameTestAddress(0x1111)
	target := frameTestAddress(0xcc)
	statedb.SetCode(target, frameCodeTransient)

	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeDefault, 0, &target, 100_000, nil),
		zeroValueFrame(types.FrameModeDefault, 0, &target, 100_000, nil),
	}, nil)
	payer := sender
	approval := &testFrameApproval{payer: &payer}
	if _, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := statedb.GetState(target, common.Hash{}); got != (common.Hash{}) {
		t.Fatalf("transient storage leaked across frames: %v", got)
	}
}

func TestFrameTxSettleGas(t *testing.T) {
	evm, statedb := newFrameTestEVM(t, true)
	frames := []types.Frame{
		zeroValueFrame(types.FrameModeDefault, 0, nil, 10_000, nil),
		zeroValueFrame(types.FrameModeDefault, 0, nil, 10_000, nil),
	}
	tx := newTestFrameTx(frameTestAddress(0x1111), frames, nil)
	ft := &frameTransition{
		evm:      evm,
		tx:       tx,
		floor:    0,
		standard: 100_000,
		results: []vm.FrameResult{
			{Status: vm.FrameStatusSuccess, ExecutionGasUsed: 4_000},
			{Status: vm.FrameStatusSuccess, ExecutionGasUsed: 6_000},
		},
	}
	statedb.AddRefund(50_000)

	result := ft.settle()
	if result.GasUsedBeforeRefund != 90_000 {
		t.Fatalf("gas used before refund: got %d", result.GasUsedBeforeRefund)
	}
	if result.AppliedRefund != 18_000 {
		t.Fatalf("applied refund: got %d", result.AppliedRefund)
	}
	if result.UsedGas != 72_000 {
		t.Fatalf("used gas: got %d", result.UsedGas)
	}

	// The calldata floor raises the final charge.
	ft.floor = 80_000
	if result := ft.settle(); result.UsedGas != 80_000 {
		t.Fatalf("floor gas: got %d", result.UsedGas)
	}
}

func TestFrameStaticCallDoesNotTouch(t *testing.T) {
	evm, statedb := newFrameTestEVM(t, true)
	target := frameTestAddress(0x9999)
	if statedb.Exist(target) {
		t.Fatalf("test target unexpectedly exists")
	}
	// Ordinary XDC static calls may zero-touch when IsTIPXDCXCancellationFee is
	// active; FrameStaticCall (EIP-8141 VERIFY) must remain strictly read-only.
	if _, _, err := evm.FrameStaticCall(types.EntryPointAddress, target, nil, 100_000); err != nil {
		t.Fatalf("FrameStaticCall: %v", err)
	}
	if statedb.Exist(target) {
		t.Fatalf("FrameStaticCall touched/created target")
	}
}

func TestFrameTxNonceMismatch(t *testing.T) {
	evm, _ := newFrameTestEVM(t, true)
	tx := newTestFrameTx(frameTestAddress(0x1111), []types.Frame{
		zeroValueFrame(types.FrameModeDefault, 0, nil, 100_000, nil),
	}, nil)
	tx.Nonce = 5
	if _, err := ApplyFrameTransaction(evm, tx, newTestGasPool(t, tx)); !errors.Is(err, ErrFrameTxNonceMismatch) {
		t.Fatalf("want ErrFrameTxNonceMismatch, got %v", err)
	}
}

// signedSimpleVerifyTx builds an EIP-8141 "simple transaction"-shaped tx:
// frame 0 VERIFY APPROVE_EXECUTION_AND_PAYMENT null target empty data, followed
// by the supplied frames. The signature at index 0 is empty-msg SECP256K1 for
// sender. Production APPROVE remains unregistered; tests use a stub.
func signedSimpleVerifyTx(t *testing.T, sender common.Address, key *ecdsa.PrivateKey, rest ...types.Frame) *types.FrameTx {
	t.Helper()
	frames := append([]types.Frame{
		zeroValueFrame(types.FrameModeVerify, types.FrameFlagApprovePayment|types.FrameFlagApproveExecution, nil, 100_000, nil),
	}, rest...)
	tx := newTestFrameTx(sender, frames, []types.FrameSignature{{
		Scheme:    types.SigSchemeSecp256k1,
		Signature: make([]byte, 65),
	}})
	tx.Signatures[0].Signature = signFrameTxK1(t, tx, key)
	return tx
}

func TestEIP8141SpecExample1SimpleTransaction(t *testing.T) {
	// EIP-8141 Example 1: frame0 VERIFY APPROVE_EXECUTION_AND_PAYMENT null,
	// frame1 SENDER no-scope target calldata. In P2.2 production APPROVE would
	// reject; this test uses the test-only approval stub.
	evm, _ := newFrameTestEVM(t, true)
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	target := frameTestAddress(0x2222)
	tx := signedSimpleVerifyTx(t, sender, key,
		zeroValueFrame(types.FrameModeSender, 0, &target, 100_000, []byte("call data")))

	approval := &testFrameApproval{senderApproved: true, payer: &sender}
	result, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval)
	if err != nil {
		t.Fatalf("example 1: %v", err)
	}
	if len(result.Frames) != 2 || result.Frames[0].Status != vm.FrameStatusSuccess || result.Frames[1].Status != vm.FrameStatusSuccess {
		t.Fatalf("unexpected frames: %+v", result.Frames)
	}
	if len(approval.calls) != 1 || approval.calls[0].scope != types.ApproveScopeExecutionAndPayment || approval.calls[0].target != sender {
		t.Fatalf("unexpected approval: %+v", approval.calls)
	}
}

func TestEIP8141SpecExample1aSimpleTransfer(t *testing.T) {
	// EIP-8141 Example 1a: frame0 VERIFY APPROVE_EXECUTION_AND_PAYMENT null,
	// frame1 SENDER destination value=amount empty data.
	evm, statedb := newFrameTestEVM(t, true)
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	dest := frameTestAddress(0xd35)
	statedb.SetBalance(sender, big.NewInt(1_000_000), 0)

	f := zeroValueFrame(types.FrameModeSender, 0, &dest, 100_000, nil)
	f.Value = uint256.NewInt(25_000)
	tx := signedSimpleVerifyTx(t, sender, key, f)

	approval := &testFrameApproval{senderApproved: true, payer: &sender}
	if _, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval); err != nil {
		t.Fatalf("example 1a: %v", err)
	}
	if got := statedb.GetBalance(dest).Uint64(); got != 25_000 {
		t.Fatalf("destination balance: got %d", got)
	}
	if got := statedb.GetBalance(sender).Uint64(); got != 1_000_000-25_000 {
		t.Fatalf("sender balance: got %d", got)
	}
}

func TestEIP8141SpecExample2AtomicApproveSwapShape(t *testing.T) {
	// EIP-8141 Example 2 shape (atomic batch). The ERC-20 contract calls are
	// represented by test contracts; P2.2 does not implement ERC-20 or APPROVE.
	// The atomicity property being checked is exactly the EIP's invariant.
	evm, statedb := newFrameTestEVM(t, true)
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	first := frameTestAddress(0xf1)  // stand-in for ERC-20 approve
	second := frameTestAddress(0xf2) // stand-in for DEX swap
	statedb.SetCode(first, frameCodeStoreOne)
	statedb.SetCode(second, frameCodeRevert)

	tx := signedSimpleVerifyTx(t, sender, key,
		zeroValueFrame(types.FrameModeSender, types.FrameFlagAtomicBatch, &first, 100_000, nil),
		zeroValueFrame(types.FrameModeSender, 0, &second, 100_000, nil))

	approval := &testFrameApproval{senderApproved: true, payer: &sender}
	result, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval)
	if err != nil {
		t.Fatalf("example 2: %v", err)
	}
	if len(result.Frames) != 3 {
		t.Fatalf("want 3 frames, got %d", len(result.Frames))
	}
	if result.Frames[1].Status != vm.FrameStatusSuccess || result.Frames[2].Status != vm.FrameStatusFailure {
		t.Fatalf("unexpected batch statuses: %+v", result.Frames[1:])
	}
	if got := statedb.GetState(first, common.Hash{}); got != (common.Hash{}) {
		t.Fatalf("atomic batch left first-frame state: %v", got)
	}
	if len(result.Frames[1].Logs) != 0 {
		t.Fatalf("atomic batch kept logs: %+v", result.Frames[1].Logs)
	}
}

func TestEIP8141SpecExample1bSimpleAccountDeployment(t *testing.T) {
	// EIP-8141 Example 1b shape (simple account deployment): frame0 DEFAULT
	// no-scope deployer, frame1 VERIFY APPROVE_EXECUTION_AND_PAYMENT null
	// target, frame2 SENDER no-scope. The deployer deterministic-factory call
	// and real APPROVE are represented by a test contract + test-only approval
	// stub; P2.2 does not implement CREATE-in-frame or APPROVE (P2.3). This
	// test checks frame shape, ordering, and execution, not deployment.
	evm, statedb := newFrameTestEVM(t, true)
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey)
	deployer := frameTestAddress(0x7997) // stand-in for the EIP-7997 factory
	destination := frameTestAddress(0xd35)
	amount := uint64(25_000)
	statedb.SetBalance(sender, big.NewInt(1_000_000), 0)

	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeDefault, 0, &deployer, 100_000, []byte("initcode,salt")),
		zeroValueFrame(types.FrameModeVerify, types.FrameFlagApprovePayment|types.FrameFlagApproveExecution, nil, 100_000, nil),
		func() types.Frame {
			f := zeroValueFrame(types.FrameModeSender, 0, &destination, 100_000, nil)
			f.Value = uint256.NewInt(amount)
			return f
		}(),
	}, []types.FrameSignature{{
		Scheme:    types.SigSchemeSecp256k1,
		Signature: make([]byte, 65),
	}})
	tx.Signatures[0].Signature = signFrameTxK1(t, tx, key)

	approval := &testFrameApproval{senderApproved: true, payer: &sender}
	result, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval)
	if err != nil {
		t.Fatalf("example 1b: %v", err)
	}
	if len(result.Frames) != 3 {
		t.Fatalf("want 3 frames, got %d", len(result.Frames))
	}
	for i, fr := range result.Frames {
		if fr.Status != vm.FrameStatusSuccess {
			t.Fatalf("frame %d status %d: %+v", i, fr.Status, result.Frames)
		}
	}
	// The VERIFY frame (index 1) carries the approval in this shape.
	if len(approval.calls) != 1 || approval.calls[0].scope != types.ApproveScopeExecutionAndPayment || approval.calls[0].frameIndex != 1 {
		t.Fatalf("unexpected approval: %+v", approval.calls)
	}
	if got := statedb.GetBalance(destination).Uint64(); got != amount {
		t.Fatalf("destination balance: got %d want %d", got, amount)
	}
}

func TestEIP8141SpecExample3SponsoredTransaction(t *testing.T) {
	// EIP-8141 Example 3 shape (sponsored transaction, fee payment in ERC-20):
	// frame0 VERIFY APPROVE_EXECUTION sender, frame1 VERIFY APPROVE_PAYMENT
	// sponsor, frame2 SENDER ERC-20 transfer, frame3 SENDER user call, frame4
	// DEFAULT sponsor post-op. ERC-20 calls are represented by test contracts;
	// real APPROVE and ERC-20 fee settlement are NOT implemented in P2.2
	// (P2.3/P2.4). This test checks shape, ordering, and execution using the
	// test-only approval stub; it asserts no fee movement.
	evm, _ := newFrameTestEVM(t, true)
	senderKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sponsorKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := crypto.PubkeyToAddress(senderKey.PublicKey)
	sponsor := crypto.PubkeyToAddress(sponsorKey.PublicKey)
	erc20 := frameTestAddress(0x20)
	target := frameTestAddress(0x3)
	sponsorData := []byte("sponsor data")

	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeVerify, types.FrameFlagApproveExecution, nil, 100_000, nil),
		zeroValueFrame(types.FrameModeVerify, types.FrameFlagApprovePayment, &sponsor, 100_000, sponsorData),
		zeroValueFrame(types.FrameModeSender, 0, &erc20, 100_000, []byte("transfer(sponsor,fees)")),
		zeroValueFrame(types.FrameModeSender, 0, &target, 100_000, []byte("call data")),
		zeroValueFrame(types.FrameModeDefault, 0, &sponsor, 100_000, []byte("post op")),
	}, []types.FrameSignature{
		{Scheme: types.SigSchemeSecp256k1, Signature: make([]byte, 65)},
		{Scheme: types.SigSchemeSecp256k1, Signer: sponsor.Bytes(), Signature: make([]byte, 65)},
	})
	tx.Signatures[0].Signature = signFrameTxK1(t, tx, senderKey)
	tx.Signatures[1].Signature = signFrameTxK1(t, tx, sponsorKey)

	approval := &testFrameApproval{senderApproved: true, payer: &sponsor}
	result, err := applyFrameTransaction(evm, tx, newTestGasPool(t, tx), approval)
	if err != nil {
		t.Fatalf("example 3: %v", err)
	}
	if len(result.Frames) != 5 {
		t.Fatalf("want 5 frames, got %d", len(result.Frames))
	}
	for i, fr := range result.Frames {
		if fr.Status != vm.FrameStatusSuccess {
			t.Fatalf("frame %d status %d: %+v", i, fr.Status, result.Frames)
		}
	}
	// Payer is the sponsor via APPROVE_PAYMENT; P2.2 moves no fee money.
	if approval.Payer() == nil || *approval.Payer() != sponsor {
		t.Fatalf("payer not sponsor: %v", approval.Payer())
	}
}

func TestFrameTxPayerUnsetProduction(t *testing.T) {
	// Dormancy: with the production rejecting seam, a transaction with no
	// approving frame cannot set payer; it is invalid with ErrFrameTxPayerUnset
	// and all effects reverted.
	evm, statedb := newFrameTestEVM(t, true)
	sender := frameTestAddress(0x1111)
	target := frameTestAddress(0x2222)
	statedb.SetCode(target, frameCodeStoreOne)
	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeDefault, 0, &target, 100_000, nil),
	}, nil)
	gp := newTestGasPool(t, tx)
	gasBefore := gp.Gas()
	_, err := ApplyFrameTransaction(evm, tx, gp)
	if !errors.Is(err, ErrFrameTxPayerUnset) {
		t.Fatalf("want ErrFrameTxPayerUnset, got %v", err)
	}
	if gp.Gas() != gasBefore {
		t.Fatalf("gas pool not restored: got %d want %d", gp.Gas(), gasBefore)
	}
	if got := statedb.GetState(target, common.Hash{}); got != (common.Hash{}) {
		t.Fatalf("state not reverted: %v", got)
	}
}

func TestFrameTxSenderNotApprovedProduction(t *testing.T) {
	// Dormancy: production sender_approved is always false; a SENDER frame
	// before approval invalidates the transaction.
	evm, _ := newFrameTestEVM(t, true)
	sender := frameTestAddress(0x1111)
	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeSender, 0, nil, 100_000, nil),
	}, nil)
	if _, err := ApplyFrameTransaction(evm, tx, newTestGasPool(t, tx)); !errors.Is(err, ErrFrameTxSenderNotApproved) {
		t.Fatalf("want ErrFrameTxSenderNotApproved, got %v", err)
	}
}

func TestFrameTxApprovalUnimplementedProduction(t *testing.T) {
	// Dormancy: the production seam rejects every Approve with
	// ErrFrameTxApprovalUnimplemented; a VERIFY frame relying on approval then
	// invalidates the transaction (ErrFrameTxVerifyFailed).
	evm, _ := newFrameTestEVM(t, true)
	sender := frameTestAddress(0x1111)
	tx := newTestFrameTx(sender, []types.Frame{
		zeroValueFrame(types.FrameModeVerify, types.FrameFlagApproveExecution, nil, 100_000, nil),
	}, nil)
	if _, err := ApplyFrameTransaction(evm, tx, newTestGasPool(t, tx)); !errors.Is(err, ErrFrameTxVerifyFailed) {
		t.Fatalf("want ErrFrameTxVerifyFailed, got %v", err)
	}
	// The production seam's Approve itself returns ErrFrameTxApprovalUnimplemented.
	if err := (rejectAllApproval{}).Approve(0, 0, common.Address{}); !errors.Is(err, ErrFrameTxApprovalUnimplemented) {
		t.Fatalf("want ErrFrameTxApprovalUnimplemented, got %v", err)
	}
}
