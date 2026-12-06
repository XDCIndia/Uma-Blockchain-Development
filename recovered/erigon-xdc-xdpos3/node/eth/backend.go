// Copyright 2014 The go-ethereum Authors
// (original work)
// Copyright 2024 The Erigon Authors
// (modifications)
// This file is part of Erigon.
//
// Erigon is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// Erigon is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with Erigon. If not, see <http://www.gnu.org/licenses/>.

// Package eth implements the Ethereum protocol.
package eth

import (
	"github.com/holiman/uint256"

	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/erigontech/erigon/cl/clparams"
	"github.com/erigontech/erigon/cl/persistence/format/snapshot_format/getters"
	executionclient "github.com/erigontech/erigon/cl/phase1/execution_client"
	"github.com/erigontech/erigon/cmd/caplin/caplin1"
	rpcdaemoncli "github.com/erigontech/erigon/cmd/rpcdaemon/cli"
	"github.com/erigontech/erigon/common"
	"github.com/erigontech/erigon/common/crypto"
	"github.com/erigontech/erigon/common/dbg"
	"github.com/erigontech/erigon/common/dir"
	"github.com/erigontech/erigon/common/disk"
	"github.com/erigontech/erigon/common/event"
	"github.com/erigontech/erigon/common/log/v3"
	"github.com/erigontech/erigon/consensus/xdpos"
	"github.com/erigontech/erigon/db/config3"
	"github.com/erigontech/erigon/db/datadir"
	"github.com/erigontech/erigon/db/downloader"
	"github.com/erigontech/erigon/db/downloader/downloadercfg"
	"github.com/erigontech/erigon/db/downloader/downloadergrpc"
	"github.com/erigontech/erigon/db/kv"
	"github.com/erigontech/erigon/db/kv/dbcfg"
	"github.com/erigontech/erigon/db/kv/kvcache"
	"github.com/erigontech/erigon/db/kv/kvcfg"
	"github.com/erigontech/erigon/db/kv/prune"
	"github.com/erigontech/erigon/db/kv/remotedbserver"
	"github.com/erigontech/erigon/db/kv/temporal"
	"github.com/erigontech/erigon/db/rawdb"
	"github.com/erigontech/erigon/db/rawdb/blockio"
	"github.com/erigontech/erigon/db/services"
	"github.com/erigontech/erigon/db/snapcfg"
	"github.com/erigontech/erigon/db/snapshotsync/freezeblocks"
	"github.com/erigontech/erigon/db/snaptype"
	"github.com/erigontech/erigon/db/state"
	"github.com/erigontech/erigon/db/state/statecfg"
	"github.com/erigontech/erigon/diagnostics/diaglib"
	"github.com/erigontech/erigon/diagnostics/mem"
	"github.com/erigontech/erigon/execution/builder"
	"github.com/erigontech/erigon/execution/builder/builderstages"
	"github.com/erigontech/erigon/execution/chain"
	chainspec "github.com/erigontech/erigon/execution/chain/spec"
	"github.com/erigontech/erigon/execution/engineapi"
	"github.com/erigontech/erigon/execution/engineapi/engine_block_downloader"
	"github.com/erigontech/erigon/execution/exec"
	"github.com/erigontech/erigon/execution/execmodule"
	"github.com/erigontech/erigon/execution/execmodule/chainreader"
	execp2p "github.com/erigontech/erigon/execution/p2p"
	"github.com/erigontech/erigon/execution/protocol/rules"
	"github.com/erigontech/erigon/execution/protocol/rules/ethash"
	"github.com/erigontech/erigon/execution/stagedsync"
	"github.com/erigontech/erigon/execution/stagedsync/headerdownload"
	"github.com/erigontech/erigon/execution/stagedsync/stageloop"
	"github.com/erigontech/erigon/execution/stagedsync/stages"
	"github.com/erigontech/erigon/execution/state/genesiswrite"
	"github.com/erigontech/erigon/execution/tracing/tracers"
	"github.com/erigontech/erigon/execution/types"
	"github.com/erigontech/erigon/execution/vm"
	"github.com/erigontech/erigon/node"
	"github.com/erigontech/erigon/node/direct"
	"github.com/erigontech/erigon/node/ethconfig"
	"github.com/erigontech/erigon/node/ethstats"
	"github.com/erigontech/erigon/node/gointerfaces/downloaderproto"
	"github.com/erigontech/erigon/node/gointerfaces/grpcutil"
	"github.com/erigontech/erigon/node/gointerfaces/remoteproto"
	"github.com/erigontech/erigon/node/gointerfaces/sentinelproto"
	"github.com/erigontech/erigon/node/gointerfaces/sentryproto"
	"github.com/erigontech/erigon/node/gointerfaces/txpoolproto"
	"github.com/erigontech/erigon/node/gointerfaces/typesproto"
	"github.com/erigontech/erigon/node/nodecfg"
	privateapi2 "github.com/erigontech/erigon/node/privateapi"
	"github.com/erigontech/erigon/node/rulesconfig"
	"github.com/erigontech/erigon/node/shards"
	"github.com/erigontech/erigon/p2p"
	"github.com/erigontech/erigon/p2p/enode"
	"github.com/erigontech/erigon/p2p/protocols/eth"
	"github.com/erigontech/erigon/p2p/sentry"
	"github.com/erigontech/erigon/p2p/sentry/libsentry"
	"github.com/erigontech/erigon/p2p/sentry/sentry_multi_client"
	"github.com/erigontech/erigon/polygon/bor"
	"github.com/erigontech/erigon/polygon/bor/borcfg"
	"github.com/erigontech/erigon/polygon/bridge"
	"github.com/erigontech/erigon/polygon/heimdall"
	"github.com/erigontech/erigon/polygon/heimdall/poshttp"
	polygonsync "github.com/erigontech/erigon/polygon/sync"
	"github.com/erigontech/erigon/rpc"
	"github.com/erigontech/erigon/rpc/contracts"
	"github.com/erigontech/erigon/rpc/jsonrpc"
	"github.com/erigontech/erigon/rpc/mcp"
	"github.com/erigontech/erigon/rpc/rpchelper"
	"github.com/erigontech/erigon/txnprovider"
	"github.com/erigontech/erigon/txnprovider/shutter"
	"github.com/erigontech/erigon/txnprovider/txpool"
	"github.com/erigontech/erigon/txnprovider/txpool/txpoolcfg"

	_ "github.com/erigontech/erigon/polygon/chain" // Register Polygon chains
)

// Config contains the configuration options of the ETH protocol.
//
// Deprecated: use ethconfig.Config instead.
type Config = ethconfig.Config

// Ethereum implements the Ethereum full node service.
type Ethereum struct {
	config *ethconfig.Config

	// DB interfaces
	chainDB    kv.TemporalRwDB
	privateAPI *grpc.Server

	engine rules.Engine

	etherbase common.Address

	networkID uint64

	lock         sync.RWMutex // Protects the variadic fields (e.g. gas price and etherbase)
	chainConfig  *chain.Config
	apiList      []rpc.API
	genesisBlock *types.Block
	genesisHash  common.Hash

	execModule *execmodule.ExecModule

	ethBackendRPC       *privateapi2.EthBackendServer
	ethRpcClient        rpchelper.ApiBackend
	engineBackendRPC    *engineapi.EngineServer
	miningRPC           *privateapi2.MiningServer
	miningRpcClient     txpoolproto.MiningClient
	stateDiffClient     *direct.StateDiffClientDirect
	rpcFilters          *rpchelper.Filters
	rpcDaemonStateCache kvcache.Cache
	mcpRPC              *mcp.ErigonMCPServer

	miningSealingQuit   chan struct{}
	pendingBlocks       chan *types.Block
	minedBlocks         chan *types.Block
	minedBlockObservers *event.Observers[*types.Block]

	// xdcV1Producer drives autonomous XDPoS V1 round-robin block production
	// when config.Builder.XDCV1Produce is set (refs #300 Phase A1). nil otherwise.
	xdcV1Producer *xdcV1Producer

	readAheader *exec.BlockReadAheader

	sentryCtx      context.Context
	sentryCancel   context.CancelFunc
	sentriesClient *sentry_multi_client.MultiClient
	sentryServers  []*sentry.GrpcServer

	statusDataProvider          *sentry.StatusDataProvider
	executionP2PMessageListener *execp2p.MessageListener
	executionP2PPeerTracker     *execp2p.PeerTracker
	executionP2PPublisher       *execp2p.Publisher

	stagedSync         *stagedsync.Sync
	pipelineStagedSync *stagedsync.Sync
	syncStages         []*stagedsync.Stage
	syncUnwindOrder    stagedsync.UnwindOrder
	syncPruneOrder     stagedsync.PruneOrder

	downloaderClient downloader.Client

	notifications *shards.Notifications

	unsubscribeEthstat func()

	waitForStageLoopStop chan struct{}

	txPool                    *txpool.TxPool
	txPoolGrpcServer          txpoolproto.TxpoolServer
	txPoolRpcClient           txpoolproto.TxpoolClient
	shutterPool               *shutter.Pool
	blockBuilderNotifyNewTxns chan struct{}
	downloader                *downloader.Downloader

	blockSnapshots *freezeblocks.RoSnapshots
	blockReader    services.FullBlockReader
	blockWriter    *blockio.BlockWriter
	kvRPC          *remotedbserver.KvServer
	logger         log.Logger

	sentinel sentinelproto.SentinelClient

	polygonSyncService *polygonsync.Service
	polygonBridge      *bridge.Service
	heimdallService    *heimdall.Service
	stopNode           func() error
	bgComponentsEg     errgroup.Group
}

func splitAddrIntoHostAndPort(addr string) (host string, port int, err error) {
	idx := strings.LastIndexByte(addr, ':')
	if idx < 0 {
		return "", 0, errors.New("invalid address format")
	}
	host = addr[:idx]
	port, err = strconv.Atoi(addr[idx+1:])
	return
}

func checkAndSetCommitmentHistoryFlag(tx kv.RwTx, logger log.Logger, dirs datadir.Dirs, cfg *ethconfig.Config) error {

	isCommitmentHistoryEnabled, ok, err := rawdb.ReadDBCommitmentHistoryEnabled(tx)
	if err != nil {
		return err
	}
	if !ok {
		if !cfg.KeepExecutionProofs {
			if err := rawdb.WriteDBCommitmentHistoryEnabled(tx, cfg.KeepExecutionProofs); err != nil {
				return err
			}
			return nil
		}
		// we need to make sure we do not run from an old version so check amount of keys in kv.AccountDomain
		c, err := tx.Count(kv.TblAccountVals)
		if err != nil {
			return fmt.Errorf("failed to count keys in kv.AccountDomain: %w", err)
		}
		if c > 0 {
			return fmt.Errorf("commitment history is not enabled in the database. restart erigon after deleting the chaindata folder: %s", dirs.Chaindata)
		}

		if err := rawdb.WriteDBCommitmentHistoryEnabled(tx, cfg.KeepExecutionProofs); err != nil {
			return err
		}
		return nil
	}
	if cfg.KeepExecutionProofs != isCommitmentHistoryEnabled {
		return fmt.Errorf(
			"flag '--prune.experimental.include-commitment-history' mismatch: db: %v; config: %v. please restart Erigon '--prune.experimental.include-commitment-history=%v' or delete the chaindata folder: %s",
			isCommitmentHistoryEnabled, cfg.KeepExecutionProofs, cfg.KeepExecutionProofs, dirs.Chaindata)
	}
	if err := rawdb.WriteDBCommitmentHistoryEnabled(tx, cfg.KeepExecutionProofs); err != nil {
		return err
	}
	return nil
}

const blockBufferSize = 128

// isDefaultProtocolVersion reports whether the configured p2p protocol set is
// still the nodecfg default ([eth/69, eth/68]). It is used to detect that the
// user did NOT explicitly pass --p2p.protocol, so XDC can additively advertise
// the legacy eth/63 capability for public-network peering (#260).
func isDefaultProtocolVersion(pv []uint) bool {
	def := nodecfg.DefaultConfig.P2P.ProtocolVersion
	if len(pv) != len(def) {
		return false
	}
	for i := range pv {
		if pv[i] != def[i] {
			return false
		}
	}
	return true
}

// New creates a new Ethereum object (including the
// initialisation of the common Ethereum object)
func New(ctx context.Context, stack *node.Node, config *ethconfig.Config, logger log.Logger, tracer *tracers.Tracer) (*Ethereum, error) {
	dirs := stack.Config().Dirs

	tmpdir := dirs.Tmp
	if err := RemoveContents(tmpdir); err != nil { // clean it on startup
		return nil, fmt.Errorf("clean tmp dir: %s, %w", tmpdir, err)
	}

	// Assemble the Ethereum object
	rawChainDB, err := node.OpenDatabase(ctx, stack.Config(), dbcfg.ChainDB, "", false, logger)
	if err != nil {
		return nil, err
	}
	latestBlockBuiltStore := builder.NewLatestBlockBuiltStore()

	if err := rawChainDB.Update(context.Background(), func(tx kv.RwTx) error {
		var notChanged bool

		inConfig := config.PersistReceiptsCacheV2
		notChanged, config.PersistReceiptsCacheV2, err = kvcfg.PersistReceipts.EnsureNotChanged(tx, inConfig)
		if err != nil {
			return err
		}
		if !notChanged {
			logger.Warn("--persist.receipt changed since the last run, enabling historical receipts cache. full resync will be required to use the new configuration. if you do not need this feature, ignore this warning.", "inDB", config.PersistReceiptsCacheV2, "inConfig", inConfig)
		}
		if config.PersistReceiptsCacheV2 {
			statecfg.EnableHistoricalRCache()
		}

		if err := checkAndSetCommitmentHistoryFlag(tx, logger, dirs, config); err != nil {
			return err
		}
		if err = stages.UpdateMetrics(tx); err != nil {
			return err
		}

		config.Prune, err = prune.EnsureNotChanged(tx, config.Prune)
		if err != nil {
			return err
		}

		return nil
	}); err != nil {
		return nil, err
	}

	ctx, ctxCancel := context.WithCancel(context.Background())

	// kv_remote architecture does blocks on stream.Send - means current architecture require unlimited amount of txs to provide good throughput
	backend := &Ethereum{
		sentryCtx:                 ctx,
		sentryCancel:              ctxCancel,
		config:                    config,
		networkID:                 config.NetworkID,
		etherbase:                 config.Builder.Etherbase,
		waitForStageLoopStop:      make(chan struct{}),
		blockBuilderNotifyNewTxns: make(chan struct{}, 1),
		miningSealingQuit:         make(chan struct{}),
		minedBlocks:               make(chan *types.Block, 1),
		minedBlockObservers:       event.NewObservers[*types.Block](),
		readAheader:               exec.NewBlockReadAheader(),
		logger:                    logger,
		stopNode: func() error {
			return stack.Close()
		},
	}

	var chainConfig *chain.Config
	var genesis *types.Block
	if err := rawChainDB.Update(context.Background(), func(tx kv.RwTx) error {

		genesisConfig, err := rawdb.ReadGenesis(tx)
		if err != nil {
			return err
		}

		if genesisConfig != nil {
			config.Genesis = genesisConfig
		}

		if tracer != nil && tracer.Hooks != nil && tracer.Hooks.OnBlockchainInit != nil {
			tracer.Hooks.OnBlockchainInit(config.Genesis.Config)
		}

		h, err := rawdb.ReadCanonicalHash(tx, 0)
		if err != nil {
			panic(err)
		}
		genesisSpec := config.Genesis
		if h != (common.Hash{}) { // fallback to db content
			genesisSpec = nil
		}
		var genesisErr error
		chainConfig, genesis, genesisErr = genesiswrite.WriteGenesisBlock(tx, genesisSpec, config.Snapshot.ChainName, config.OverrideOsakaTime, config.OverrideAmsterdamTime, config.KeepStoredChainConfig, dirs, logger)
		if _, ok := genesisErr.(*chain.ConfigCompatError); genesisErr != nil && !ok {
			return genesisErr
		}

		return nil
	}); err != nil {
		panic(err)
	}
	chainConfig.AllowAA = config.AllowAA
	backend.chainConfig = chainConfig
	backend.genesisBlock = genesis
	backend.genesisHash = genesis.Hash()

	setDefaultMinerGasLimit(config, chainConfig)
	setBorDefaultTxPoolPriceLimit(&config.TxPool, chainConfig, logger)

	logger.Info("Initialised chain configuration", "config", chainConfig, "genesis", genesis.Hash())
	if dbg.OnlyCreateDB {
		logger.Info("done")
		os.Exit(1)
	}

	segmentsBuildLimiter := semaphore.NewWeighted(int64(dbg.BuildSnapshotAllowance))

	// Check if we have an already initialized chain and fall back to
	// that if so. Otherwise we need to generate a new genesis spec.
	blockReader, blockWriter, allSnapshots, allBorSnapshots, bridgeStore, heimdallStore, temporalDb, err := SetUpBlockReader(ctx, rawChainDB, config.Dirs, config, chainConfig, stack.Config().Http.DBReadConcurrency, logger, segmentsBuildLimiter)
	if err != nil {
		return nil, err
	}
	backend.blockSnapshots, backend.blockReader, backend.blockWriter = allSnapshots, blockReader, blockWriter
	backend.chainDB = temporalDb

	// Can happen in some configurations
	if err := backend.setUpSnapDownloader(ctx, stack.Config(), config.Downloader); err != nil {
		return nil, err
	}

	kvRPC := remotedbserver.NewKvServer(ctx, backend.chainDB, allSnapshots, allBorSnapshots, temporalDb.Debug(), logger)
	backend.notifications = shards.NewNotifications(kvRPC)
	backend.kvRPC = kvRPC

	p2pConfig := stack.Config().P2P

	// FOCIL (EIP-7805) activation probe (Phase 3, Stage 6). Installed BEFORE
	// the protocol advertisement gate below so both advertisement and the
	// sentry's per-handshake capability negotiation consult the identical,
	// fail-closed activation logic (chain.Config.IsFOCIL at the current head).
	// Reading the head at probe time means a chain that activates FOCIL at a
	// later round advertises xdpos3/101 only once the head reaches the fork.
	// Fail-closed: any read error / missing head yields false → no xdpos3/101.
	sentry.SetFOCILActiveFunc(func() bool {
		if chainConfig == nil {
			return false
		}
		var active bool
		if err := backend.chainDB.View(ctx, func(tx kv.Tx) error {
			if head, err := blockReader.CurrentBlock(tx); err == nil && head != nil {
				active = chainConfig.IsFOCIL(head.NumberU64())
			}
			return nil
		}); err != nil {
			return false
		}
		return active
	})

	// #260: XDC public-network peering. Public Apothem/XDC nodes (XDPoSChain
	// v1.17.3 / v2.6.x) advertise the legacy eth/63 capability (and below).
	// Erigon's default capability set is [eth/69, eth/68], which has no overlap
	// with v2.6.x peers and only a thin overlap (eth/69) with v1.17.3 peers.
	// When the user did NOT explicitly override --p2p.protocol (i.e. it is still
	// the nodecfg default [eth/69, eth/68]), additively advertise eth/63 so we
	// can negotiate block sync with the public network.
	//
	// We deliberately OMIT eth/62 (v2.6.8 reuses message codes 0x08/0x09 for
	// OrderTx/LendingTx, which collide with our protocol message space) and
	// xdpos2/100 (XDC nodes serve GetBlockHeaders on eth/63-62, not xdpos2).
	if chainConfig.XDPoS != nil && isDefaultProtocolVersion(p2pConfig.ProtocolVersion) {
		if chainConfig.XDPoS.V2 != nil {
			// XDPoS V2 BFT transport (#300): advertise xdpos2/100 FIRST (highest
			// protocol, so it is the index-0 server that dials the configured XDC
			// static/boot peers and where the negotiated connection lands). xdpos2
			// carries BOTH the legacy eth/65-shape block-sync messages (see
			// XDCToProto[XDPOS2]) AND the V2 Vote/Timeout/SyncInfo codes
			// (0xe0/0xe1/0xe2, within its maxMessageCode 227). eth/69/68/63 remain
			// for public-network block sync. Without xdpos2 negotiated, the engine
			// emits Votes but BroadcastVote finds no xdpos2 peers
			// (InitXDCBFTBroadcast only sends to protocol==XDPOS2), so no QC ever
			// forms and currentRound cannot advance — the V2 mint stalls. Mirrors
			// geth-XDC's dedicated eth/bft consensus protocol.
			//
			// FOCIL (EIP-7805, Stage 6): xdpos3/101 is advertised ONLY when the
			// FOCIL fork is active at the current head (fail-closed probe
			// installed above). The mere presence of a V2 config or a
			// FOCILRound field is NOT proof of activation. This keeps
			// advertisement consistent with the sentry handshake negotiation,
			// which grants CapabilityFOCIL only when the same probe is true.
			// Pre-fork and non-FOCIL peers are unaffected: they negotiate
			// xdpos2/100 or the legacy eth versions as before.
			focilActive := sentry.LocalFOCILActive()
			p2pConfig.ProtocolVersion = []uint{direct.XDPOS3, direct.XDPOS2, direct.ETH69, direct.ETH68, direct.ETH63}
			if !focilActive {
				// Fail closed / pre-fork: drop xdpos3/101 from the advertised set.
				p2pConfig.ProtocolVersion = []uint{direct.XDPOS2, direct.ETH69, direct.ETH68, direct.ETH63}
			}
			logger.Info("[p2p] XDC chain detected: advertising capabilities (#260/#300)",
				"protocols", p2pConfig.ProtocolVersion, "focilActive", focilActive)
		} else {
			p2pConfig.ProtocolVersion = []uint{direct.ETH69, direct.ETH68, direct.ETH63}
		}
	}

	var sentries []sentryproto.SentryClient
	if len(p2pConfig.SentryAddr) > 0 {
		for _, addr := range p2pConfig.SentryAddr {
			sentryClient, err := sentry_multi_client.GrpcClient(backend.sentryCtx, addr)
			if err != nil {
				return nil, err
			}
			sentries = append(sentries, sentryClient)
		}
	} else {
		var readNodeInfo = func() *eth.NodeInfo {
			var res *eth.NodeInfo
			_ = backend.chainDB.View(context.Background(), func(tx kv.Tx) error {
				res = eth.ReadNodeInfo(tx, backend.chainConfig, backend.genesisHash, backend.networkID)
				return nil
			})

			return res
		}

		p2pConfig.DiscoveryDNS = backend.config.EthDiscoveryURLs

		// Resolve chain-specific bootnodes and DNS for sentry servers
		var chainBootnodes []string
		var chainDNSNetwork string
		if spec, err := chainspec.ChainSpecByName(config.Snapshot.ChainName); err == nil {
			chainBootnodes = spec.Bootnodes
			chainDNSNetwork = spec.DNSNetwork
		}

		listenHost, listenPort, err := splitAddrIntoHostAndPort(p2pConfig.ListenAddr)
		if err != nil {
			return nil, err
		}

		// For XDC chains we advertise [eth/69, eth/68, eth/63] (highest-first) from a
		// SINGLE node identity across three in-process per-protocol p2p servers, each
		// with its OWN independent dial scheduler (p2p/dial.go) and 35s dialHistory
		// (dialHistoryExpiration = inboundThrottleTime(30s)+5s). Public XDPoSChain
		// v1.17.3 peers advertise eth/69 down to the legacy eth/62/63 — capability
		// negotiation picks the HIGHEST common version, so the working connection
		// lands on our eth/69 server (live evidence: the only populated bucket is
		// "[p2p] GoodPeers eth69=1"; eth/68 and eth/63 never carry a peer).
		//
		// If all three servers dial the same static/boot XDC peer, the XDC peer dedups
		// by node ID (errAlreadyConnected) and tears down the prior connection. Each
		// server's dialHistory expires independently at 35s, so a lower-protocol
		// server re-dials the same node and churns the working eth/69 connection
		// roughly every ~35s (live: peer ee1e11e3 re-handshakes at a 35.0s cadence),
		// tearing down in-flight header requests and stalling the Headers stage (#260).
		//
		// Fix: only the FIRST (highest-protocol) server — index 0, the eth/69 server
		// where the public peer actually negotiates and lands — dials the configured
		// XDC static/trusted/boot peers. The lower-protocol servers keep their own
		// discovery iterators for any standard-eth peers but MUST NOT re-dial the same
		// XDC node from the shared identity. Scoping to index 0 (not a hardcoded
		// protocol) tracks "highest advertised capability" — the negotiated version —
		// regardless of the exact protocol set. NOTE: the previous attempt (commit
		// 3738c21102) scoped to eth/63 instead and stripped eth/69/68; that removed the
		// lists from the very server the peer lands on, dropping all dialing to 0 peers.
		isXDCChain := chainConfig.XDPoS != nil
		var pi int // points to next port to be picked from refCfg.AllowedPorts
		for serverIdx, protocol := range p2pConfig.ProtocolVersion {
			cfg := p2pConfig
			cfg.NodeDatabase = filepath.Join(stack.Config().Dirs.Nodes, eth.ProtocolToString[protocol])

			// Scope the configured XDC peer lists (static/trusted/boot) and the
			// chain-spec bootnodes to the FIRST (highest-protocol) server only. The
			// lower-protocol servers must NOT dial XDC peers from the shared node
			// identity, or they churn the working highest-protocol connection.
			serverBootnodes := chainBootnodes
			if isXDCChain && serverIdx != 0 {
				cfg.StaticNodes = nil
				cfg.TrustedNodes = nil
				cfg.BootstrapNodes = nil
				cfg.BootstrapNodesV5 = nil
				serverBootnodes = nil
				// DISABLE DISCOVERY + DISCOVERY-DRIVEN DIALING on the lower-protocol
				// servers for XDC chains (#360 outbound-block propagation fix).
				//
				// Root cause of erigon's sealed in-turn (diff-4) V1 blocks never
				// reaching the oldxdc validators (live: 0 hits for erigon's block
				// hashes in every validator/observer log; its in-turn slot stalls ~10s
				// then is covered out-of-turn): the index-0 xdpos2/100 server — the ONLY
				// one whose goodPeers BroadcastNewBlock / BroadcastVote target, and the
				// only protocol the oldxdc mesh actually block-gossips on — churns, so
				// its goodPeers is empty at the instant a block is minted and
				// SendMessageToRandomPeers sends to 0 peers.
				//
				// The churn is driven by the OTHER three per-version p2p servers (eth/69,
				// eth/68, eth/63). Each is a separate p2p.Server with its own discv4 and
				// dial scheduler. Even with static/boot lists nulled (above), their discv4
				// tables still fill from UDP traffic with the same oldxdc validators and
				// they dial them hundreds of times (live: eth/63 dial tried=355), landing
				// redundant connections that trip the validators' peer-count limits
				// ("too many peers", "closed by remote") and collide with / tear down the
				// xdpos2/100 link. On a pure-XDC mesh those lower servers add NOTHING: the
				// validators negotiate eth/100 (their highest common cap), so all real
				// block-sync + consensus rides the index-0 xdpos2/100 server. Silencing
				// the lower servers' discovery leaves the xdpos2/100 link stable and its
				// goodPeers populated for outbound block/BFT broadcast.
				//
				// NoDial is intentionally NOT set: the net5050 eth/69 modern-geth relay
				// (configured just below, protocol==ETH69) still needs to dial its ONE
				// StaticNode, and static dialing is independent of discovery. Scoped to
				// serverIdx != 0 so the index-0 xdpos2/100 server keeps full discovery
				// and dialing to find/hold the validators.
				cfg.NoDiscovery = true
				cfg.DiscoveryV4 = false
				cfg.DiscoveryV5 = false
			}

			// Self-healing eth/69 block-sync relay (net5050): if --xdc.eth69-relay
			// is set, dial that ONE modern-geth relay as a StaticNode from the
			// eth/69 server ONLY. This runs AFTER the index!=0 nulling above so the
			// assignment is not wiped, and is scoped to protocol==ETH69 so neither
			// the index-0 xdpos2/100 BFT server (which keeps its full XDC peer
			// lists) nor any other version server dials the relay. erigon's eth/69
			// server advertises only eth/69, so the negotiated link is eth/69 and
			// erigon's proven standard skeleton follow-loop drives it. Default
			// (relay nil) leaves dial behavior exactly as before — zero-code path.
			if isXDCChain && protocol == direct.ETH69 && p2pConfig.XDCEth69RelayNode != nil {
				cfg.StaticNodes = []*enode.Node{p2pConfig.XDCEth69RelayNode}
				// Also mark the relay TRUSTED so the eth/69 server never drops the
				// link under peer-count limits or "useless peer" pruning: this is the
				// node's sole block-download source and the link was observed to flap
				// on a multi-minute cadence when only static (re-dialed but droppable).
				// Trusted = persistently dialed AND exempt from disconnect-on-limits,
				// mirroring admin.addTrustedPeer on the modern-geth side. Scoped to the
				// eth/69 relay server only; the index-0 BFT server is untouched.
				cfg.TrustedNodes = []*enode.Node{p2pConfig.XDCEth69RelayNode}
				// Enforce a minimum reconnect backoff for the relay static peer equal
				// to dialHistoryExpiration (35 s = inboundThrottleTime+5s).  Without
				// this, after the relay peer has been connected long enough for its
				// dialHistory entry to expire, an abrupt disconnect causes an immediate
				// re-dial that triggers modern-geth's inbound-throttle (30 s window),
				// which in turn causes a rapid connect-reject loop: erigon dials,
				// modern-geth rejects ("too many attempts"), erigon's setupFunc returns
				// an error, and the scheduler re-queues with no delay — observed as
				// 23 689 "Rejected inbound connection" entries in ~50 s (~474/s) in
				// modern-geth logs.  The backoff is scoped to this server only; the
				// index-0 xdpos2/100 BFT server (legacy validators) is unaffected and
				// reconnects promptly.  35 s matches modern-geth's inboundThrottleTime
				// (30 s) plus a 5 s margin, mirroring p2p.dialHistoryExpiration.
				cfg.StaticPeerReconnectBackoff = 35 * time.Second
				// Give the eth/69 relay server a DISTINCT, DETERMINISTIC node identity
				// derived from the base key. Root cause of the ~35s churn: every
				// per-version p2p server is a shallow VALUE copy of p2pConfig, and
				// p2p.Config.PrivateKey is a *ecdsa.PrivateKey POINTER, so all servers
				// share ONE node ID advertised on 4 ports. modern-geth periodically
				// re-resolves that shared ID via the DHT, gets back the index-0
				// (XDPOS2/100 @ :30556) endpoint, migrates its single per-ID peer slot
				// off the working eth/69 link (:30557), and tears it down. A derived
				// key gives this server a stable, distinct ID across restarts (a fresh
				// GenerateKey() would break modern-geth's static-peer pin). This is the
				// ONLY server whose key is altered; the index-0 XDPOS2/100 BFT server
				// (legacy mesh) keeps the shared base key, ID, ENR and discovery.
				if relayKey, kerr := crypto.ToECDSA(crypto.Keccak256(crypto.FromECDSA(p2pConfig.PrivateKey), []byte("xdc-eth69-relay"))); kerr == nil {
					cfg.PrivateKey = relayKey
				} else {
					logger.Warn("[p2p] could not derive eth/69 relay identity; falling back to shared node key (link may churn)", "err", kerr)
				}
				logger.Info("[p2p] eth/69 relay configured (net5050): dialing modern-geth relay over eth/69 only",
					"relay", p2pConfig.XDCEth69RelayNode.URLv4())
			}

			// pick port from allowed list
			var picked bool
			for ; pi < len(cfg.AllowedPorts); pi++ {
				pc := int(cfg.AllowedPorts[pi])
				if pc == 0 {
					// For ephemeral ports probing to see if the port is taken does not
					// make sense.
					picked = true
					break
				}
				if !checkPortIsFree(fmt.Sprintf("%s:%d", listenHost, pc)) {
					logger.Warn("bind protocol to port has failed: port is busy", "protocols", fmt.Sprintf("eth/%d", cfg.ProtocolVersion), "port", pc)
					continue
				}
				if listenPort != pc {
					listenPort = pc
				}
				pi++
				picked = true
				break
			}
			if !picked {
				return nil, fmt.Errorf("run out of allowed ports for p2p eth protocols %v. Extend allowed port list via --p2p.allowed-ports", cfg.AllowedPorts)
			}

			cfg.ListenAddr = fmt.Sprintf("%s:%d", listenHost, listenPort)

			// TODO: Auto-enable WIT protocol for Bor chains if not explicitly set
			server := sentry.NewGrpcServer(backend.sentryCtx, nil, readNodeInfo, &cfg, []uint{protocol}, logger, serverBootnodes, chainDNSNetwork)
			backend.sentryServers = append(backend.sentryServers, server)
			// XDC V2 BFT (refs #300, #153): wire the broadcast fn so the engine can
			// send Vote/Timeout/SyncInfo to xdpos2/100 peers. ONLY the xdpos2/100
			// server may do this: InitXDCBFTBroadcast calls InitBFTHandler which
			// REPLACES the package-global eth.GlobalBFTHandler with a handler whose
			// broadcastFn closes over THIS server's peers. If every server called it,
			// the last one (eth/63, with no xdpos2 peers) would win and BroadcastVote
			// would find no peers — votes would never leave the node and no QC could
			// form. Binding it to the xdpos2 server guarantees BroadcastVote iterates
			// the server that actually holds the xdpos2/100 BFT peers. Inbound routing
			// to GlobalBFTHandler happens in every server's message loop regardless.
			if chainConfig.XDPoS != nil && (protocol == direct.XDPOS2 || protocol == direct.XDPOS3) {
				server.InitXDCBFTBroadcast()
			}
			var sideProtocols []sentryproto.Protocol
			if stack.Config().P2P.EnableWitProtocol {
				sideProtocols = append(sideProtocols, sentryproto.Protocol_WIT0)
			}
			sentryClient, err := direct.NewSentryClientDirect(protocol, server, sideProtocols)
			if err != nil {
				return nil, fmt.Errorf("failed to create sentry client: %w", err)
			}
			sentries = append(sentries, sentryClient)
		}

		go func() {
			logEvery := time.NewTicker(90 * time.Second)
			defer logEvery.Stop()

			var logItems []any

			for {
				select {
				case <-backend.sentryCtx.Done():
					return
				case <-logEvery.C:
					logItems = logItems[:0]
					peerCountMap := map[uint]int{}
					for _, srv := range backend.sentryServers {
						counts := srv.SimplePeerCount()
						for protocol, count := range counts {
							peerCountMap[protocol] += count
						}
					}
					if len(peerCountMap) == 0 {
						logger.Warn("[p2p] No GoodPeers")
					} else {
						for protocol, count := range peerCountMap {
							logItems = append(logItems, eth.ProtocolToString[protocol], strconv.Itoa(count))
						}
						logger.Info("[p2p] GoodPeers", logItems...)
					}
				}
			}
		}()
	}

	// setup periodic logging and prometheus updates
	go mem.LogMemStats(ctx, logger)
	go disk.UpdateDiskStats(ctx, logger)
	go kv.CollectTableSizesPeriodically(ctx, backend.chainDB, dbcfg.ChainDB, logger)

	var currentBlock *types.Block
	if err := backend.chainDB.View(context.Background(), func(tx kv.Tx) error {
		currentBlock, err = blockReader.CurrentBlock(tx)
		return err
	}); err != nil {
		panic(err)
	}

	currentBlockNumber := uint64(0)
	if currentBlock != nil {
		currentBlockNumber = currentBlock.NumberU64()
	}

	logger.Info("Initialising Ethereum protocol", "network", config.NetworkID)
	var rulesConfig any

	if chainConfig.Aura != nil {
		rulesConfig = &config.Aura
	} else if chainConfig.Bor != nil {
		rulesConfig = chainConfig.Bor
	} else if chainConfig.XDPoS != nil {
		rulesConfig = chainConfig.XDPoS
	} else {
		rulesConfig = &config.Ethash
	}

	var heimdallClient heimdall.Client
	var bridgeClient bridge.Client
	var polygonBridge *bridge.Service
	var heimdallService *heimdall.Service
	var bridgeRPC *bridge.BackendServer
	var heimdallRPC *heimdall.BackendServer

	if chainConfig.Bor != nil {
		if !config.WithoutHeimdall {
			heimdallClient = heimdall.NewHttpClient(config.HeimdallURL, logger, poshttp.WithApiVersioner(ctx))
			bridgeClient = bridge.NewHttpClient(config.HeimdallURL, logger, poshttp.WithApiVersioner(ctx))
		} else {
			heimdallClient = heimdall.NewIdleClient(config.Builder)
			bridgeClient = bridge.NewIdleClient()
		}
		borConfig := rulesConfig.(*borcfg.BorConfig)

		polygonBridge = bridge.NewService(bridge.ServiceConfig{
			Store:        bridgeStore,
			Logger:       logger,
			BorConfig:    borConfig,
			EventFetcher: bridgeClient,
		})

		if err := heimdallStore.Milestones().Prepare(ctx); err != nil {
			return nil, err
		}

		_, err := heimdallStore.Milestones().DeleteFromBlockNum(ctx, 0)
		if err != nil {
			return nil, err
		}

		heimdallService = heimdall.NewService(heimdall.ServiceConfig{
			Store:       heimdallStore,
			ChainConfig: chainConfig,
			BorConfig:   borConfig,
			Client:      heimdallClient,
			Logger:      logger,
		})

		bridgeRPC = bridge.NewBackendServer(ctx, polygonBridge)
		heimdallRPC = heimdall.NewBackendServer(ctx, heimdallService)

		backend.polygonBridge = polygonBridge
		backend.heimdallService = heimdallService
	}

	backend.engine = rulesconfig.CreateRulesEngine(ctx, stack.Config(), chainConfig, rulesConfig, false /* noVerify */, config.WithoutHeimdall, blockReader, false /* readonly */, logger, polygonBridge, heimdallService)

	// XDC V2 BFT (refs #300, #153): connect the consensus engine to the global
	// BFT handler so inbound Vote/Timeout/SyncInfo p2p messages reach the V2
	// engine (advancing currentRound, which gates V2 block production), and give
	// the engine a DB-backed chain reader for BFT verification. Without this the
	// V2 round never advances from peer QCs and a node cannot mint V2 blocks.
	if chainConfig.XDPoS != nil {
		if xdcEngine, ok := backend.engine.(*xdpos.XDPoS); ok {
			if eth.GlobalBFTHandler != nil {
				eth.GlobalBFTHandler.SetEngine(xdcEngine)
				// QC-driven block sync (#131): on net5050 the xdpos2/100 peers send no
				// block gossip, only BFT votes — so a follower never downloads the
				// blocks the votes name and freezes at the tip. Feed each vote's
				// proposed block (hash+number) to the sentry client, which refreshes
				// the peer's recorded height and drives a header download toward it.
				// The closure dereferences backend.sentriesClient/sentryCtx at call
				// time (a vote arrives after Start(), well after sentriesClient is
				// assigned), so wiring here in New — before that assignment — is safe.
				eth.GlobalBFTHandler.SetSyncFn(func(peerID string, hash common.Hash, number uint64) {
					if backend.sentriesClient != nil {
						backend.sentriesClient.OnBFTBlockSeen(backend.sentryCtx, peerID, hash, number)
					}
				})
				// OUTBOUND wiring (#300): give the V2 engine a transport hook so the
				// Vote/Timeout/SyncInfo it produces are broadcast to xdpos2/100 peers.
				// Without this the producer never emits its own Votes, no QC forms
				// from peer votes, and currentRound cannot advance → V2 mint stalls.
				if fn := xdpos.NewBFTBroadcastFn(eth.GlobalBFTHandler); fn != nil {
					xdcEngine.SetBFTBroadcastFn(fn)
				}
			}
			xdpos.SetBFTChain(xdpos.NewBFTChainReader(chainConfig, backend.chainDB, blockReader))
			logger.Info("xdpos: V2 BFT handler wired to engine — inbound+outbound (#300/#153)")
			// NOTE: the FOCIL activation probe (sentry.SetFOCILActiveFunc) is
			// installed earlier in New — before the protocol advertisement gate —
			// so the head-reading probe must NOT be overwritten here. The engine's
			// IsFOCILActive delegates to the same chain.Config.IsFOCIL, so
			// advertisement and handshake negotiation stay consistent.
			// The post-canonization self-vote hook is wired below, after
			// backend.execModule is constructed.
		}
	}

	// ForkValidator is created inside NewExecModule (via the PipelineExecutor)
	// below — the engine_helpers-based in-memory execution closure was replaced
	// by upstream v3.5.0's PipelineExecutor + NewInMemoryExecution wiring.

	statusDataProvider := sentry.NewStatusDataProvider(
		backend.chainDB,
		chainConfig,
		genesis,
		backend.config.NetworkID,
		logger,
		blockReader,
	)
	backend.statusDataProvider = statusDataProvider

	executionSentryClient := sentryMux(sentries)
	executionPeerPenalizer := execp2p.NewPeerPenalizer(executionSentryClient)
	executionMessageListener := execp2p.NewMessageListener(logger, executionSentryClient, statusDataProvider.GetStatusData, executionPeerPenalizer)
	executionPeerTracker := execp2p.NewPeerTracker(logger, executionMessageListener)
	executionMessageSender := execp2p.NewMessageSender(executionSentryClient)
	executionPublisher := execp2p.NewPublisher(logger, executionMessageSender, executionPeerTracker)

	backend.executionP2PMessageListener = executionMessageListener
	backend.executionP2PPeerTracker = executionPeerTracker
	backend.executionP2PPublisher = executionPublisher

	var executionFetcher execp2p.Fetcher
	executionFetcher = execp2p.NewFetcher(logger, executionMessageListener, executionMessageSender)
	executionFetcher = execp2p.NewPenalizingFetcher(logger, executionFetcher, executionPeerPenalizer)
	executionFetcher = execp2p.NewTrackingFetcher(executionFetcher, executionPeerTracker)
	bbd := execp2p.NewBackwardBlockDownloader(logger, executionFetcher, executionPeerPenalizer, executionPeerTracker, tmpdir)

	// limit "new block" broadcasts to at most 10 random peers at time
	maxBlockBroadcastPeers := func(header *types.Header) uint { return 10 }

	// unlimited "new block" broadcasts to all peers for blocks announced by Bor validators
	if borEngine, ok := backend.engine.(*bor.Bor); ok {
		defaultValue := maxBlockBroadcastPeers(nil)
		maxBlockBroadcastPeers = func(header *types.Header) uint {
			isValidator, err := borEngine.IsValidator(header)
			if err != nil {
				logger.Warn("maxBlockBroadcastPeers: borEngine.IsValidator has failed", "err", err)
				return defaultValue
			}
			if isValidator {
				// 0 means send to all
				return 0
			}
			return defaultValue
		}
	}

	// Erigon disables the sentry-driven block download by default because PoS chains
	// download blocks via the consensus layer (engine API). XDPoS (XDC) has no CL, so
	// it must use the staged sentry header/body download — otherwise blockHeaders()
	// drops every response and the Headers stage spins at resp=0. Enable it for XDPoS.
	sentryMcDisableBlockDownload := chainConfig.XDPoS == nil
	backend.sentriesClient, err = sentry_multi_client.NewMultiClient(
		stack.Config().Dirs,
		backend.chainDB,
		chainConfig,
		backend.engine,
		sentries,
		config.Sync,
		blockReader,
		blockBufferSize,
		statusDataProvider,
		stack.Config().SentryLogPeerInfo,
		maxBlockBroadcastPeers,
		sentryMcDisableBlockDownload,
		stack.Config().P2P.EnableWitProtocol,
		logger,
	)
	if err != nil {
		return nil, err
	}

	var ethashApi *ethash.API
	if casted, ok := backend.engine.(*ethash.Ethash); ok {
		ethashApi = casted.APIs(nil)[1].Service.(*ethash.API)
	}

	backend.miningRPC = privateapi2.NewMiningServer(ctx, backend, ethashApi, logger)
	backend.ethBackendRPC = privateapi2.NewEthBackendServer(
		ctx,
		backend,
		backend.chainDB,
		backend.notifications,
		blockReader,
		bridgeStore,
		logger,
		latestBlockBuiltStore,
		chainConfig,
	)

	backend.stateDiffClient = direct.NewStateDiffClientDirect(kvRPC)
	var txnProvider txnprovider.TxnProvider
	var blobGetter txpool.BlobGetter
	if config.TxPool.Disable {
		backend.txPoolGrpcServer = &txpool.GrpcDisabled{}
	} else {
		sentries := backend.sentriesClient.Sentries()
		blockBuilderNotifyNewTxns := func() {
			select {
			case backend.blockBuilderNotifyNewTxns <- struct{}{}:
			default:
			}
		}
		backend.txPool, backend.txPoolGrpcServer, err = txpool.Assemble(
			ctx,
			config.TxPool,
			backend.chainDB,
			kvcache.NewSimple(),
			sentries,
			backend.stateDiffClient,
			blockBuilderNotifyNewTxns,
			logger,
			direct.NewEthBackendClientDirect(backend.ethBackendRPC),
		)
		if err != nil {
			return nil, err
		}

		txnProvider = backend.txPool
		blobGetter = backend.txPool
	}

	execmoduleCache := &execmodule.Cache{}
	execmoduleCache.SetPublishedSD(backend.notifications.Events.LatestSD)
	httpRpcCfg := stack.Config().Http
	httpRpcCfg.StateCache.LocalCache = execmoduleCache
	ethRpcClient, txPoolRpcClient, miningRpcClient, rpcDaemonStateCache, rpcFilters := rpcdaemoncli.EmbeddedServices(
		ctx,
		backend.chainDB,
		httpRpcCfg.StateCache,
		httpRpcCfg.RpcFiltersConfig,
		blockReader,
		backend.ethBackendRPC,
		backend.txPoolGrpcServer,
		backend.miningRPC,
		backend.stateDiffClient,
		logger,
		backend.notifications.Events,
	)
	backend.ethRpcClient = ethRpcClient
	backend.txPoolRpcClient = txPoolRpcClient
	backend.miningRpcClient = miningRpcClient
	backend.rpcDaemonStateCache = rpcDaemonStateCache
	backend.rpcFilters = rpcFilters

	baseApi := jsonrpc.NewBaseApi(
		backend.rpcFilters,
		backend.rpcDaemonStateCache,
		blockReader,
		httpRpcCfg.WithDatadir,
		httpRpcCfg.EvmCallTimeout,
		backend.engine,
		httpRpcCfg.Dirs,
		backend.polygonBridge,
		httpRpcCfg.BlockRangeLimit,
		httpRpcCfg.GetLogsMaxResults,
	)
	ethApiConfig := &jsonrpc.EthApiConfig{
		GasCap:                      httpRpcCfg.Gascap,
		FeeCap:                      httpRpcCfg.Feecap,
		ReturnDataLimit:             httpRpcCfg.ReturnDataLimit,
		AllowUnprotectedTxs:         httpRpcCfg.AllowUnprotectedTxs,
		MaxGetProofRewindBlockCount: httpRpcCfg.MaxGetProofRewindBlockCount,
		SubscribeLogsChannelSize:    httpRpcCfg.WebsocketSubscribeLogsChannelSize,
		RpcTxSyncDefaultTimeout:     httpRpcCfg.RpcTxSyncDefaultTimeout,
		RpcTxSyncMaxTimeout:         httpRpcCfg.RpcTxSyncMaxTimeout,
	}
	ethApi := jsonrpc.NewEthAPI(
		baseApi,
		backend.chainDB,
		backend.ethRpcClient,
		backend.txPoolRpcClient,
		backend.miningRpcClient,
		ethApiConfig,
		logger,
	)

	erigonApi := jsonrpc.NewErigonAPI(baseApi, backend.chainDB, backend.ethRpcClient)

	otsApi := jsonrpc.NewOtterscanAPI(baseApi, backend.chainDB, stack.Config().Http.OtsMaxPageSize)

	mcpServer := mcp.NewErigonMCPServer(ethApi, erigonApi, otsApi, config.Dirs.Log)

	if config.MCPAddress != "" {
		go func() {
			logger.Info("serve MCP on", "addr", config.MCPAddress)
			mcpErr := mcpServer.ServeSSE(config.MCPAddress)
			if mcpErr != nil {
				logger.Error("mcpServer.ServeSSE", "err", err)
				return
			}
		}()
	}

	if config.Shutter.Enabled {
		if config.TxPool.Disable {
			panic("can't enable shutter pool when devp2p txpool is disabled")
		}
		contractBackend := contracts.NewDirectBackend(ethApi)
		baseTxnProvider := backend.txPool
		currentBlockNumReader := func(ctx context.Context) (*uint64, error) {
			tx, err := backend.chainDB.BeginRo(ctx)
			if err != nil {
				return nil, err
			}

			defer tx.Rollback()
			return chain.CurrentBlockNumber(tx)
		}
		backend.shutterPool = shutter.NewPool(
			logger,
			config.Shutter,
			backend.chainConfig,
			baseTxnProvider,
			contractBackend,
			backend.stateDiffClient,
			currentBlockNumReader,
		)
		txnProvider = backend.shutterPool
	}

	miner := builderstages.NewBuilderState(&config.Builder)
	backend.pendingBlocks = miner.PendingResultCh
	// proof-of-stake mining
	assembleBlockPOS := func(param *builder.Parameters, interrupt *atomic.Bool) (*types.BlockWithReceipts, error) {
		builderStatePos := builderstages.NewBuilderState(&config.Builder)
		builderStatePos.BuilderConfig.Etherbase = param.SuggestedFeeRecipient
		// Honor a caller-supplied transaction source (mirrors builder.go buildBlock).
		// The XDC producer sets this to an empty provider so its blocks carry no
		// mempool txns — in particular no 0x89 BlockSigners sign txns, whose gas the
		// legacy oldxdc producer and erigon's builder account differently (round-24
		// #62). Empty XDC blocks are consensus-valid and are what erigon minted
		// canonically for V1 blocks 1..57 before its pool accumulated peers' sign txns.
		builderTxnProvider := txnProvider
		if param.CustomTxnProvider != nil {
			builderTxnProvider = param.CustomTxnProvider
		}
		proposingSync := stagedsync.New(
			config.Sync,
			builderstages.BuilderStages(
				backend.sentryCtx,
				builderstages.StageBuilderCreateBlockCfg(builderStatePos, backend.chainConfig, backend.engine, param, backend.blockReader),
				stagedsync.StageExecuteBlocksCfg(
					backend.chainDB,
					config.Prune,
					config.BatchSize,
					chainConfig,
					backend.engine,
					&vm.Config{},
					backend.notifications,
					config.StateStream,
					false, /*badBlockHalt*/
					dirs,
					blockReader,
					config.Genesis,
					config.Sync,
					config.ExperimentalBAL,
					backend.readAheader,
				),
				stagedsync.StageSendersCfg(chainConfig, config.Sync, false /* badBlockHalt */, dirs.Tmp, config.Prune, blockReader, backend.readAheader),
				builderstages.StageBuilderExecCfg(builderStatePos, backend.notifications.Events, backend.chainConfig, backend.engine, &vm.Config{}, tmpdir, interrupt, param.PayloadId, builderTxnProvider, blockReader),
				builderstages.StageBuilderFinishCfg(backend.chainConfig, backend.engine, builderStatePos, backend.miningSealingQuit, backend.blockReader, latestBlockBuiltStore),
			),
			builderstages.BuilderUnwindOrder,
			builderstages.BuilderPruneOrder,
			logger,
			stages.ModeBlockProduction,
		)
		// We start the mining step
		if err := stageloop.MiningStep(ctx, backend.chainDB, proposingSync, tmpdir, logger); err != nil {
			return nil, err
		}
		block := <-builderStatePos.BuilderResultCh
		return block, nil
	}

	blockRetire := freezeblocks.NewBlockRetire(1, dirs, blockReader, blockWriter, backend.chainDB, heimdallStore, bridgeStore, backend.chainConfig, config, backend.notifications.Events, segmentsBuildLimiter, logger)
	var creds credentials.TransportCredentials
	if stack.Config().PrivateApiAddr != "" {
		if stack.Config().TLSConnection {
			creds, err = grpcutil.TLS(stack.Config().TLSCACert, stack.Config().TLSCertFile, stack.Config().TLSKeyFile)
			if err != nil {
				return nil, err
			}
		}
		backend.privateAPI, err = privateapi2.StartGrpc(
			kvRPC,
			backend.ethBackendRPC,
			backend.txPoolGrpcServer,
			backend.miningRPC,
			bridgeRPC,
			heimdallRPC,
			stack.Config().PrivateApiAddr,
			stack.Config().PrivateApiRateLimit,
			creds,
			stack.Config().HealthCheck,
			logger)
		if err != nil {
			return nil, fmt.Errorf("private api: %w", err)
		}
	}

	if currentBlock == nil {
		currentBlock = genesis
	}

	go func() {
		defer dbg.LogPanic()
		for {
			select {
			case b := <-backend.minedBlocks:
				if !sentryMcDisableBlockDownload {
					// Add mined header and block body before broadcast. This is because the broadcast call
					// will trigger the staged sync which will require headers and blocks to be available
					// in their respective cache in the download stage. If not found, it would cause a
					// liveness issue for the chain.
					if err := backend.sentriesClient.Hd.AddMinedHeader(b.Header()); err != nil {
						logger.Error("add mined block to header downloader", "err", err)
					}
					backend.sentriesClient.Bd.AddToPrefetch(b.Header(), b.RawBody())
				}

				backend.minedBlockObservers.Notify(b)

				// p2p — broadcast the self-produced block to peers (refs #300 A1).
				// Re-enabled for the XDPoS V1 producer: without this, a sealed
				// block reaches only the local rpcdaemon and never propagates, so
				// peers would never see blocks this node mints. BroadcastNewBlock
				// takes (header, rawBody, td); the td MUST be the block's real
				// cumulative total difficulty (see #62 note below) so legacy
				// go-ethereum/oldxdc peers accept it rather than treating it as
				// stale.
				if backend.config.Builder.XDCV1Produce {
					// #62: advertise the block's CUMULATIVE total difficulty
					// (parent_TD + block.Difficulty), NOT the per-block difficulty.
					// The eth NEW_BLOCK message carries a TD field; a legacy oldxdc
					// peer's block fetcher compares the announced TD against its own
					// head TD, and a height-N block announcing TD == per-block
					// difficulty (=6) looks stale, so the peer drops erigon's valid
					// in-turn block, covers the slot out-of-turn after the wiggle,
					// and erigon reorgs its own block out. The parent is always
					// canonical here, so its TD is present in the DB; sum it with
					// this block's difficulty to reconstruct the real cumulative TD
					// (matching what InsertBlocks writes via WriteTd, and what
					// go-ethereum peers expect).
					blockDiff := b.Difficulty()
					td := blockDiff.ToBig() // fallback: per-block diff if TD lookup fails
					parentNum := b.NumberU64() - 1
					if verr := backend.chainDB.View(context.Background(), func(tx kv.Tx) error {
						parentTd, terr := rawdb.ReadTd(tx, b.ParentHash(), parentNum)
						if terr != nil || parentTd == nil {
							return fmt.Errorf("parent TD not found for %x@%d: %w", b.ParentHash(), parentNum, terr)
						}
						var cum uint256.Int
						if _, overflow := cum.AddOverflow(parentTd, &blockDiff); overflow {
							return fmt.Errorf("cumulative TD overflow at height %d", b.NumberU64())
						}
						td = cum.ToBig()
						return nil
					}); verr != nil {
						logger.Warn("xdpos: cumulative TD lookup failed, advertising per-block difficulty",
							"err", verr, "number", b.NumberU64())
					}
					// A2 visibility log: confirm propagation path is reached (#305).
					logger.Info("xdpos: broadcasting self-mined block to peers",
						"number", b.NumberU64(),
						"hash", b.Hash().Hex(),
						"td", td)
					backend.sentriesClient.BroadcastNewBlock(context.Background(), b.Header(), b.RawBody(), td)
					// Also ANNOUNCE the block hash (#360). oldxdc v2.7.1 validators
					// were observed to silently drop erigon's bare NEW_BLOCK push on
					// eth/100 (0 hits for erigon's block hashes in every validator log,
					// so its in-turn diff-4 slot stalled ~10s and was covered
					// out-of-turn), while accepting each other's blocks. A
					// NewBlockHashes announcement lets each validator's fetcher pull the
					// block via GetBlockHeaders/GetBlockBodies (the pull path erigon
					// already serves), which is the propagation path go-ethereum peers
					// accept from non-trusted senders. Sent to ALL xdpos2/100 peers.
					backend.sentriesClient.PropagateNewBlockHashes(context.Background(), []headerdownload.Announce{
						{Number: b.NumberU64(), Hash: b.Hash()},
					})
				}
				// rpcdaemon
				if err := backend.miningRPC.BroadcastMinedBlock(b); err != nil {
					logger.Error("txpool rpc mined block broadcast", "err", err)
				}

			case b := <-backend.pendingBlocks:
				if err := backend.miningRPC.BroadcastPendingBlock(b); err != nil {
					logger.Error("txpool rpc pending block broadcast", "err", err)
				}
			case <-backend.sentriesClient.Hd.QuitPoWMining:
				return
			}
		}
	}()

	// (XDPoS V1 producer is started later, after backend.execModule exists —
	// it needs ExecModule.RunExclusive to serialize against the sync write tx.)

	backend.syncStages = stageloop.NewDefaultStages(backend.sentryCtx, backend.chainDB, p2pConfig, config, backend.sentriesClient, backend.notifications, backend.downloaderClient,
		blockReader, blockRetire, tracer, nil /* afterSnapshotDownload */, backend.readAheader)
	backend.syncUnwindOrder = stagedsync.DefaultUnwindOrder
	backend.syncPruneOrder = stagedsync.DefaultPruneOrder

	backend.stagedSync = stagedsync.New(config.Sync, backend.syncStages, backend.syncUnwindOrder, backend.syncPruneOrder, logger, stages.ModeApplyingBlocks)

	hookDispatcher := execmodule.NewDispatcher(chainConfig, backend.notifications.Events, backend.notifications.StateChangesConsumer, logger)
	hook := stageloop.NewHook(backend.sentryCtx, backend.notifications, backend.stagedSync, backend.chainConfig, backend.logger, hookDispatcher, backend.sentriesClient.SetStatus, statusDataProvider, executionPublisher)

	pipelineStages := stageloop.NewPipelineStages(ctx, backend.chainDB, config, backend.sentriesClient, backend.notifications, backend.downloaderClient, blockReader, blockRetire, tracer, nil /* afterSnapshotDownload */, backend.readAheader)
	backend.pipelineStagedSync = stagedsync.New(config.Sync, pipelineStages, stagedsync.PipelineUnwindOrder, stagedsync.PipelinePruneOrder, logger, stages.ModeApplyingBlocks)
	// for polygon, we only need to download snapshots on start so that all driver components are correctly initialised before any block execution begins
	onlySnapDownloadOnStart := chainConfig.Bor != nil
	validationNotifications := shards.NewNotifications(nil)
	validationSync := stageloop.NewInMemoryExecution(backend.sentryCtx, backend.chainDB, config, backend.sentriesClient,
		validationNotifications, blockReader, blockWriter, logger, backend.readAheader)
	pipelineExecutor := execmodule.NewPipelineExecutor(backend.pipelineStagedSync, backend.chainDB, blockReader, chainConfig, backend.engine, validationSync, validationNotifications, hookDispatcher, logger)
	accum := &execmodule.Accumulation{
		Accumulator:    backend.notifications.Accumulator,
		RecentReceipts: backend.notifications.RecentReceipts,
	}
	backend.execModule = execmodule.NewExecModule(
		ctx,
		blockReader,
		backend.chainDB,
		pipelineExecutor,
		currentBlockNumber,
		chainConfig,
		assembleBlockPOS,
		hook,
		accum,
		execmoduleCache,
		logger,
		backend.engine,
		config.Sync,
		config.FcuBackgroundPrune,
		config.FcuBackgroundCommit,
		onlySnapDownloadOnStart,
		backend.readAheader,
		backend.stopNode,
	)
	backend.execModule.SetPublishedSD(backend.notifications.Events.LatestSD)

	// XDPoS autonomous block producer (refs #300, #337). Gated behind
	// config.Builder.XDCV1Produce (V1 round-robin) or XDCV2Produce (V2 BFT).
	// --xdc.v2.produce sets both XDCV2Produce and XDCV1Produce so the producer
	// loop always starts from the XDCV1Produce path; XDCV2Produce selects the
	// V2-specific setup/validation wrapper.
	// Started here (after backend.execModule exists) so it can drive the staged
	// builder (assembleBlockPOS) under ExecModule.RunExclusive — the single-writer
	// lock that keeps MiningStep's write tx from contending with the main sync loop.
	if config.Builder.XDCV1Produce {
		if xdcEngine, ok := backend.engine.(*xdpos.XDPoS); ok {
			if config.Builder.XDCV2Produce {
				// V2 BFT producer path: validates V2 config + delegates to setupXDCV1Producer.
				if err := backend.setupXDCV2Producer(xdcEngine, config, assembleBlockPOS, backend.execModule.RunExclusive, backend.execModule.InsertSelfMinedBlock, logger); err != nil {
					logger.Error("xdpos: failed to start V2 producer", "err", err)
				}
			} else {
				if err := backend.setupXDCV1Producer(xdcEngine, config, assembleBlockPOS, backend.execModule.RunExclusive, backend.execModule.InsertSelfMinedBlock, logger); err != nil {
					logger.Error("xdpos: failed to start V1 producer", "err", err)
				}
			}
		} else {
			logger.Warn("xdpos: --xdc.v1.produce/--xdc.v2.produce set but engine is not XDPoS; ignoring")
		}
	} else if config.Builder.XDCV2Vote {
		// Vote-without-produce (Gap A, prereq to safely seating a candidate
		// masternode): authorize BFT vote/timeout signing without starting the
		// producer. Mutually exclusive with the XDCV1Produce branch above —
		// production already calls AuthorizeV1 for the same effect.
		if xdcEngine, ok := backend.engine.(*xdpos.XDPoS); ok {
			if err := backend.setupXDCV2VoteOnly(xdcEngine, config, logger); err != nil {
				logger.Error("xdpos: failed to authorize vote-only signing", "err", err)
			}
		} else {
			logger.Warn("xdpos: --xdc.v2.vote set but engine is not XDPoS; ignoring")
		}
	}

	// XDPoS peer-block import (refs #300). A producing XDPoS node runs only the
	// ExecModule, not the continuous StageLoop (see the routing below), so the
	// Headers stage never drains the gossiped-header queue. Wire the sentry
	// MultiClient to canonize a peer's minted block directly when it extends the
	// local head — the same InsertSelfMinedBlock path the producer uses, and the
	// analogue of geth-XDC's InsertChain on the NewBlock receive path. Without
	// this, two erigon validators connect but never adopt each other's blocks.
	if chainConfig.XDPoS != nil {
		backend.sentriesClient.SetXDCImportBlock(backend.execModule.InsertSelfMinedBlock)
		logger.Info("xdpos: wired peer-block import to ExecModule (refs #300)")

		// XDPoS V2 post-canonization self-vote (#300): after any block is canonized
		// via InsertSelfMinedBlock (self-mined OR peer-gossiped), run the engine's
		// ProposedBlockHandler. For a V2 block this (1) processes the block's
		// embedded QC, advancing currentRound on every node that imports the block,
		// and (2) broadcasts a BFT Vote for the block if this node is a masternode.
		// Those votes flow to the next leader, who aggregates the QC embedded in the
		// next block — closing the BFT loop. This is the analogue of geth-XDC
		// calling engine.HandleProposedBlock after InsertChain (eth/handler_eth.go).
		if xdcEngine, ok := backend.engine.(*xdpos.XDPoS); ok {
			bftChainReader := xdpos.NewBFTChainReader(chainConfig, backend.chainDB, blockReader)
			backend.execModule.SetPostCanonHook(func(ctx context.Context, block *types.Block) {
				if block == nil {
					return
				}
				if err := xdcEngine.ProposedBlockHandler(bftChainReader, block.Header()); err != nil {
					logger.Debug("xdpos: ProposedBlockHandler error", "number", block.NumberU64(), "err", err)
				}
			})
			logger.Info("xdpos: wired V2 post-canon self-vote hook (#300)")

			// Gap C (already-canonical gossip race): fires ProposedBlockHandler
			// for a gossiped block that the StageLoop canonized before the
			// gossip packet was processed. See sentry_multi_client.go's
			// xdcProposedBlock field doc. Complementary to the StageLoop-level
			// post-canon hook wired in Start() for the primary pure-sync-follower
			// path — this one only matters when a peer actually sends NEW_BLOCK
			// gossip.
			backend.sentriesClient.SetXDCProposedBlock(func(ctx context.Context, block *types.Block) error {
				if block == nil {
					return nil
				}
				return xdcEngine.ProposedBlockHandler(bftChainReader, block.Header())
			})

			// XDPoS V1 M2 co-sign-on-receipt. When this node is the assigned M2
			// "double validator" for a gossiped V1 block whose header.Validator is
			// still empty, sign sigHash(header) with our signer and hand the
			// co-signed block back so the sentry substitutes and rebroadcasts it.
			// Required for legacy interop: legacy XDPoSChain's V1 sync path rejects
			// any above-first-epoch block with an empty Validator ("no validator in
			// header" -> "retrieved hash chain is invalid"), and the M1->M2
			// assignment is a permutation over the masternode set, so a seated
			// modern client owns ~1/N of ALL slots — including legacy-produced
			// blocks. Not co-signing strands that slice of the chain and permanently
			// blocks any legacy validator that falls behind. Reuses the same
			// DB-backed chain reader as the BFT hooks (it needs the epoch checkpoint
			// header to resolve the M1->M2 map). See CoSignM2V1.
			backend.sentriesClient.SetXDCM2CoSign(func(block *types.Block) (*types.Block, bool, error) {
				if block == nil {
					return nil, false, nil
				}
				cosignedHeader, ok, err := xdcEngine.CoSignM2V1(bftChainReader, block.Header())
				if err != nil || !ok {
					return nil, false, err
				}
				return block.WithSeal(cosignedHeader), true, nil
			})
			logger.Info("xdpos: wired V1 M2 co-sign-on-receipt hook")

			// XDPoS V1 M2-co-signed-twin adoption (#62 self-mint strand). The
			// counterpart of the hook above, for the blocks WE mint: a producer can
			// fill header.Validator itself only when it is its own assigned M2, so
			// its other blocks are canonized locally SEAL-ONLY while the network
			// canonizes the co-signed variant — a different Header.Hash() for the
			// identical block. That twin's parent is our head's PARENT, so the
			// direct-extension gossip path drops it, the height+1 block built on it
			// becomes a permanent "unknown ancestor", and the producer strands on a
			// one-block fork of its own mint (netv12: erigon stuck at 1486 while the
			// chain ran 200+ blocks ahead, then correctly refusing to seal 1487 on
			// its stale parent under the V1 recent-signer rule). This predicate lets
			// the sentry recognise and adopt the twin. See IsM2CoSignedTwinOf.
			backend.sentriesClient.SetXDCM2TwinOfHead(func(head, cand *types.Header) bool {
				return xdcEngine.IsM2CoSignedTwinOf(bftChainReader, head, cand)
			})
			logger.Info("xdpos: wired V1 M2 co-signed-twin head adoption")

			// Start the V2 BFT engine (#300): Initial() bootstraps currentRound and
			// highestQuorumCert from the chain head (or a synthetic genesis QC at the
			// V2 switch block) and launches the timeout worker. Without this the
			// timeout worker never runs and PrepareV2 always fails with "no highest
			// QC available" — i.e. no V2 block can be produced. Only meaningful when
			// V2 is configured; for a pure-V1 chain (SwitchBlock == nil) it no-ops.
			if chainConfig.XDPoS.V2 != nil && chainConfig.XDPoS.V2.SwitchBlock != nil {
				startCR := xdpos.NewBFTChainReader(chainConfig, backend.chainDB, blockReader)
				if err := xdcEngine.Start(startCR); err != nil {
					logger.Warn("xdpos: V2 engine Start (Initial) failed", "err", err)
				} else {
					logger.Info("xdpos: V2 BFT engine started", "currentRound", xdcEngine.CurrentV2Round())
				}
			}
		}
	}

	var executionEngine executionclient.ExecutionEngine

	executionEngine, err = executionclient.NewExecutionClientDirect(chainreader.NewChainReaderEth1(chainConfig, backend.execModule, config.FcuTimeout), txPoolRpcClient)
	if err != nil {
		return nil, err
	}

	engineBackendRPC := engineapi.NewEngineServer(
		logger,
		chainConfig,
		backend.execModule,
		engine_block_downloader.NewEngineBlockDownloader(
			ctx,
			logger,
			backend.execModule,
			blockReader,
			backend.chainDB,
			chainConfig,
			config.Sync,
			bbd,
		),
		config.InternalCL && !config.CaplinConfig.EnableEngineAPI, // If the chain supports the engine API, then we should not make the server fail.
		config.InternalCL, // Suppress "no CL" warning when any embedded CL is active.
		config.Builder.EnabledPOS,
		!config.PolygonPosSingleSlotFinality,
		backend.txPoolRpcClient,
		blobGetter,
		config.FcuTimeout,
		config.MaxReorgDepth,
	)
	backend.engineBackendRPC = engineBackendRPC
	// If we choose not to run a consensus layer, run our embedded.
	if config.InternalCL && (clparams.EmbeddedSupported(config.NetworkID) || config.CaplinConfig.IsDevnet()) {
		config.CaplinConfig.NetworkId = clparams.NetworkType(config.NetworkID)
		config.CaplinConfig.LoopBlockLimit = uint64(config.LoopBlockLimit)
		if config.CaplinConfig.EnableEngineAPI {
			jwtSecretHex, err := os.ReadFile(httpRpcCfg.JWTSecretPath)
			if err != nil {
				logger.Error("failed to read jwt secret", "err", err, "path", httpRpcCfg.JWTSecretPath)
				return nil, err
			}
			jwtSecret := common.FromHex(strings.TrimSpace(string(jwtSecretHex)))
			_ = jwtSecret
			executionEngine, err = executionclient.NewExecutionClientEngineLocal(
				engineBackendRPC,
				chainreader.NewChainReaderEth1(chainConfig, backend.execModule, config.FcuTimeout),
				txPoolRpcClient,
				nil, // beaconCfg: local mode uses chainRW which returns properly versioned blocks
			)
			if err != nil {
				logger.Error("failed to create execution client", "err", err)
				return nil, err
			}
		}
		go func() {
			eth1Getter := getters.NewExecutionSnapshotReader(ctx, blockReader, backend.chainDB)
			if err := caplin1.RunCaplinService(ctx, executionEngine, config.CaplinConfig, dirs, eth1Getter, backend.downloaderClient, creds, segmentsBuildLimiter); err != nil {
				logger.Error("could not start caplin", "err", err)
			}
			ctxCancel()
		}()
	}

	if chainConfig.Bor != nil {
		backend.polygonSyncService = polygonsync.NewService(
			config,
			logger,
			chainConfig,
			sentryMux(sentries),
			p2pConfig.MaxPeers,
			statusDataProvider,
			backend.execModule,
			config.LoopBlockLimit,
			polygonBridge,
			heimdallService,
			backend.notifications,
			backend.engineBackendRPC,
			backend,
			config.Dirs.Tmp,
		)

		// these range extractors set the db to the local db instead of the chain db
		// TODO this needs be refactored away by having a retire/merge component per
		// snapshot instead of global processing in the stage loop
		type extractableStore interface {
			RangeExtractor() snaptype.RangeExtractor
		}

		if withRangeExtractor, ok := heimdallStore.Spans().(extractableStore); ok {
			allBorSnapshots.SetRangeExtractor(heimdall.Spans, withRangeExtractor.RangeExtractor())
		}

		if withRangeExtractor, ok := heimdallStore.Checkpoints().(extractableStore); ok {
			allBorSnapshots.SetRangeExtractor(heimdall.Checkpoints, withRangeExtractor.RangeExtractor())
		}

		if withRangeExtractor, ok := heimdallStore.Milestones().(extractableStore); ok {
			allBorSnapshots.SetRangeExtractor(heimdall.Milestones, withRangeExtractor.RangeExtractor())
		}

		if withRangeExtractor, ok := bridgeStore.(extractableStore); ok {
			allBorSnapshots.SetRangeExtractor(heimdall.Events, withRangeExtractor.RangeExtractor())
		}
	}

	go func() {
		if err := temporalDb.Debug().MergeLoop(ctx); err != nil {
			logger.Error("snapashot merge loop error", "err", err)
		}
	}()

	return backend, nil
}

func (s *Ethereum) Init(stack *node.Node, config *ethconfig.Config, chainConfig *chain.Config) error {
	blockReader := s.blockReader
	ctx := s.sentryCtx
	chainKv := s.chainDB
	var err error
	emptyBadHash := config.BadBlockHash == common.Hash{}
	if !emptyBadHash {
		if err = chainKv.View(ctx, func(tx kv.Tx) error {
			badBlockHeader, hErr := rawdb.ReadHeaderByHash(tx, config.BadBlockHash)
			if badBlockHeader != nil {
				unwindPoint := badBlockHeader.Number.Uint64() - 1
				if err := s.stagedSync.UnwindTo(unwindPoint, stagedsync.BadBlock(config.BadBlockHash, errors.New("Init unwind")), tx); err != nil {
					return err
				}
			}
			return hErr
		}); err != nil {
			return err
		}
	}

	// start HTTP API
	httpRpcCfg := stack.Config().Http
	if config.Ethstats != "" {
		var headCh chan [][]byte
		headCh, s.unsubscribeEthstat = s.notifications.Events.AddHeaderSubscription()
		// producing is true only when an XDPoS block producer was actually
		// constructed and started (config.Builder.XDCV1Produce path,
		// s.xdcV1Producer != nil), not merely when signing was authorized —
		// the --xdc.v2.vote (vote-without-produce) path also authorizes the
		// engine via AuthorizeV1 but never constructs a producer. Threaded
		// into ethstats so coinbaseAndRole can distinguish "validator" (real
		// producer) from "voter" (BFT vote/timeout signing only) instead of
		// reporting "validator" for both (refs #368 gate finding).
		producing := s.xdcV1Producer != nil
		if err := ethstats.New(stack, s.sentryServers, chainKv, s.blockReader, config.Ethstats, s.networkID, ctx.Done(), headCh, s.txPoolRpcClient, s.engine, producing); err != nil {
			return err
		}
	}

	s.apiList = jsonrpc.APIList(chainKv, s.ethRpcClient, s.txPoolRpcClient, s.miningRpcClient, s.rpcFilters, s.rpcDaemonStateCache, blockReader, &httpRpcCfg, s.engine, s.logger, s.polygonBridge, s.heimdallService, nil /* testingEntry */)

	{
		s.bgComponentsEg.Go(func() error {
			err := rpcdaemoncli.StartRpcServer(ctx, &httpRpcCfg, s.apiList, s.logger)
			if err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Error("cli.StartRpcServer error", "err", err)
			}
			return err
		})
	}

	if chainConfig.Bor == nil || config.PolygonPosSingleSlotFinality {
		s.bgComponentsEg.Go(func() error {
			defer s.logger.Debug("[EngineServer] goroutine terminated")
			err := s.engineBackendRPC.Start(ctx, &httpRpcCfg, s.chainDB, s.blockReader, s.rpcFilters, s.rpcDaemonStateCache, s.engine, s.ethRpcClient, s.miningRpcClient, s.notifications.Events)
			if err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Error("[EngineServer] background goroutine failed", "err", err)
			}
			return err
		})
	}

	// Register the backend on the node
	stack.RegisterLifecycle(s)
	return nil
}

func (s *Ethereum) APIs() []rpc.API {
	return s.apiList
}

func (s *Ethereum) StateDiffClient() *direct.StateDiffClientDirect {
	return s.stateDiffClient
}

func (s *Ethereum) Etherbase() (eb common.Address, err error) {
	s.lock.RLock()
	etherbase := s.etherbase
	s.lock.RUnlock()

	if etherbase != (common.Address{}) {
		return etherbase, nil
	}
	return common.Address{}, errors.New("etherbase must be explicitly specified")
}

func (s *Ethereum) IsMining() bool { return false }

func (s *Ethereum) RegisterMinedBlockObserver(callback func(msg *types.Block)) event.UnregisterFunc {
	return s.minedBlockObservers.Register(callback)
}

func (s *Ethereum) ChainKV() kv.RwDB            { return s.chainDB }
func (s *Ethereum) NetVersion() (uint64, error) { return s.networkID, nil }
func (s *Ethereum) NetPeerCount() (uint64, error) {
	var sentryPc uint64 = 0

	s.logger.Trace("sentry", "peer count", sentryPc)
	for _, sc := range s.sentriesClient.Sentries() {
		ctx := context.Background()
		reply, err := sc.PeerCount(ctx, &sentryproto.PeerCountRequest{})
		if err != nil {
			s.logger.Warn("sentry", "err", err)
			return 0, nil
		}
		sentryPc += reply.Count
	}

	return sentryPc, nil
}

func (s *Ethereum) NodesInfo(limit int) (*remoteproto.NodesInfoReply, error) {
	if limit == 0 || limit > len(s.sentriesClient.Sentries()) {
		limit = len(s.sentriesClient.Sentries())
	}

	nodes := make([]*typesproto.NodeInfoReply, 0, limit)
	for i := 0; i < limit; i++ {
		sc := s.sentriesClient.Sentries()[i]

		nodeInfo, err := sc.NodeInfo(context.Background(), nil)
		if err != nil {
			s.logger.Error("sentry nodeInfo", "err", err)
			continue
		}

		nodes = append(nodes, nodeInfo)
	}

	nodesInfo := &remoteproto.NodesInfoReply{NodesInfo: nodes}
	slices.SortFunc(nodesInfo.NodesInfo, remoteproto.NodeInfoReplyCmp)

	return nodesInfo, nil
}

// sets up blockReader and client downloader
func (s *Ethereum) setUpSnapDownloader(
	ctx context.Context,
	nodeCfg *nodecfg.Config,
	downloaderCfg *downloadercfg.Cfg,
) (err error) {
	s.chainDB.OnFilesChange(func(frozenFileNames []string) {
		s.logger.Debug("files changed...sending notification")
		events := s.notifications.Events
		events.OnNewSnapshot()
		if downloaderCfg != nil && downloaderCfg.ChainName == "" {
			return
		}
		if s.config.Snapshot.NoDownloader || s.downloaderClient == nil || len(frozenFileNames) == 0 {
			return
		}

		if err := s.downloaderClient.Seed(ctx, frozenFileNames); err != nil {
			s.logger.Warn("[snapshots] downloader.Seed", "err", err)
		}
	}, func(deletedFiles []string) {
		if downloaderCfg != nil && downloaderCfg.ChainName == "" {
			return
		}
		if s.config.Snapshot.NoDownloader || s.downloaderClient == nil || len(deletedFiles) == 0 {
			return
		}

		if err := s.downloaderClient.Delete(ctx, deletedFiles); err != nil {
			s.logger.Warn("[snapshots] downloader.Delete", "err", err)
		}
	})

	if s.config.Snapshot.NoDownloader {
		return nil
	}

	if downloaderCfg != nil {
		if err := downloadercfg.LoadSnapshotsHashes(ctx, downloaderCfg.Dirs, downloaderCfg.ChainName, ""); err != nil {
			return err
		}
	}

	client, err := s.initDownloader(ctx, nodeCfg, downloaderCfg)
	if err != nil {
		return
	}
	if client != nil {
		s.downloaderClient = downloader.NewRpcClient(client, s.config.Dirs.Snap)
	}
	return err
}

// Init s.downloader, and return suitable client for it.
func (s *Ethereum) initDownloader(
	ctx context.Context,
	nodeCfg *nodecfg.Config,
	downloaderCfg *downloadercfg.Cfg,
) (client downloaderproto.DownloaderClient, err error) {
	if s.config.Snapshot.DownloaderAddr != "" {
		// connect to external Downloader
		return downloadergrpc.NewClient(ctx, s.config.Snapshot.DownloaderAddr)
	}
	if downloaderCfg == nil || downloaderCfg.ChainName == "" {
		return
	}

	s.downloader, err = downloader.New(ctx, downloaderCfg, s.logger)
	if err != nil {
		return
	}
	s.downloader.HandleTorrentClientStatus(nodeCfg.DebugMux)

	// This adds completed snapshots on disk. Ideally we'd do this after completing sync, so that we
	// don't unnecessarily report incomplete torrents. But to do that we need access to
	// Downloader.AddTorrentsFromDisk in the sync stage, which only has the GPRC client. There's
	// also the issue of having torrents not in the preverified set: If we are performing a sync for
	// missing snapshots, any snapshots not in that set could cause issues. That's an unsolved issue
	// and probably requires always resetting before resuming/starting a sync.
	incomplete, err := s.downloader.AddTorrentsFromDisk(ctx)
	if err != nil {
		err = fmt.Errorf("adding torrents from disk: %w", err)
		return
	}

	if incomplete != 0 {
		// This is fine if we're resuming a sync. If not, there are files that will just float
		// around. See the comment about resetting above. If that is resolved, we could delete or
		// ignore incomplete torrents as aberrations.
		s.logger.Warn("Downloader detected incomplete snapshots", "count", incomplete)
	}

	bittorrentServer, err := downloader.NewGrpcServer(s.downloader)
	if err != nil {
		err = fmt.Errorf("new server: %w", err)
		return
	}
	s.downloader.InitBackgroundLogger(true)

	client = downloader.DirectGrpcServerClient(bittorrentServer)
	return
}

func SetUpBlockReader(ctx context.Context, db kv.RwDB, dirs datadir.Dirs, snConfig *ethconfig.Config, chainConfig *chain.Config, dbReadConcurrency int, logger log.Logger, blockSnapBuildSema *semaphore.Weighted) (*freezeblocks.BlockReader, *blockio.BlockWriter, *freezeblocks.RoSnapshots, *heimdall.RoSnapshots, bridge.Store, heimdall.Store, kv.TemporalRwDB, error) {
	snConfig.Snapshot.ChainName = chainConfig.ChainName
	allSnapshots := freezeblocks.NewRoSnapshots(snConfig.Snapshot, dirs.Snap, logger)

	var allBorSnapshots *heimdall.RoSnapshots
	var bridgeStore bridge.Store
	var heimdallStore heimdall.Store

	if chainConfig.Bor != nil {
		allBorSnapshots = heimdall.NewRoSnapshots(snConfig.Snapshot, dirs.Snap, logger)
		bridgeStore = bridge.NewSnapshotStore(bridge.NewMdbxStore(dirs.DataDir, logger, false, int64(dbReadConcurrency)), allBorSnapshots, chainConfig.Bor)
		heimdallStore = heimdall.NewSnapshotStore(heimdall.NewMdbxStore(logger, dirs.DataDir, false, int64(dbReadConcurrency)), allBorSnapshots)
	}
	blockReader := freezeblocks.NewBlockReader(allSnapshots, allBorSnapshots)

	_, knownSnapCfg := snapcfg.KnownCfg(chainConfig.ChainName)
	createNewSaltFileIfNeeded := snConfig.Snapshot.NoDownloader || snConfig.Snapshot.DisableDownloadE3 || !knownSnapCfg
	if _, err := snaptype.LoadSalt(dirs.Snap, createNewSaltFileIfNeeded, logger); err != nil {
		return nil, nil, nil, nil, nil, nil, nil, err
	}

	erigonDBSettings, err := state.ResolveErigonDBSettings(dirs, logger, snConfig.Snapshot.NoDownloader)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, err
	}
	aggOpts := state.New(dirs).Logger(logger).SanityOldNaming().GenSaltIfNeed(createNewSaltFileIfNeeded).WithErigonDBSettings(erigonDBSettings)
	if snConfig.ErigondbDomainStepsInFrozenFile != nil {
		v := *snConfig.ErigondbDomainStepsInFrozenFile
		stepsStr := "Inf"
		if v != config3.UnboundedDomainMerge {
			stepsStr = fmt.Sprintf("%d", v)
		}
		logger.Info("domain merge cap overridden", "steps_in_frozen_file", stepsStr)
		aggOpts = aggOpts.ErigondbDomainStepsInFrozenFile(v)
	}
	agg, err := aggOpts.Open(ctx, db)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, err
	}
	agg.SetSnapshotBuildSema(blockSnapBuildSema)
	agg.SetProduceMod(snConfig.Snapshot.ProduceE3)
	agg.SetFrozenBlocksProvider(blockReader)

	allSegmentsDownloadComplete, err := rawdb.AllSegmentsDownloadCompleteFromDB(db)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, err
	}
	if allSegmentsDownloadComplete {
		allSnapshots.OptimisticalyOpenFolder()
		if chainConfig.Bor != nil {
			allBorSnapshots.OptimisticalyOpenFolder()
		}
		_ = agg.OpenFolder()
	} else {
		logger.Debug("[rpc] download of segments not complete yet. please wait StageSnapshots to finish")
	}

	temporalDb, err := temporal.New(db, agg)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, err
	}

	blockWriter := blockio.NewBlockWriter()

	return blockReader, blockWriter, allSnapshots, allBorSnapshots, bridgeStore, heimdallStore, temporalDb, nil
}

func (s *Ethereum) Peers(ctx context.Context) (*remoteproto.PeersReply, error) {
	var reply remoteproto.PeersReply
	for _, sentryClient := range s.sentriesClient.Sentries() {
		peers, err := sentryClient.Peers(ctx, &emptypb.Empty{})
		if err != nil {
			return nil, fmt.Errorf("ethereum backend MultiClient.Peers error: %w", err)
		}
		reply.Peers = append(reply.Peers, peers.Peers...)
	}

	return &reply, nil
}

func (s *Ethereum) AddPeer(ctx context.Context, req *remoteproto.AddPeerRequest) (*remoteproto.AddPeerReply, error) {
	for _, sentryClient := range s.sentriesClient.Sentries() {
		_, err := sentryClient.AddPeer(ctx, &sentryproto.AddPeerRequest{Url: req.Url})
		if err != nil {
			return nil, fmt.Errorf("ethereum backend MultiClient.AddPeers error: %w", err)
		}
	}
	return &remoteproto.AddPeerReply{Success: true}, nil
}

func (s *Ethereum) RemovePeer(ctx context.Context, req *remoteproto.RemovePeerRequest) (*remoteproto.RemovePeerReply, error) {
	for _, sentryClient := range s.sentriesClient.Sentries() {
		_, err := sentryClient.RemovePeer(ctx, &sentryproto.RemovePeerRequest{Url: req.Url})
		if err != nil {
			return nil, fmt.Errorf("ethereum backend MultiClient.RemovePeers error: %w", err)
		}
	}
	return &remoteproto.RemovePeerReply{Success: true}, nil
}

func (s *Ethereum) AddTrustedPeer(ctx context.Context, req *remoteproto.AddPeerRequest) (*remoteproto.AddPeerReply, error) {
	for _, sentryClient := range s.sentriesClient.Sentries() {
		_, err := sentryClient.AddTrustedPeer(ctx, &sentryproto.AddPeerRequest{Url: req.Url})
		if err != nil {
			return nil, fmt.Errorf("ethereum backend MultiClient.AddTrustedPeer error: %w", err)
		}
	}
	return &remoteproto.AddPeerReply{Success: true}, nil
}

func (s *Ethereum) RemoveTrustedPeer(ctx context.Context, req *remoteproto.RemovePeerRequest) (*remoteproto.RemovePeerReply, error) {
	for _, sentryClient := range s.sentriesClient.Sentries() {
		_, err := sentryClient.RemoveTrustedPeer(ctx, &sentryproto.RemovePeerRequest{Url: req.Url})
		if err != nil {
			return nil, fmt.Errorf("ethereum backend MultiClient.RemoveTrustedPeer error: %w", err)
		}
	}
	return &remoteproto.RemovePeerReply{Success: true}, nil
}

// Protocols returns all the currently configured
// network protocols to start.
func (s *Ethereum) Protocols() []p2p.Protocol {
	protocols := make([]p2p.Protocol, 0, len(s.sentryServers))
	for i := range s.sentryServers {
		protocols = append(protocols, s.sentryServers[i].Protocols...)
	}
	return protocols
}

// Start implements node.Lifecycle, starting all internal goroutines needed by the
// Ethereum protocol implementation.
func (s *Ethereum) Start() error {
	s.sentriesClient.StartStreamLoops(s.sentryCtx)
	time.Sleep(10 * time.Millisecond) // just to reduce logs order confusion

	if s.executionP2PMessageListener != nil && s.executionP2PPeerTracker != nil && s.executionP2PPublisher != nil {
		s.bgComponentsEg.Go(func() error {
			defer s.logger.Info("[p2p] MessageListener goroutine terminated")
			err := s.executionP2PMessageListener.Run(s.sentryCtx)
			if err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Error("[p2p] MessageListener failed", "err", err)
			}
			return err
		})

		s.bgComponentsEg.Go(func() error {
			defer s.logger.Info("[p2p] PeerTracker goroutine terminated")
			err := s.executionP2PPeerTracker.Run(s.sentryCtx)
			if err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Error("[p2p] PeerTracker failed", "err", err)
			}
			return err
		})
		s.bgComponentsEg.Go(func() error {
			defer s.logger.Info("[p2p] publisher goroutine terminated")
			err := s.executionP2PPublisher.Run(s.sentryCtx)
			if err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Error("[p2p] publisher failed", "err", err)
			}
			return err
		})
	}

	stageLoopDispatcher := execmodule.NewDispatcher(s.chainConfig, s.notifications.Events, s.notifications.StateChangesConsumer, s.logger)
	hook := stageloop.NewHook(s.sentryCtx, s.notifications, s.stagedSync, s.chainConfig, s.logger, stageLoopDispatcher, s.sentriesClient.SetStatus, s.statusDataProvider, s.executionP2PPublisher)

	// XDPoS V2 BFT post-canonization vote hook (Gap C) — wired for EVERY XDPoS
	// path, before the producer/follower branch below.
	//
	// This used to be wired only inside the `else` (pure-sync StageLoop) branch,
	// which made a PRODUCING node structurally unable to vote on V2 blocks (#62):
	// when Builder.XDCV1Produce is set (which --xdc.v2.produce also sets), Start
	// takes the `if` branch and drives block import through
	// execModule.RunFollowIteration -> stageloop.StageLoopIteration(..., hook).
	// That is the same StageLoopIteration whose Hook.afterRun invokes
	// xdcPostCanonFn — but the producer branch never called SetXDCPostCanonFn,
	// so the field stayed nil and ProposedBlockHandler was never reached for any
	// block the follow loop canonized. execModule's own SetPostCanonHook only
	// covers InsertSelfMinedBlock (self-mined blocks and NEW_BLOCK gossip
	// direct-imports), and legacy xdpos2/100 peers do not send NEW_BLOCK gossip,
	// so blocks pulled by the Headers/Bodies stages fired no hook at all.
	//
	// Consequence, observed live at the netv12 V1->V2 switch: erigon canonized
	// the first V2 block (1801) via the follow loop, but never ran
	// ProposedBlockHandler on it — so it neither processed 1801's embedded QC
	// nor broadcast a Vote for it. With 6 masternodes and CertThreshold 0.667 the
	// QC needs 5 votes (6*0.667 = 4.002); only 4 legacy validators were at the V2
	// head, so erigon's missing vote alone kept the first V2 QC from ever forming
	// and the chain halted at 1801. Wiring the hook here is what lets a producing
	// masternode contribute the vote that closes the BFT loop.
	if s.chainConfig.XDPoS != nil {
		if xdcEngine, ok := s.engine.(*xdpos.XDPoS); ok {
			bftChainReader := xdpos.NewBFTChainReader(s.chainConfig, s.chainDB, s.blockReader)
			hook.SetXDCPostCanonFn(func(ctx context.Context, tx kv.Tx, blockNum uint64) {
				header := rawdb.ReadHeaderByNumber(tx, blockNum)
				if header == nil {
					return
				}
				if err := xdcEngine.ProposedBlockHandler(bftChainReader, header); err != nil {
					s.logger.Debug("xdpos: ProposedBlockHandler error (StageLoop post-canon)", "number", blockNum, "err", err)
				}
			})
			s.logger.Info("xdpos: wired StageLoop post-canon vote hook (Gap C)")
		}
	}

	currentTDProvider := func() *uint256.Int {
		currentTD, err := readCurrentTotalDifficulty(s.sentryCtx, s.chainDB, s.blockReader)
		if err != nil {
			panic(err)
		}
		return currentTD
	}

	if chainspec.IsChainPoS(s.chainConfig, currentTDProvider) || s.config.Builder.XDCV1Produce {
		// XDC (refs #300): an XDPoS V1 producer drives block creation +
		// canonization through s.execModule (RunExclusive + InsertSelfMinedBlock),
		// which serializes all DB writes through the ExecModule's single-writer
		// semaphore. Run the execModule loop (NOT the parallel StageLoop), exactly
		// like a PoS chain — otherwise StageLoop and the producer would each open
		// their own mdbx write tx and deadlock. The execModule loop also handles
		// applying any peer blocks via the engine-API/forkchoice path.
		diaglib.Send(diaglib.SyncStageList{StagesList: diaglib.InitStagesFromList(s.pipelineStagedSync.StagesIdsList())})
		s.waitForStageLoopStop = nil // TODO: Ethereum.Stop should wait for execution_server shutdown
		go s.execModule.Start(s.sentryCtx, hook)

		// XDPoS V1 producer — continuous follow loop (refs #305, #300, #131).
		//
		// Problem: execModule.Start above runs ProcessFrozenBlocks ONCE and
		// returns — it is not a continuous follow loop. The block-download stages
		// (Headers/Bodies) live in s.stagedSync (NewDefaultStages), not in the
		// pipeline execModule drives. Without a continuous loop running those
		// stages, PULL-delivered peer blocks are acknowledged by Hd.ProcessHeaders
		// but never written/executed, so the node freezes after the initial drain.
		//
		// Solution: a follow loop that calls execModule.RunFollowIteration, which
		// runs ONE StageLoopIteration over s.stagedSync (Headers+Bodies+Exec+…)
		// while holding the SAME single-writer semaphore. Producer-mint and
		// follow-import are mutually serialized by the semaphore — never two
		// concurrent mdbx writers, no deadlock, same guarantee as before.
		//
		// Guard: only XDPoS chains with XDCV1Produce. Pure PoS chains (Ethereum
		// mainnet, no XDCV1Produce) keep the original single-Start path.
		if s.config.Builder.XDCV1Produce && s.chainConfig.XDPoS != nil {
			// Follow loop: drives Headers→Bodies→Execution using s.stagedSync
			// (NewDefaultStages, which includes the download stages absent from
			// pipelineStagedSync). Serialized through ExecModule semaphore so it
			// can never contend with the producer's RunExclusive/InsertSelfMinedBlock.
			s.bgComponentsEg.Go(func() error {
				defer s.logger.Info("[xdpos] producer follow-loop goroutine terminated")
				initialCycle := true
				for {
					select {
					case <-s.sentryCtx.Done():
						return nil
					default:
					}
					t := time.Now()
					err := s.execModule.RunFollowIteration(s.sentryCtx, s.stagedSync, s.blockReader, hook, initialCycle)
					if err != nil {
						if errors.Is(err, common.ErrStopped) || errors.Is(err, context.Canceled) {
							return nil
						}
						s.logger.Error("[xdpos] producer follow-loop error", "err", err)
						select {
						case <-s.sentryCtx.Done():
							return nil
						case <-time.After(500 * time.Millisecond):
						}
						continue
					}
					// Mirror StageLoop initialCycle semantics: flip to false after
					// the first cycle that completes in under 5 minutes (i.e. not
					// the initial bulk-sync drain).
					if initialCycle && time.Since(t) < 5*time.Minute {
						initialCycle = false
					}
					// XDPoS idle CPU backstop: when not initial cycle, sleep ~200ms
					// between iterations to avoid busy-spinning at ~1000 iter/s
					// during quiet periods. Mirrors stageloop.go:139-145.
					if !initialCycle {
						select {
						case <-s.sentryCtx.Done():
							return nil
						case <-time.After(200 * time.Millisecond):
						}
					}
				}
			})

			// TipPollLoop: net5050 (and legacy xdpos2 nets) deliver blocks via
			// PULL only — no NewBlock gossip. TipPollLoop detects a stalled head
			// and broadcasts a forward header request to drag the download forward.
			// Identical to the follower-mode start at line 1904-1908 below.
			s.bgComponentsEg.Go(func() error {
				defer s.logger.Info("[p2p] xdpos producer tip-poll goroutine terminated")
				s.sentriesClient.TipPollLoop(s.sentryCtx)
				return nil
			})
		}
	} else if s.chainConfig.Bor != nil {
		diaglib.Send(diaglib.SyncStageList{StagesList: diaglib.InitStagesFromList(s.stagedSync.StagesIdsList())})
		s.waitForStageLoopStop = nil // Shutdown is handled by context
		s.bgComponentsEg.Go(func() error {
			defer s.logger.Info("[polygon.sync] exeuction server start goroutine completed")
			s.execModule.Start(s.sentryCtx, hook)
			return nil
		})
		s.bgComponentsEg.Go(func() error {
			defer s.logger.Info("[polygon.sync] goroutine terminated")
			ctx := s.sentryCtx
			err := s.polygonSyncService.Run(ctx)
			if err == nil || errors.Is(err, context.Canceled) {
				return err
			}
			s.logger.Error("[polygon.sync] crashed - stopping node", "err", err)
			go func() { // call stopNode in another goroutine to avoid deadlock
				stopErr := s.stopNode()
				if stopErr != nil {
					s.logger.Error("[polygon.sync] could not stop node", "err", stopErr)
				}
			}()
			return err
		})
	} else {
		diaglib.Send(diaglib.SyncStageList{StagesList: diaglib.InitStagesFromList(s.stagedSync.StagesIdsList())})

		// NOTE: the XDPoS V2 post-canonization vote hook (Gap C) that used to be
		// wired here is now wired unconditionally above, right after
		// stageloop.NewHook — the producer branch drives the very same
		// StageLoopIteration/Hook.afterRun and needs it too (#62). See the
		// comment at that call site.

		go stageloop.StageLoop(s.sentryCtx, s.chainDB, s.stagedSync, s.sentriesClient.Hd, s.waitForStageLoopStop, s.config.Sync.LoopThrottle, s.logger, s.blockReader, hook, s.chainConfig.XDPoS != nil)

		// XDPoS continuous-follow (#131): legacy xdpos2 peers do not push
		// NEW_BLOCK announcements, so a StageLoop follower catches up to the
		// tip-at-connect and then idles behind the advancing chain. TipPollLoop
		// detects a stalled head and broadcasts a forward header request to drag
		// the download forward. No-op while the head advances on its own, so it
		// is safe on public chains that do deliver announcements.
		s.bgComponentsEg.Go(func() error {
			defer s.logger.Info("[p2p] xdpos tip-poll goroutine terminated")
			s.sentriesClient.TipPollLoop(s.sentryCtx)
			return nil
		})
	}

	if s.txPool != nil {
		// We start the transaction pool on startup, for a couple of reasons:
		// 1) Hive tests requires us to do so and starting it from eth_sendRawTransaction is not viable as we have not enough data
		// to initialize it properly.
		// 2) we cannot propose for block 1 regardless.
		s.bgComponentsEg.Go(func() error {
			defer s.logger.Info("[devp2p] txn pool goroutine terminated")
			err := s.txPool.Run(s.sentryCtx)
			if err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Error("[devp2p] Run error", "err", err)
			}
			return err
		})
	}

	if s.shutterPool != nil {
		s.bgComponentsEg.Go(func() error {
			defer s.logger.Info("[shutter] pool goroutine terminated")
			err := s.shutterPool.Run(s.sentryCtx)
			if err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Error("[shutter] Run error", "err", err)
			}
			return err
		})
	}

	return nil
}

// Stop implements node.Service, terminating all internal goroutines used by the
// Ethereum protocol.
func (s *Ethereum) Stop() error {
	// Stop the XDPoS V1 producer loop before tearing down the DB (refs #300).
	if s.xdcV1Producer != nil {
		s.xdcV1Producer.Stop()
	}
	// Stop all the peer-related stuff first.
	s.sentryCancel()
	if s.unsubscribeEthstat != nil {
		s.unsubscribeEthstat()
	}
	if s.downloader != nil {
		s.downloader.Close()
	}
	if s.privateAPI != nil {
		shutdownDone := make(chan bool)
		go func() {
			defer close(shutdownDone)
			s.privateAPI.GracefulStop()
		}()
		select {
		case <-time.After(1 * time.Second): // shutdown deadline
			s.privateAPI.Stop()
		case <-shutdownDone:
		}
	}
	common.SafeClose(s.sentriesClient.Hd.QuitPoWMining)
	_ = s.engine.Close()
	if s.waitForStageLoopStop != nil {
		<-s.waitForStageLoopStop
	}
	for _, sentryServer := range s.sentryServers {
		sentryServer.Close()
	}

	// Wait for background goroutines to release DB transactions before closing DB.
	if err := s.bgComponentsEg.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		s.logger.Error("background component error", "err", err)
	}

	// Wait for any in-flight updateForkChoice goroutine to finish. These are
	// fire-and-forget goroutines that hold DB read transactions; without this
	// wait, chainDB.Close() can hang in waitTxsAllDoneOnClose.
	if s.execModule != nil {
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
		s.execModule.WaitIdle(waitCtx)
		waitCancel()
	}

	// Wait for any in-flight read-ahead warmup goroutines that hold DB read
	// transactions.
	{
		warmCtx, warmCancel := context.WithTimeout(context.Background(), 5*time.Second)
		s.readAheader.WaitForWarmup(warmCtx)
		warmCancel()
	}

	s.chainDB.Close()

	if s.config.Downloader != nil {
		_ = s.config.Downloader.CloseTorrentLogFile()
	}

	return nil
}

func (s *Ethereum) ChainDB() kv.RwDB {
	return s.chainDB
}

func (s *Ethereum) ChainConfig() *chain.Config {
	return s.chainConfig
}

func (s *Ethereum) StagedSync() *stagedsync.Sync {
	return s.stagedSync
}

func (s *Ethereum) PipelineStagedSync() *stagedsync.Sync {
	return s.pipelineStagedSync
}

func (s *Ethereum) Notifications() *shards.Notifications {
	return s.notifications
}

func (s *Ethereum) SentryCtx() context.Context {
	return s.sentryCtx
}

func (s *Ethereum) SentryControlServer() *sentry_multi_client.MultiClient {
	return s.sentriesClient
}

func (s *Ethereum) BlockIO() (services.FullBlockReader, *blockio.BlockWriter) {
	return s.blockReader, s.blockWriter
}

func (s *Ethereum) TxpoolServer() txpoolproto.TxpoolServer {
	return s.txPoolGrpcServer
}

func (s *Ethereum) ExecutionModule() *execmodule.ExecModule {
	return s.execModule
}

// RemoveContents is like dir.RemoveAll, but preserve dir itself
func RemoveContents(dirname string) error {
	d, err := os.Open(dirname)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// ignore due to windows
			_ = os.MkdirAll(dirname, 0o755)
			return nil
		}
		return err
	}
	defer d.Close()
	files, err := dir.ReadDir(dirname)
	if err != nil {
		return err
	}
	for _, file := range files {
		err = dir.RemoveAll(filepath.Join(dirname, file.Name()))
		if err != nil {
			return err
		}
	}
	return nil
}

func checkPortIsFree(addr string) (free bool) {
	c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
	if err != nil {
		return true
	}
	c.Close()
	return false
}

func (s *Ethereum) SetHead(ctx context.Context, targetBlock uint64) error {
	return s.execModule.SetHead(ctx, targetBlock)
}

func readCurrentTotalDifficulty(ctx context.Context, db kv.RwDB, blockReader services.FullBlockReader) (*uint256.Int, error) {
	var currentTD *uint256.Int
	err := db.View(ctx, func(tx kv.Tx) error {
		h, err := blockReader.CurrentBlock(tx)
		if err != nil {
			return err
		}
		if h == nil {
			currentTD = nil
			return nil
		}

		currentTD, err = rawdb.ReadTd(tx, h.Hash(), h.NumberU64())
		return err
	})
	return currentTD, err
}

func (s *Ethereum) Sentinel() sentinelproto.SentinelClient {
	return s.sentinel
}

func (s *Ethereum) DataDir() string {
	return s.config.Dirs.DataDir
}

func setDefaultMinerGasLimit(config *ethconfig.Config, chainConfig *chain.Config) {
	if config.Builder.GasLimit == nil {
		gasLimit := ethconfig.DefaultBlockGasLimitByChain(chainConfig)
		config.Builder.GasLimit = &gasLimit
	}
}

// setBorDefaultTxPoolPriceLimit enforces MinFeeCap to be equal to BorDefaultTxPoolPriceLimit (25gwei by default)
func setBorDefaultTxPoolPriceLimit(config *txpoolcfg.Config, chainConfig *chain.Config, logger log.Logger) {
	if chainConfig.Bor != nil && config.MinFeeCap != txpoolcfg.BorDefaultTxPoolPriceLimit {
		logger.Warn("Sanitizing invalid bor min fee cap", "provided", config.MinFeeCap, "updated", txpoolcfg.BorDefaultTxPoolPriceLimit)
		config.MinFeeCap = txpoolcfg.BorDefaultTxPoolPriceLimit
	}
	_ = config.MinFeeCap
}

func sentryMux(sentries []sentryproto.SentryClient) sentryproto.SentryClient {
	return libsentry.NewSentryMultiplexer(sentries)
}
