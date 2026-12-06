# XDPoSChain Transaction Types, Encoding/Decoding, and Validation Map

Repository analyzed: `/home/bhatg/XDPoSChain` (upstream XinFinOrg/XDPoSChain, go-ethereum fork)

## 1. Transaction Types

### 1.1 EVM Transaction Types (`core/types/transaction.go:48-54`)

Defined as byte constants (EIP-2718 typed envelope + legacy):

```
LegacyTxType     = 0x00
AccessListTxType = 0x01   // EIP-2930
DynamicFeeTxType = 0x02   // EIP-1559
SetCodeTxType    = 0x04   // EIP-7702 (Prague)
```

There is no Blob (0x03) type — XDPoS does not implement EIP-4844.

### 1.2 XDC-Specific Auxiliary Transaction Types

These are NOT included in blocks directly; they live in dedicated pools and are matched off-chain, then aggregated into block "match batches":

**`OrderTransaction`** — `core/types/order_transaction.go`
- Used by XDCx decentralized exchange (relayer order book).
- Fields (`ordertxdata`): `AccountNonce, Quantity, Price, ExchangeAddress, UserAddress, BaseToken, QuoteToken, Status, Side, Type (MO/LO), OrderID, V, R, S, Hash`.
- Statuses: `NEW, OPEN, PARTIAL_FILLED, FILLED, CANCELLED`. Types: `MO` (market), `LO` (limit).
- Helpers: `IsCancelledOrder()`, `IsMoTypeOrder()`, `IsLoTypeOrder()`, `EncodedSide()` (BUY=0, SELL=1).

**`LendingTransaction`** — `core/types/lending_transaction.go`
- XDCx lending protocol orders.
- Fields (`lendingtxdata`): `AccountNonce, Quantity, Interest, RelayerAddress, UserAddress, CollateralToken, AutoTopUp, LendingToken, Term, Status, Side, Type, LendingId, LendingTradeId, ExtraData, V, R, S, Hash`.
- Statuses: `NEW/OPEN/PARTIAL_FILLED/FILLED/CANCELLED`. Types: `MO, LO, REPAY, TOPUP`. Sides: `BORROW, INVEST`.
- Helpers: `IsCreatedLending()`, `IsCancelledLending()`, `IsRepayLending()`, `IsTopupLending()`, `IsMoTypeLending()`, `IsLoTypeLending()`.

### 1.3 XDC "Special" / System Transactions (block-embedded)

`Transaction.IsSpecialTransaction()` (`transaction.go:552`) → true if `To == BlockSignersBinary || RandomizeSMCBinary`.
`Transaction.IsNonEVMTx()` (`transaction.go:600`) → broader set:
- `BlockSignersBinary` — block-signing markers.
- `XDCXAddrBinary` — XDCx DEX contract trigger.
- `TradingStateAddrBinary` — trading state.
- `XDCXLendingAddressBinary` — lending trigger.
- `XDCXLendingFinalizedTradeAddressBinary` — lending settlement.

Sub-classifiers:
- `IsSigningTransaction()` — to BlockSignersBinary, 4-byte method == `common.SignMethod`.
- `IsVotingTransaction()` — to MasternodeVotingSMC; methods: `VoteMethod`, `ProposeMethod`, `ResignMethod`, `UnvoteMethod`.
- `IsXDCXApplyTransaction(config)` — to `config.XDCXListingSMC`, method `XDCXApplyMethod`.
- `IsXDCZApplyTransaction(config)` — to `config.TRC21IssuerSMC`, method `XDCZApplyMethod`.
- `IsTradingTransaction()`, `IsLendingTransaction()`, `IsLendingFinalizedTradeTransaction()`.
- `IsSkipNonceTransaction()` — nonces not enforced for system addrs.

## 2. Encoding / Decoding

### 2.1 EVM Transactions

**RLP wire format** (`Transaction.EncodeRLP` / `DecodeRLP`):
- Legacy (type 0x00): plain RLP list of the inner `LegacyTx` struct.
- Typed (0x01/0x02/0x04): RLP byte-string envelope containing `[type_byte || rlp(payload)]`.

**Binary canonical format** (`MarshalBinary` / `UnmarshalBinary`):
- Legacy: rlp(tx.inner).
- Typed: `type_byte || rlp(payload)` (no outer RLP).
- Detection rule: first byte > 0x7f ⇒ legacy, else typed.

**`decodeTyped` (`transaction.go:191`)** dispatches on `b[0]`:
- 0x01 → `AccessListTx`
- 0x02 → `DynamicFeeTx`
- 0x04 → `SetCodeTx`
- otherwise → `ErrTxTypeNotSupported`
Then calls `inner.decode(b[1:])` which is plain `rlp.DecodeBytes` (see `tx_access_list.go:127`, `tx_dynamic_fee.go:122`, `tx_setcode.go:226`). `LegacyTx.encode/decode` panics (legacy path handled directly by `Transaction`).

**JSON marshalling** (`transaction_marshalling.go`):
- `txJSON` struct holds all common fields; only relevant ones are populated per type.
- `MarshalJSON` switch on inner type.
- `UnmarshalJSON` switch on `dec.Type` with strict required-field validation per type and signature sanity checks (`sanityCheckSignature`).
- `yParityValue()` resolves `v` vs `yParity` (must match if both present).
- SetCodeTx: chainID/value/sig fields are uint256 with overflow checks.

**Hashing** (`Transaction.Hash`, `transaction.go:488`):
- Legacy: `rlpHash(tx.inner)`.
- Typed: `prefixedRlpHash(tx.Type(), tx.inner)` (keccak(type_byte || rlp)).

**Inner TxData interface** (`transaction.go:77-105`):
Required methods: `txType()`, `copy()`, `chainID()`, `accessList()`, `data()`, `gas()`, `gasPrice()`, `gasTipCap()`, `gasFeeCap()`, `value()`, `nonce()`, `to()`, `rawSignatureValues()`, `setSignatureValues(...)`, `effectiveGasPrice(dst, baseFee)`, `encode(buf)`, `decode(bytes)`.

Implementations:
- `LegacyTx` — `core/types/tx_legacy.go`
- `AccessListTx` — `core/types/tx_access_list.go` (also defines `AccessList`, `AccessTuple`)
- `DynamicFeeTx` — `core/types/tx_dynamic_fee.go`
- `SetCodeTx` — `core/types/tx_setcode.go` (also defines `SetCodeAuthorization`, `SignSetCode`, `Authority()`, delegation prefix `0xef0100`).

### 2.2 Order / Lending Transactions

Both use plain `rlp.Encode(w, &tx.data)` / `s.Decode(&tx.data)` (no EIP-2718 envelope). Hashes are computed as `rlpHash(tx)`. They have atomic `hash/size/from` caches like normal Transactions.

Their *signing* hashes are custom keccak digests (NOT RLP) defined in `order_signing.go` and `lending_signing.go`:
- `OrderCreateHash` / `OrderCancelHash` (concat of exchange/user/base/quote tokens, quantity, price (LO only), side, status, type, nonce, orderID, orderHash).
- `LendingCreateHash` / `LendingCancelHash` / `LendingRepayHash` / `LendingTopUpHash` — differ by side/type and include autoTopUp flag for borrow.

Both are wrapped with the EIP-191 prefix `\x19Ethereum Signed Message:\n32` before secp256k1 signing/recovery.

## 3. Signature Handling (`core/types/transaction_signing.go`)

`Signer` interface: `Sender`, `SignatureValues`, `ChainID`, `Hash`, `Equal`.

Signer chain (each embeds the previous):
```
FrontierSigner  <  HomesteadSigner  <  EIP155Signer  <  eip2930Signer  <  londonSigner  <  pragueSigner
                                        (EIP-155)      (EIP-2930)      (EIP-1559)     (EIP-7702)
```
- `MakeSigner(config, blockNumber)` picks based on chain config fork blocks.
- `LatestSigner(config)` / `LatestSignerForChainID(chainID)` — most permissive.
- `SignTx` / `SignNewTx` / `MustSignNewTx` / `SignSetCode` — produce signatures.
- `Sender(signer, tx)` — recovers and caches sender in `tx.from`.
- `CacheSigner` — explicit warm of cache.
- `decodeSignature`, `recoverPlain`, `deriveChainId`, `isProtectedV`, `sanityCheckSignature` — shared helpers.

Auxiliary signers (XDC-specific):
- `OrderSigner` / `OrderTxSigner` / `OrderSender` / `OrderSignTx` / `CacheOrderSigner` / `MarshalSignature` — `core/types/order_signing.go`.
- `LendingSigner` / `LendingTxSigner` / `LendingSender` / `LendingSignTx` / `CacheLendingSigner` — `core/types/lending_signing.go`.

## 4. Transaction Validation

Validation happens at three layers:

### 4.1 Txpool static validation — `core/txpool/validation.go:51 ValidateTransaction`

Called via `LegacyPool.ValidateTxBasics` (`core/txpool/legacypool/legacypool.go:567`).

Checks (in order):
1. `opts.Accept` bitmap must include `tx.Type()` (pool supports Legacy/AccessList/DynamicFee/SetCode).
2. `tx.Size() <= opts.MaxSize` (DOS protection; `ErrOversizedData`).
3. Fork gating: `!IsEIP1559 → only Legacy`; `!IsPrague → reject SetCodeTx`.
4. Contract creation: `vm.CheckMaxInitCodeSize` (EIP-3860).
5. Osaka: `tx.Gas() <= params.MaxTxGas` (EIP-7825).
6. `tx.Value() >= 0` and `BitLen() <= 256` (`ErrNegativeValue`, `ErrUint256Overflow`).
7. `tx.Gas() <= head.GasLimit` (`ErrGasLimit`).
8. `GasFeeCap.BitLen() <= 256`, `GasTipCap.BitLen() <= 256` (`ErrFeeCapVeryHigh`, `ErrTipVeryHigh`).
9. `GasFeeCap >= GasTipCap` (`ErrTipAboveFeeCap`).
10. Signature recovery via `types.Sender` (`ErrInvalidSender`).
11. EIP-2681 nonce overflow check (`ErrNonceMax`).
12. **Special transaction shortcut**: if `IsSpecialTransaction()`, only verify sender is authorized signer (`NotSigner` callback) and skip the rest.
13. `GasPrice > 0` (`ErrZeroGasPrice`).
14. `tx.Gas() >= IntrinsicGas(...)` (`ErrIntrinsicGas`) — `core/state_transition.go:63`.
15. Prague: `tx.Gas() >= FloorDataGas(tx.Data())` (EIP-7623).
16. `GasTipCap >= opts.MinTip` (`ErrTxGasPriceTooLow`).
17. SetCode: `len(SetCodeAuthorizations) > 0`.

### 4.2 Txpool stateful validation — `ValidateTransactionWithState` (`core/txpool/validation.go:197`)

Called via `LegacyPool.validateTx` (`legacypool.go:586`). Checks:
1. `State.GetNonce(from) <= tx.Nonce()` (`ErrNonceTooLow`).
2. `PendingNonce(from) + LimitThresholdNonceInQueue >= tx.Nonce()` (`ErrNonceTooHigh`).
3. Optional `FirstNonceGap` for pools that forbid gaps.
4. Balance sufficiency including `ExistingExpenditure` and replacement-cost bump (overdraft protection).
5. Slot limits via `UsedAndLeftSlots` (`ErrAccountLimitExceeded`).
6. Denylist (sender AND receiver) once `IsDenylist(number)` hardfork is active.
7. **TRC21 fee-capacity**: if `tx.To` is a TRC21 token with fee capacity, validate via `State.ValidateTRC21Tx` and use `tx.TxCost` (which uses `params.GetGasPrice`) instead of `tx.Cost`.
8. Min gas price: `tx.GasPrice() >= params.GetMinGasPrice(number, config)` (`ErrUnderMinGasPrice`) — skipped for special txs.
9. XDCX-specific: `ValidateXDCZApplyTransaction` (TRC21 min-fee slot) and `ValidateXDCXApplyTransaction` (balance slot, token decimals) — `core/token_validator.go`.

### 4.3 Consensus / block execution validation

**`BlockValidator.ValidateBody`** (`core/block_validator.go:58`):
- Osaka: `block.Size() <= params.MaxBlockSize` (EIP-7934).
- Uncle hash, transaction root, receipt root consistency.

**`StateProcessor.Process`** (`core/state_processor.go:70`) — per-block:
- Re-checks denylist per tx.
- Re-runs `ValidateXDCZApplyTransaction` / `ValidateXDCXApplyTransaction` on a copied statedb.
- Converts to `Message` via `TransactionToMessage` (computes effective gas price, applies TRC21 fee-capacity override, recovers sender).
- Calls `ApplyTransactionWithEVM`.

**`ApplyTransactionWithEVM`** (`core/state_processor.go:285`) — per-tx dispatch:
- `to == BlockSignersBinary && IsTIPSigning` → `ApplySignTransaction` (no EVM, custom nonce handling, GasUsed=0).
- `to == TradingStateAddrBinary || XDCXLendingAddressBinary || IsTradingTransaction || IsLendingFinalizedTradeTransaction` (with `IsTIPXDCXReceiver`) → `ApplyEmptyTransaction` (no EVM, GasUsed=0).
- Otherwise → `ApplyMessage` → `stateTransition.execute`.

**`stateTransition.preCheck`** (`core/state_transition.go:306`):
- Nonce correctness (`ErrNonceTooHigh/Low/Max`) unless `SkipNonceChecks`.
- Osaka: `GasLimit <= params.MaxTxGas` (`ErrGasLimitTooHigh`) unless `SkipTransactionChecks`.
- Sender must be EOA (no code) unless `SkipTransactionChecks` (EIP-7702 delegation-aware via `ParseDelegation`).
- EIP-1559 fee-cap checks (`ErrFeeCapVeryHigh/ErrTipVeryHigh/ErrTipAboveFeeCap/ErrFeeCapTooLow`), special txs skip the basefee-vs-feecap check.
- SetCode authorizations: `To != nil`, non-empty auth list.
- `buyGas`: balance check (XDC balance, or `BalanceTokenFee` for TRC21 fee), subtract gas pool.

**`stateTransition.execute`**:
- Deduct `IntrinsicGas` (incl. access-list and auth-list gas).
- Prague: ensure `msg.GasLimit >= FloorDataGas`.
- Value overflow / insufficient funds for transfer (`ErrInsufficientFundsForTransfer`).
- Contract-creation init-code size check.
- `state.Prepare(...)` for access lists / transient storage.
- Either `evm.Create` (contract creation) or `evm.Call` (with nonce increment, EIP-7702 authorization application via `applyAuthorization`/`validateAuthorization`, delegation warming).
- Gas refund cap, Prague floor-data-gas enforcement, `returnGas`.
- Coinbase/owner reward via `AddBalance` (TIPTRC21FeeBlock routes to statedb owner, else effective-tip formula).

**`validateAuthorization`** (EIP-7702): chainID match, nonce overflow, signature → authority recovery, account code/delegation checks.

### 4.4 XDCx / XDCxlending Batch Validation

`BlockValidator.ValidateTradingOrder` (`block_validator.go:115`) and `ValidateLendingOrder` (`block_validator.go:148`) — verify that the order/lending batches embedded in blocks match the deterministic output of the XDCx matching engine (re-runs `ApplyOrder` against the trading/lending state DBs and compares).

## 5. Auxiliary helpers

- `core/state_transition.go:63` `IntrinsicGas` (data, access list, auth list, contract-creation, homestead, EIP-3860).
- `core/state_transition.go:108` `FloorDataGas` (EIP-7623).
- `core/state_transition.go:161` `TransactionToMessage` — converts tx + signer + balanceFee/baseFee into a `Message`.
- `core/state_processor.go:470` `InitSignerInTransactions` — parallel pre-warming of sender cache.
- `core/types/transaction.go:542` `TxCost` — chain-config-aware cost (uses `params.GetGasPrice`).
- `core/types/transaction.go:548` `IsSpecialTx(to)`.
- `core/txpool/errors.go` — full set of txpool-sentinel errors.
- `core/token_validator.go` — XDCX/XDCZ application-tx validators plus `ValidateBalanceSlot`, `ValidateMinFeeSlot`, `ValidateTokenDecimal`.

## Key files (relative to repo root)

- `core/types/transaction.go` — `Transaction`, `TxData`, type constants, encode/decode, classifiers.
- `core/types/transaction_marshalling.go` — JSON marshal/unmarshal.
- `core/types/transaction_signing.go` — `Signer` chain, signing, sender recovery.
- `core/types/tx_legacy.go`, `tx_access_list.go`, `tx_dynamic_fee.go`, `tx_setcode.go` — per-type `TxData` impls.
- `core/types/order_transaction.go`, `order_signing.go` — XDCx order type + signer.
- `core/types/lending_transaction.go`, `lending_signing.go` — XDCx lending type + signer.
- `core/txpool/validation.go` — `ValidateTransaction`, `ValidateTransactionWithState`.
- `core/txpool/errors.go` — txpool error sentinels.
- `core/txpool/legacypool/legacypool.go` — pool wiring (`ValidateTxBasics`, `validateTx`).
- `core/state_transition.go` — `Message`, `stateTransition.preCheck/execute/buyGas`, `IntrinsicGas`, `FloorDataGas`, `TransactionToMessage`.
- `core/state_processor.go` — block-level `Process`, `ApplyTransactionWithEVM`, special-tx handlers (`ApplySignTransaction`, `ApplyEmptyTransaction`).
- `core/block_validator.go` — `ValidateBody`, `ValidateState`, `ValidateTradingOrder`, `ValidateLendingOrder`.
- `core/token_validator.go` — XDCX/XDCZ application-tx validation.
- `params/` — fork-gating helpers used everywhere (`IsEIP1559`, `IsPrague`, `IsOsaka`, `IsDenylist`, `IsTIPSigning`, `IsTIPXDCXReceiver`, `GetGasPrice`, `GetMinGasPrice`, `GetGasPriceForTRC21`, `GetGasFee`, `MaxTxGas`, `MaxBlockSize`).
