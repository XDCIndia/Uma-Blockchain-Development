// Copyright (c) 2024 XDC Network
// XDC-specific fork block numbers and addresses

package protocol

import (
	"sync"

	"github.com/holiman/uint256"

	"math/big"

	"github.com/erigontech/erigon/common"
	"github.com/erigontech/erigon/execution/state"
	"github.com/erigontech/erigon/execution/tracing"
	"github.com/erigontech/erigon/execution/types"
	"github.com/erigontech/erigon/execution/types/accounts"
	"github.com/erigontech/erigon/execution/vm/evmtypes"
)

// XDC fork block numbers
var (
	// TIPSigning: Block where BlockSigners (0x89) and RandomizeSMC (0x90) transactions become special
	// After this block, these transactions bypass EVM execution and have zero gas cost
	TIPSigningMainnet = big.NewInt(3000000)
	TIPSigningApothem = big.NewInt(3000000)

	// TIPTRC21Fee: Block where transaction fees are routed to coinbase owner instead of coinbase
	// Before: fees go to block producer (coinbase)
	// After: fees go to masternode owner (read from validator contract 0x88)
	TIPTRC21FeeMainnet = big.NewInt(38383838)
	TIPTRC21FeeApothem = big.NewInt(23779191)

	// TIPXDCX: Block where XDCx trading/lending transactions begin to be processed
	// as zero-gas "empty" transactions (no EVM execution, minimal receipt).
	// Mainnet: 38,383,838  Apothem: 23,779,191
	// Matches geth-1.17.3 common/types.go TIPXDCX constant per chain.
	TIPXDCXMainnet = big.NewInt(38383838)
	TIPXDCXApothem = big.NewInt(23779191)

	// TIPXDCXReceiverDisable: Block where the empty-transaction path for XDCx
	// trading/lending is disabled (receiver no longer short-circuits).
	// Mainnet: 80,370,900  Apothem: 66,825,000
	// Matches geth-1.17.3 common/types.go TIPXDCXReceiverDisable constant per chain.
	TIPXDCXReceiverDisableMainnet = big.NewInt(80370900)
	TIPXDCXReceiverDisableApothem = big.NewInt(66825000)
)

// XDC special contract addresses
var (
	XDCBlockSignersAddr = common.HexToAddress("0x0000000000000000000000000000000000000089")
	XDCRandomizeSMCAddr = common.HexToAddress("0x0000000000000000000000000000000000000090")
	XDCValidatorSMCAddr = common.HexToAddress("0x0000000000000000000000000000000000000088")

	// XDCTradingStateAddr is the XDCx trading-state contract address (0x92).
	// Transactions targeting this address between TIPXDCX and TIPXDCXReceiverDisable
	// are routed to the empty-transaction path (zero gas, no EVM).
	// Matches geth-1.17.3 common/xdc_contracts.go TradingStateAddrBinary.
	XDCTradingStateAddr = common.HexToAddress("0x0000000000000000000000000000000000000092")

	// XDCXLendingAddr is the XDCx lending-engine contract address (0x93).
	// Transactions targeting this address between TIPXDCX and TIPXDCXReceiverDisable
	// are routed to the empty-transaction path (zero gas, no EVM).
	// Matches geth-1.17.3 common/xdc_contracts.go XDCXLendingAddressBinary.
	XDCXLendingAddr = common.HexToAddress("0x0000000000000000000000000000000000000093")
)

// TIPSigningLegacyDefault is the TIPSigning fork block of the legacy XDPoSChain
// v2.7.1 base (mainnet/apothem value, 3,000,000). It is the DEFAULT profile for
// any XDPoS chain that is not one of the special registered devnets below:
// a fresh private/persistent XDC net is far below block 3,000,000, so 0x89
// BlockSigners sign() txns are EVM-executed and GAS-CHARGED exactly as the
// legacy oldxdc v2.7.1 validators charge them (IsSpecialTransaction -> false
// while blockNum < TIPSigning). This is the #1339 principle applied to the gas
// profile: identity (chainId) comes from genesis, the fork/gas PROFILE is the
// legacy default — no per-chainId code entry is needed for a new network.
var TIPSigningLegacyDefault = big.NewInt(3000000)

// GetTIPSigningBlock returns the TIPSigning fork block for the given chain ID.
//
// The DEFAULT (any unregistered XDPoS chain, and mainnet/apothem) is the legacy
// XDPoSChain v2.7.1 value 3,000,000 — gas-charged 0x89 below that block. Only
// the two live devnets with a genuinely different, already-deployed TIP profile
// keep a bespoke value (net5050 gasless-from-genesis, net5151 tipSigning=4).
// net5152 is intentionally NOT listed: its legacy v2.7.x validators gas-charge
// 0x89 (round-24), which the 3,000,000 default already reproduces for any block
// below 3,000,000 — so it now inherits the default like every other private net.
func GetTIPSigningBlock(chainID uint64) *big.Int {
	switch chainID {
	case 5151: // net5151 RESET (genesis 0x51b4dfba, 2026-07): tipSigningBlock=4.
		// Registered live devnet: at block 4 the engine wipes the BlockSigners
		// contract (0x89) — see consensus/xdpos.(*XDPoS).Initialize.
		return big.NewInt(4)
	case 5050: // net5050 devnet: TIP signing active from genesis (zero-gas special-tx)
		return big.NewInt(0)
	default: // mainnet (50), apothem (51), net5152, and every unregistered XDPoS
		// private/persistent net: the legacy v2.7.1 gas-charged profile.
		return TIPSigningLegacyDefault
	}
}

// GetTIPTRC21FeeBlock returns the TIPTRC21Fee fork block for the given chain ID
func GetTIPTRC21FeeBlock(chainID uint64) *big.Int {
	switch chainID {
	case 5151: // net5151 RESET: tipTRC21FeeBlock=450 (genesis chain config)
		return big.NewInt(450)
	case 5050, 5152: // devnets: all TIP forks active from genesis
		return big.NewInt(0)
	case 50: // XDC mainnet
		return TIPTRC21FeeMainnet
	case 51: // Apothem testnet
		return TIPTRC21FeeApothem
	default:
		return nil
	}
}

// GetTIPXDCXBlock returns the TIPXDCX fork block for the given chain ID.
// Mainnet: 38,383,838 — Apothem: 23,779,191.
// Matches geth-1.17.3 common/types.go TIPXDCX.
func GetTIPXDCXBlock(chainID uint64) *big.Int {
	switch chainID {
	case 5151: // net5151 RESET: tipXDCXBlock=100 (genesis chain config)
		return big.NewInt(100)
	case 5050, 5152, 8669409671, 8669409672: // devnets: all TIP forks active from genesis
		return big.NewInt(0)
	case 50: // XDC mainnet
		return TIPXDCXMainnet
	case 51: // Apothem testnet
		return TIPXDCXApothem
	default:
		return nil
	}
}

// GetTIPXDCXReceiverDisableBlock returns the TIPXDCXReceiverDisable fork block for the given chain ID.
// Mainnet: 80,370,900 — Apothem: 66,825,000.
// Matches geth-1.17.3 common/types.go TIPXDCXReceiverDisable.
func GetTIPXDCXReceiverDisableBlock(chainID uint64) *big.Int {
	switch chainID {
	case 5151: // net5151 RESET: tipXDCXReceiverDisableBlock=450 — XDCx empty-tx window is [100, 450)
		return big.NewInt(450)
	case 5050, 5152, 8669409671, 8669409672: // devnets: receiver-disable far in future so the XDCx empty-tx window stays OPEN from genesis
		return big.NewInt(1000000000000000000)
	case 50: // XDC mainnet
		return TIPXDCXReceiverDisableMainnet
	case 51: // Apothem testnet
		return TIPXDCXReceiverDisableApothem
	default:
		return nil
	}
}

// GetTIPRandomizeBlock returns the TIPRandomize fork block for the given chain ID.
// TIPRandomize gates V1 candidate-list randomization and the M1→M2 double-validation
// rotation (moveM2) in the XDPoS engine. Mainnet/Apothem: 3,464,000 (matches the
// XDPoSChain constants and the erigon consensus/xdpos package default). net5151 RESET:
// tipRandomizeBlock=4 from the genesis chain config. All other chains keep the
// 3,464,000 default the engine has always used, preserving validated behaviour.
func GetTIPRandomizeBlock(chainID uint64) *big.Int {
	switch chainID {
	case 5151: // net5151 RESET: tipRandomizeBlock=4 (genesis chain config)
		return big.NewInt(4)
	default:
		return big.NewInt(3464000)
	}
}

// registeredXDCChainIDs holds chain IDs proven to run the XDPoS engine at
// runtime but which are NOT one of the compiled-in built-ins below. It is
// populated by RegisterXDCChainID when a genesis file with an "xdpos" config is
// loaded (execution/chain/spec.SpecFromGenesisFile). This is the #1339
// principle: a fresh/persistent XDPoS net identified only by its genesis (no
// --chain built-in name, no code entry) still gets the full XDC gasless-tx,
// system-contract, reward and EIP-2028-off paths — its XDC-ness is derived from
// the engine in its genesis, not from a hardcoded chainId whitelist.
var registeredXDCChainIDs sync.Map // map[uint64]struct{}

// RegisterXDCChainID records that chainID runs the XDPoS engine, so subsequent
// IsXDCChain(chainID) calls return true. Idempotent; safe for concurrent use.
// Called once when an unregistered XDPoS genesis is resolved.
func RegisterXDCChainID(chainID uint64) {
	if chainID == 0 {
		return
	}
	registeredXDCChainIDs.Store(chainID, struct{}{})
}

// IsXDCChain returns true if the chain ID is an XDC network.
// Covers the compiled-in built-ins mainnet (50), Apothem (51), net5050 (5050),
// net5151 (5151), net5152 (5152), net5551 (5551), PLUS any chain registered at
// runtime via RegisterXDCChainID (an unregistered XDPoS net loaded from a
// genesis file — the #1339 default-config path). No new devnet needs a code
// entry here.
func IsXDCChain(chainID *uint256.Int) bool {
	if chainID == nil {
		return false
	}
	id := chainID.Uint64()
	if id == 50 || id == 51 || id == 5050 || id == 5151 || id == 5152 || id == 5551 {
		return true
	}
	_, ok := registeredXDCChainIDs.Load(id)
	return ok
}

// IsEmptyTransaction reports whether a transaction targeting the XDCx trading-
// state (0x92) or lending-engine (0x93) contract should be routed to the
// zero-gas empty-transaction path.
//
// This mirrors geth-1.17.3 params/config.go IsTIPXDCXReceiver:
//
//	isBlockForked(TIPXDCX, num) && !isBlockForked(TIPXDCXReceiverDisable, num)
//
// The window is [TIPXDCX, TIPXDCXReceiverDisable) — inclusive at TIPXDCX,
// exclusive at TIPXDCXReceiverDisable. Outside this window transactions to 0x92
// and 0x93 are processed as normal EVM transactions.
//
// Unlike IsSpecialTransaction (BlockSigners 0x89), these transactions do NOT
// have their sender nonce incremented — the reference ApplyEmptyTransaction
// performs no nonce mutation at all. Callers must NOT route these through
// applyMessage(); instead call ApplyEmptyTransactionResult on the ibs directly.
func IsEmptyTransaction(chainID *uint256.Int, blockNum uint64, to common.Address) bool {
	if !IsXDCChain(chainID) || to == (common.Address{}) {
		return false
	}
	if to != XDCTradingStateAddr && to != XDCXLendingAddr {
		return false
	}

	id := chainID.Uint64()
	tipXDCX := GetTIPXDCXBlock(id)
	tipXDCXReceiverDisable := GetTIPXDCXReceiverDisableBlock(id)

	// isBlockForked(TIPXDCX, blockNum): tipXDCX != nil && blockNum >= tipXDCX
	if tipXDCX == nil || blockNum < tipXDCX.Uint64() {
		return false
	}
	// !isBlockForked(TIPXDCXReceiverDisable, blockNum): receiverDisable == nil || blockNum < receiverDisable
	if tipXDCXReceiverDisable != nil && blockNum >= tipXDCXReceiverDisable.Uint64() {
		return false
	}
	return true
}

// ApplyEmptyTransactionResult executes the XDCx empty-transaction path for
// transactions targeting TradingStateAddr (0x92) or XDCXLendingAddr (0x93)
// between TIPXDCX and TIPXDCXReceiverDisable.
//
// Mirrors geth-1.17.3 core/state_processor.go ApplyEmptyTransaction (lines 555–585):
//   - Finalises the current journal (equivalent to statedb.Finalise(true) on Byzantium).
//   - Emits a single log carrying only the destination address (no topics, no data).
//   - Returns ReceiptGasUsed=0 and BlockGasUsed=0 — the gas pool is untouched.
//   - Does NOT bump the sender's nonce (the reference performs no nonce mutation).
//
// Callers MUST check IsEmptyTransaction before calling this function and MUST
// NOT call ApplyMessage/applyMessage for the same transaction.
func ApplyEmptyTransactionResult(ibs *state.IntraBlockState, to common.Address) evmtypes.ExecutionResult {
	// Equivalent to statedb.Finalise(true) — always Byzantium at TIPXDCX block numbers.
	ibs.SoftFinalise()

	// Emit the minimal log: only Address is set, matching the reference's emptyLog
	// construction (geth-1.17.3 state_processor.go:563–569).
	ibs.AddLog(&types.Log{Address: to})

	// Zero gas, success, no EVM output — identical to ApplyEmptyTransaction's receipt fields.
	return evmtypes.ExecutionResult{
		ReceiptGasUsed:      0,
		BlockRegularGasUsed: 0,
	}
}

// ApplySigningTransactionResult executes the XDC signing-transaction path for
// transactions targeting BlockSigners (0x89) after TIPSigning.
//
// Mirrors geth-1.17.3 core/state_processor.go ApplySigningTransaction:
//   - Finalises the current journal (equivalent to statedb.Finalise(true) on Byzantium).
//   - Bumps the sender's nonce by 1 (unlike ApplyEmptyTransaction which does NOT bump).
//   - Emits a single log carrying only the BlockSigners address (no topics, no data).
//   - Returns ReceiptGasUsed=0 and BlockGasUsed=0 — the gas pool is NOT touched.
//
// CRITICAL: This function MUST be called instead of ApplyMessage for special txs.
// ApplyMessage routes through buyGas → gp.SubGas(msg.Gas()), which fails with
// ErrGasLimitReached when the block gas pool is nearly full and a 200,000-gas
// signing tx arrives (e.g. mainnet block 83,329,009: pool has 81,886 gas left but
// tx[128] requests 200,000). Canonical geth never calls SubGas for signing txs —
// it dispatches to ApplySigningTransaction before the gas pool is consulted.
//
// Callers MUST check IsSpecialTransaction before calling this function and MUST
// NOT call ApplyMessage/applyMessage for the same transaction.
func ApplySigningTransactionResult(ibs *state.IntraBlockState, from accounts.Address) evmtypes.ExecutionResult {
	// Bump the sender's nonce — signing txs DO increment nonce (unlike empty txs).
	// Matches geth-1.17.3 ApplySigningTransaction:statedb.SetNonce(from, nonce+1).
	nonce, _ := ibs.GetNonce(from)
	_ = ibs.SetNonce(from, nonce+1, tracing.NonceChangeEoACall)

	// Emit the minimal log: only Address (=BlockSignersBinary) is set, matching
	// the reference's sigLog construction (geth-1.17.3 state_processor.go:523–527).
	ibs.AddLog(&types.Log{Address: XDCBlockSignersAddr})

	// Zero gas, success, no EVM output — identical to ApplySigningTransaction's receipt fields.
	// Callers are responsible for calling ibs.SoftFinalise() or ibs.FinalizeTx() afterwards,
	// as appropriate for their execution path (exec3 vs applyTransaction).
	return evmtypes.ExecutionResult{
		ReceiptGasUsed:      0,
		BlockRegularGasUsed: 0,
	}
}

// IsSpecialTransaction reports whether a transaction is fully bypassed by the
// XDPoS engine post-TIPSigning: no EVM execution, zero gas, minimal address-only
// log. This is ONLY the BlockSigners (0x89) sign transaction.
//
// RandomizeSMC (0x90) transactions are NOT bypassed — they execute on the EVM and
// consume real gas (e.g. Apothem block 3,000,511 carries five 0x90 txs at 34,591
// gas each = the block's whole 172,955 gasUsed). Canonical routes only 0x89 to
// the zero-gas path (geth-1.17.3 core/state_processor.go: `if to ==
// BlockSignersBinary && IsTIPSigning -> ApplySigningTransaction`); 0x90 falls
// through to the normal ApplyTransaction. Including 0x90 here zeroed its gas and
// broke the block-gas check at the first post-TIPSigning Randomize block.
func IsSpecialTransaction(chainID *uint256.Int, blockNum uint64, to common.Address) bool {
	if !IsXDCChain(chainID) || to == (common.Address{}) {
		return false
	}

	tipSigning := GetTIPSigningBlock(chainID.Uint64())
	if tipSigning == nil || blockNum < tipSigning.Uint64() {
		return false
	}

	return to == XDCBlockSignersAddr
}
