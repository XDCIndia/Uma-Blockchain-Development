//! XDC Network Builder
//!
//! This module implements custom P2P networking for XDC chains.
//!
//! ## Key Differences from Ethereum:
//!
//! 1. **Custom Handshake**: ForkID validation skipped for XDC chains; reth negotiates eth/69 (and
//!    eth/70 if both sides advertise it) with peers via the standard `EthRlpxHandshake` flow.
//! 2. **PoW network mode**: XDC is a pre-merge PoA chain, so the network runs with
//!    `NetworkMode::Work` and accepts `NewBlock` / `NewBlockHashes` announcements from peers — the
//!    post-merge default would disconnect them per EIP-3675.
//! 3. **Custom Bootnodes**: XDC mainnet (chain 50) and Apothem testnet (chain 51)
//! 4. **Network IDs**: 50 (mainnet), 51 (Apothem testnet)
//! 5. **`XdcBlockImport`**: hooks peer block announcements into the FCU feeder so the engine learns
//!    a non-genesis head and starts sync.

use crate::{block_import::XdcBlockImport, new_block::XdcNewBlock};
use alloy_primitives::B256;
use reth_chainspec::{EthChainSpec, EthereumHardforks};
use reth_discv4::Discv4ConfigBuilder;
use reth_eth_wire::{protocol::Protocol, HelloMessageWithProtocols};
use reth_eth_wire_types::EthVersion;
use reth_network::{
    primitives::BasicNetworkPrimitives, NetworkConfigBuilder, NetworkHandle, NetworkManager,
};
use reth_network_peers::NodeRecord;
use reth_node_api::{FullNodeTypes, NodePrimitives, NodeTypes, TxTy};
use reth_node_builder::{components::NetworkBuilder as RethNetworkBuilder, BuilderContext};
use reth_transaction_pool::{PoolTransaction, TransactionPool};
use reth_xdc_wire::XdcHandshake;
use std::sync::Arc;
use tokio::sync::mpsc::Sender;
use tracing::{debug, info, warn};

/// XDC mainnet chain ID
pub const XDC_MAINNET_CHAIN_ID: u64 = 50;

/// XDC Apothem testnet chain ID
pub const XDC_APOTHEM_CHAIN_ID: u64 = 51;

/// net5050 chain ID (private mainnet-parity stress testbed)
pub const XDC_NET5050_CHAIN_ID: u64 = 5050;

/// devnet5551 chain ID (legacy devnet / v2.8 canary)
pub const XDC_DEVNET5551_CHAIN_ID: u64 = 5551;

/// XDC mainnet bootnodes (from XDPoSChain params/bootnodes.go MainnetBootnodes)
pub const XDC_MAINNET_BOOTNODES: &[&str] = &[
    "enode://cb38abfb65bb15149f8ad325370bb267022347af18a2e07a3028bbb79e0dcbe5b54576cc6f2a9f9bca93448b0ed274143ea6cb58254bff4560a1fae66ef556a4@85.239.242.166:30303",
    "enode://e5567ad0fab8f95880de949d1a50b384bef98a661084a9d9506eb936bef60c178b1d6311dc106230c032185db3b4ef358ad340a8e54fcf1a77e47f10ff9f09c1@45.10.162.64:30303",
    "enode://ffad9467921f0189ff30cbce9b38005866b7a7fa321a5c53e9a04d4ae6495e49679930ddcd10c0d915efcc25dfd70e1da786d61463f6b8aa456eb5cd2d40ed69@62.171.129.255:30303",
    "enode://be0a8b1198ff3c6f8561504c97202d142e67880e195c6a3b581f5b0f052276da9f5d4dd9646d9eb18e6e01accb3725434aa2afbe74e6fd1bfc25db25a8aca4a3@209.145.54.70:30303",
    "enode://9051fdab889927fa9692a7f10697c188eb375b6d6eb295b19722a16dddcfd6c11d6e759d4522cbb567e9078f3ce684010ff9641b1d9e87e66a1111527cd039c6@158.255.5.87:30303",
    "enode://2288f3c009ec9f270bf77e659b69dfdbe7105c047d444ac9f2fd943d07317486fd3a16794eac09fac8e018a6d0ef049a57812bc9a959b4f4203de449b5a19efa@141.105.70.96:30303",
    "enode://70899b09d9fbefd36a3db23f625914c161969350aef3e71b52793c419ab4ec26fa5358af5f8d532b358aa96810a4b1e185890ee675df78692221ab592d4bcde3@81.0.220.139:30303",
    "enode://12711126475d7924af98d359e178f71c5d9607de32d2c5b4ab1afff4b0bb16b793b4bbda0a42bf41a309e5349b6106d053ae4ae92aa848b5879e3ef3687c6203@89.117.49.48:30303",
    "enode://ed24448a95b4bfb56f1cde2f7a4d6bf9b25b8c70e95abd7cc4b5ed0bc87637fcf2ade90a001fee63f6d42b01339902bc586fbb243a428642f3f285c0c3c2bfd5@86.48.31.134:30303",
    "enode://d9281d222d0c2c3321d3d5d36db986e5cf0c118621f96597286debc91d86c7332da1cf5a5bb64ea68bbed5458d187c09fea0edd4f652f1e0ed4f4783d6462565@75.119.155.142:30303",
    "enode://aaa6d95e0b2726b5d6b699c58a29ce7d784f13079a357c131f3c81be215837720769865ea7e5f965ea2e261deebb6c595e0775952af7a1289b5a98c2cbdaf12b@109.199.104.167:30303",
    "enode://f8848e405142b8e88f054fe85ac5e4a75cfd7e353aee7e66797719828d3d5aa2cd62f1355140c0852d3dcb2439a076234c77415ca701318ea1f69a496a0b4b32@109.123.232.199:30303",
    "enode://e5ac5524dfc26ea82ad541fd7d8a6e44dd7c132530f79972bdda13a1efe56ce0827e1be83a2dbac64815d41088ca8282c7a80076243e9b11f058e5177dfb794b@109.123.232.203:30303",
    "enode://4a18d266539766b3b5e1364f91a2d60268005ca43ab6c2a8a35327b539082fc41e4dfa6e7bf6cf0743e311a08cb95dc3b90c5103e54a31175495c4b45bcf542d@85.239.242.163:30303",
    "enode://ff039ecd75d99a1f51f83aa408baaad070f57e98073f33b2ad90b2bc1e056ff728254e0ea8dd866528130f62697b90be7100de14b2380cd366fa5ad4c4a4a338@85.239.236.10:30303",
    "enode://4329326357b12a97e8998dccc6fea10ce9e163ae620039d6c0366477ac19b2d94a73e65f0ea9262f376e36109356467ec794ca5a05edc60f1bdde6d3716ce451@109.123.232.202:30303",
    "enode://91e59fa1b034ae35e9f4e8a99cc6621f09d74e76a6220abb6c93b29ed41a9e1fc4e5b70e2c5fc43f883cffbdcd6f4f6cbc1d23af077f28c2aecc22403355d4b1@81.0.220.137:30304",
    "enode://86cce8fb3a01c1ff6d4fca0140a9594a5a5c0e1df29622a6535994f2bdd9e18773527d14bdd8fe05b1d0c08f2464261916d79617d10465a82f7d815c985caf5e@154.53.42.5:30303",
    "enode://a1b861f902c43c033cfe849233d69f2ce0b59898770d837d93758b07c6dd775eb74ac3ef244b59c848731fd6b1e8dd914e17c93649b52b767ef50b28fe6786da@85.239.236.17:30303",
    "enode://0f579c941abffa502fcc25286c03e428054ccc40566f2c6d2cf6360be546a465e80e2498cab1d58e44b2422d618172b343ecea8288652998c2c1f6534c30db4d@85.239.236.16:30303",
    "enode://510bdb61ad4d87f84f25bfa5dd258144208da3c7a808ac30fec5f3ab2a7a8fdecc7ef03db17bb84afd116f0b5b7ac91ec224cdc3e6af55a98cfa0429bebd9cf5@209.126.11.52:30303",
    "enode://ad638c179f9f72565bd78db98aa68d3c33b3a476421faeb07e185b18fa95d5999e72c15b9811526a65c0cf27573d25dc1905a5bf09d7de634b5fc5ef1cd661de@209.126.11.108:30303",
    "enode://64c02b51bf214de34c935f9665da2abcea4a82ff77b64d9dc6ed9a1cd63fa567e4303337eec8c5da837745879236d590e44d980d87b5939c78d7532f0c56ffec@209.126.9.230:30303",
    "enode://15b545b5bf0c5994f6e5897aee195750dfb855d0c14e4f85999a9a24eb467d4587bb86b5431f367a9d11de9c188c26494841fd3de60af4fadbf41f70d9e24c35@109.123.242.198:30303",
    "enode://14602f7fff8b691b267945042bba529b3dd5063de79209a2bf92e4038325bb02606e5ce5878a8b8adf887c19983cb9fa0a037327a990db49bd60e3a7604a6bc1@209.126.2.33:30303",
    "enode://9f0004978ece1bc31af1e841a32788e37f6e8cc8f987a793652cf937cf13cf08bd7572ea9734fe913fd03cb6b5548f29d16ab809625fb5dc34024a4050a1186d@161.97.131.145:30303",
    "enode://520cba915bddbe3711b98dbf7537645ca7d2bdeef8a7fea060b0ede40d6180f7c45d0eae541878ea816fe147532493d9d1213f10846eee7e517a04068a2eb531@109.123.242.118:30303",
    "enode://780af07589e1702162979455371a7215ae79ede9b2f883f56ff8063601c005647f9b3be55f95f0cf95ec01e1351b0405fb6288589e87e25e0b34685e518a0f42@86.48.31.133:30303",
    "enode://8a313a0f971a1b90579b783d0c6f426d745b7bd7212c6730d0de793d92ebaa27ec422c4d2d95310e5559a4d79815eaef67fb0dad732d9a31ab05763a5b741e66@66.94.96.252:30303",
    "enode://fd3da177f9492a39d1e7ce036b05745512894df251399cb3ec565081cb8c6dfa1092af8fac27991e66b6af47e9cb42e02420cc89f8549de0ce513ee25ebffc3a@3.212.20.0:30303",
    "enode://97f0ca95a653e3c44d5df2674e19e9324ea4bf4d47a46b1d8560f3ed4ea328f725acec3fcfcb37eb11706cf07da669e9688b091f1543f89b2425700a68bc8876@104.248.98.78:30301",
    "enode://b72927f349f3a27b789d0ca615ffe3526f361665b496c80e7cc19dace78bd94785fdadc270054ab727dbb172d9e3113694600dd31b2558dd77ad85a869032dea@188.166.207.189:30301",
    "enode://c8f2f0643527d4efffb8cb10ef9b6da4310c5ac9f2e988a7f85363e81d42f1793f64a9aa127dbaff56b1e8011f90fe9ff57fa02a36f73220da5ff81d8b8df351@104.248.98.60:30301",
];

/// XDC Apothem testnet bootnodes (from XDPoSChain params/bootnodes.go TestnetBootnodes)
pub const XDC_APOTHEM_BOOTNODES: &[&str] = &[
    "enode://75e95709fd89a6314b0d5363226e3e46c56d98c6ddd3ec3cbdffcb65fdfedc8cbad870e2af1382b97e5986c1465cdb00e621cc01e1910f622ba20ed2359a02a0@213.136.89.186:30304",
    "enode://34ba74c6a0ef379040243e19c5f673b29155ec5928a5300f1cdfd2215983b7720d52585acb16f7199cc5abdd9ff3657305e901e097f951e35740b0a80fce3e18@185.217.126.17:30304",
    "enode://d7c070939155be296a8b254d43a0927e6c6777f1352239499fab867af455b9c671bddd5f9ae359ddcd6af9a368746e2f993416bafff2d03a4d974d888daaf020@38.242.244.116:30304",
    "enode://0ad61fd32bcc99b32f6ead959f2f3472ecd11cd5b555767983b1827240cbac25fd978b94cf79ca8423088e5dd519479a6f7f26fe43a98e0da0b4b1caa995923d@207.180.210.192:30304",
    "enode://0985cfee342bf68bc21fea7ce728018d3a5f27a43a2c79b78e9103d07ac4893960fc399603d372744dfe2020a970a1daba979210e07c1d27bf6cfc317036ae13@173.249.33.28:30304",
    "enode://4c750ba2c069e00a8bbe37e45053e04a975a4cc635f1c53506da555bc9cc137da2680b76f48a232b88f762153af83aced601ad45475576100f175c0085750822@209.145.57.76:30304",
    "enode://d31b551d02ead096d5cbb3adda68fbcfbc76e4f939a6a6fe41e1a4e1be19c6f4b1c45a7545977764267d8bc6b7d1835c0e2060045a223af8ebb81d5cd30d01de@5.189.132.151:30304",
    "enode://686d8c5b886bf29633b73e5b4f7eb73cb1afa8c11cd5d3cc79027b742eeaff62fe44a42417d18c2d96ff8de2bf2c0c73ce51a07f3d5635b232e2eece090234b6@164.68.125.57:30304",
    "enode://7325b2eca70dfb9bde340ccfb6a5076f146f2af2401fae7996044207c95c797c2be4c0d90d76183abfdf33395553d6eb05fff6259c8fbe1df884df85d59f40b0@31.220.84.216:30304",
    "enode://f8e45296452c4e3988f9398bee1e1be029993a5332bd293629397dd71cca281fd7aaa3ade4d92c63a984218a6dd7ffddcd70135cfd5b3a66e0dd124dc9c35a37@31.220.84.220:30304",
    "enode://d8d8dff11b36dd683daccbb0306be706d97838dc0239aca077ab5475cbd488f9ebafa9a4a242d87f6def31028969756060ea412621d83a4715bd9a47e0787d3d@31.220.84.222:30304",
    "enode://0d3a38063c594523dbd619033ecc6b87545b204e91aa883b789389483baca964fcc4221832ea470308e1faa56b90705be234a113d63a3f0f7347d1237b58fec2@31.220.84.224:30304",
    "enode://1f479698e303b5ee9b8d35cdc6c660486b39a3f3f4581a1ecae5464142bef3103abe8665f1e25c864decaf80ee1261c2dc6f4f0caf2a2a66708fe934a63a564c@158.220.87.132:30304",
    "enode://6dd64c63402ebe46c1043c97ce66b7de88fb220b45f7435964bbfe6af2f3d0bf4d6b4702c274231afdab7d246054f85414befbe6ed0086aa5e9d98272e931278@158.220.87.144:30304",
    "enode://587d3c6962fedf45f07c758b5d7e07fbd3570e599a69f82d3f4676012327a92644785599ceaac9a35ed4f35478bd3dfe0dd4788b4529fa05cef15ba2e611f045@84.46.248.126:30304",
    "enode://e9684ecbf96348727f21d1d2253893aa2c5815dd8d9e0e2f8e842dfd92347d1daab1c2cea3a379a66fd6bf5321945eb65cc794a10345a4e1ec0a0121b77481d3@185.209.230.34:30304",
    "enode://52744d57d65b91fa2ccc43cb5758fca34f97509b068fc1fe1daee4d905cfbae7172a1647c28583b97fc51aaf0bf23b4e47340e2e658fcd5683daaa91c8d41c5d@167.86.125.253:30304",
    "enode://09aa42d01437643d3f2a02e12e0d6e41a6951281ef80d2a332dd025d5da0d4990b9932695f91ffb0a0998cec2531dc9c0e8e0fd4a3bb0b69409ad76c02da9f4e@167.86.125.15:30304",
    "enode://017ef59b3f3734aad9277170cd08c2a3231c75a63465085584ca00ffb32daccd2dfe657b2a3539af1d45e6b24251a18f2bc1b0e31b61f57c2039af95ebda1e2c@95.111.237.15:30304",
    "enode://e3eb10d6616dc9dbe6006bafbe02fceaef60bcce66666ef357b458e91df64b33572014ea2a162873ec6a68af80a405cc0a60e8125f8ec155be7e34caa4e8aeb6@173.212.253.234:30304",
    "enode://cbba3cf7f151bf79319107d0f24ca0fed9d6bc32bd922b173e5b87174fedd1d25378cf827236f05c00ce403a68d2ba75dda28e16ca43cbe87b0231a9ad16426e@178.18.249.111:30304",
    "enode://8b9a5f0433ed2dcb7fe0e4424ae6f83158cc73a562c8c5c1733a01eb2c92c1b77ffb46dc1f4b54d8b2392d9fd985661b968d9d062ffc73ece02b58f41589527a@173.249.54.137:30304",
    "enode://38d42a90e8c00beff03dc2f759a00e2f910b5bfd7b9eaafab3f24682c5e0bd2ae7094823a1af006295922848e3e417188f90766840220f377a780c8c5afa4c47@38.242.129.33:30304",
    "enode://e9efc55e68dbc38842c5ed43c597d7550d31d2c9d7e074e14a43a9304fa2eb8a2ad0955eef1961e6c5b850ce2061479623ba2ad8ae22db944f17fd4a19a8b902@167.86.106.195:30304",
    "enode://0c5dc604acbf5f04bd69e015e89c1c015f2641f5dbe8f56c0b2dc1d03e7b7d79e049ed3cca6b0f23cfecfd32c394a53e3d3810b0c4784b92646e658e1d879bf6@84.21.171.77:30304",
    "enode://a1dd03c142c2db1a786e51250e929f2bf5edf7575f23ecfedec6da4a51e89e7ed36479fb4f40677da496364894b97ab189475fbb6c8b7ca2ecfe4b3ff3d24ca9@85.208.51.215:30304",
    "enode://94389b49ca856a91b9962ead5a562a64383b7f8fdb819b6fa22d29db984a78b89245e894b8c29facc765348399e1dc4d4a16a787f94f21df8813bc7e703db4fc@167.86.118.99:30304",
    "enode://b786080fabb1b07046359c1820db88c589c6c4a964ec8b1f1a287c12c4178dec2fbbf406187e16dc29fd69cc5e4960741471bebbfe2ae111036f66b61f16cf41@38.242.129.40:30304",
    "enode://326d2d562754cdd72e1a4b7d42de44713d97f00c4b6e7250e6896b99d331a395012fe0cc6a2d133bdd8784e02649eb490197b65244f72003fff0c829d8695cb4@167.86.83.167:30304",
    "enode://c85d71dfb2dfc5abd832ed60bc0197ecb788d0f6bd44655d870dec6002a23345790344d65a2cfc0d2c0e023a7a6f630f99b6575cf5ca57203870f1971d1fc370@167.86.83.166:30304",
];

/// Check if a chain is XDC (mainnet, testnet, net5050, devnet5551, or net5151/5152)
pub fn is_xdc_chain(chain_id: u64) -> bool {
    matches!(
        chain_id,
        XDC_MAINNET_CHAIN_ID
            | XDC_APOTHEM_CHAIN_ID
            | XDC_NET5050_CHAIN_ID
            | XDC_DEVNET5551_CHAIN_ID
            // net5151 and its clone net5152 (#247): was missing here, so a
            // net5151 node fell back to standard Ethereum bootnodes/network
            // config instead of the XDC network layer.
            | 5151
            | 5152
            // xdc-test-v2: short-epoch isolated V2 validation chain (test fixture).
            | 9595
    )
}

/// Get XDC bootnodes for a given chain.
///
/// net5050 / devnet5551 are private nets with no public bootnode records —
/// peers are configured via the `--bootnodes` CLI flag, so an empty slice is
/// correct here.
pub fn xdc_bootnodes(chain_id: u64) -> &'static [&'static str] {
    match chain_id {
        XDC_MAINNET_CHAIN_ID => XDC_MAINNET_BOOTNODES,
        XDC_APOTHEM_CHAIN_ID => XDC_APOTHEM_BOOTNODES,
        XDC_NET5050_CHAIN_ID | XDC_DEVNET5551_CHAIN_ID => &[],
        _ => &[],
    }
}

/// Parse the static enode strings for a chain into [`NodeRecord`] values.
///
/// Strings that fail to parse are skipped with a `warn!` so a single typo
/// doesn't bring the whole bootlist down — discv4 will still try the
/// remaining nodes.
fn xdc_boot_node_records(chain_id: u64) -> Vec<NodeRecord> {
    xdc_bootnodes(chain_id)
        .iter()
        .filter_map(|s| match s.parse::<NodeRecord>() {
            Ok(rec) => Some(rec),
            Err(err) => {
                warn!(target: "xdc::network", enode = s, %err, "Skipping malformed XDC bootnode");
                None
            }
        })
        .collect()
}

/// XDC Network Builder
///
/// Configures Reth's network layer for XDC:
/// - Skips EIP-2124 ForkID validation in the handshake (eth/69 + eth/70 negotiation is otherwise
///   standard)
/// - Adds XDC-specific bootnodes
/// - Switches to `NetworkMode::Work` so pre-merge block announcements aren't treated as a
///   subprotocol violation
/// - Installs [`XdcBlockImport`] to forward `NewBlock`/`NewBlockHashes` heads to the FCU feeder
///
/// The optional `new_heads_tx` is wired from `bin/xdc-reth/src/main.rs` so
/// the channel is shared with [`crate::fcu_feeder::XdcFcuFeeder`]. When
/// `None` (e.g. non-XDC chains or callers that don't need the bridge) the
/// default `ProofOfStakeBlockImport` is left in place.
#[derive(Debug, Default, Clone)]
pub struct XdcNetworkBuilder {
    new_heads_tx: Option<Sender<crate::fcu_feeder::XdcSyncTip>>,
}

impl XdcNetworkBuilder {
    /// Construct a builder that forwards peer block announcements into
    /// `new_heads_tx`. The receiving end is owned by `XdcFcuFeeder`.
    pub fn with_new_heads_sender(new_heads_tx: Sender<crate::fcu_feeder::XdcSyncTip>) -> Self {
        Self { new_heads_tx: Some(new_heads_tx) }
    }
}

impl<N, Pool> RethNetworkBuilder<N, Pool> for XdcNetworkBuilder
where
    N: FullNodeTypes<
        Types: reth_node_api::NodeTypes<
            ChainSpec: EthereumHardforks + reth_chainspec::Hardforks,
            // M16m: pin Primitives to XdcPrimitives so the compiler can unify
            // `XdcNewBlock::Block = XdcBlock` with `PrimitivesTy<N::Types>::Block`.
            // `XdcNetworkBuilder` is only ever constructed for XDC chains
            // (chain 50 / 51); the bound is tight but correct.
            Primitives = reth_xdc_primitives::XdcPrimitives,
        >,
    >,
    Pool:
        TransactionPool<Transaction: PoolTransaction<Consensus = TxTy<N::Types>>> + Unpin + 'static,
{
    // M16m: Bind `NewBlockPayload = XdcNewBlock` so the network stack decodes
    // opcode-0x07 frames with XDC's 18-field header (validators / validator /
    // penalties) instead of the 15-field Ethereum header decoder that was
    // silently aborting sessions before this fix.
    type Network = NetworkHandle<
        BasicNetworkPrimitives<
            reth_node_api::PrimitivesTy<N::Types>,
            reth_transaction_pool::PoolPooledTx<Pool>,
            XdcNewBlock,
        >,
    >;

    async fn build_network(
        self,
        ctx: &BuilderContext<N>,
        pool: Pool,
    ) -> eyre::Result<Self::Network> {
        let chain_id = ctx.chain_spec().chain().id();

        // Issue #12: `is_xdc_chain(chain_id)` alone is a fixed allowlist (50,
        // 51, 5050, 5151, 5152, 5551, 9595) that silently fell back to
        // vanilla Ethereum bootnodes/discovery for ANY other custom or dev
        // chain id (0 peers, `--trusted-peers` ignored) — even though
        // `xdpos_config_for_chain` and the genesis-file hardfork selector
        // already treat unregistered chain ids as valid private XDPoS nets.
        // geth has no such allowlist at all: `IsXDC()` (go-ethereum
        // `core/genesis_xdc.go`) just checks `config.XDPoS != nil`. Mirror
        // that here — recognise the chain as XDC if EITHER it's on the
        // allowlist OR its genesis declares an `XDPoS` config section, so a
        // fresh devnet genesis gets full XDC network treatment (bootnodes,
        // discv4 seeding, XdcHandshake, XdcBlockImport/FCU-feeder wiring)
        // without needing a code change first.
        let is_xdc =
            reth_chainspec::xdc::is_xdc_chain_spec(chain_id, ctx.chain_spec().genesis());

        info!(target: "xdc::network", chain_id, is_xdc, "Building XDC network layer");

        // Non-XDPoS chains: keep the default convenience path.
        if !is_xdc {
            warn!(
                target: "xdc::network",
                chain_id,
                "XdcNetworkBuilder used for non-XDC chain (no XDPoS config in genesis) — \
                 falling back to standard Ethereum bootnodes"
            );
            let network_builder = ctx.network_builder().await?;
            return Ok(ctx.start_network(network_builder, pool));
        }

        // XDC chains (50, 51). `ChainSpec::bootnodes()` (`crates/chainspec/src/spec.rs:782`)
        // only knows about reth's `NamedChain` variants, so it returns `None` for 50/51
        // and the default `network_builder()` would start discv4 with zero bootnodes —
        // empirically that finds 0 XDC peers (see `docs/port/M5B_SEAM_AUDIT.md` Sec 2).
        //
        // Override at the NetworkConfigBuilder seam per `examples/bsc-p2p/src/main.rs:55-70`:
        // inject the static enode list both as `boot_nodes` (for the peer manager) and
        // as `discovery(... .add_boot_nodes(...))` (so discv4's bootstrap loop seeds them).
        // Keeps chain 50/51 decoupled from `NamedChain`.
        // For well-known XDC chains (50, 51, 5050, 5551) use the hardcoded bootnodes.
        // For custom/devnet chain IDs (e.g. 8669409671), the hardcoded list is empty
        // so we must preserve any bootnodes the user supplied via --bootnodes CLI.
        let mut boot_nodes = xdc_boot_node_records(chain_id);
        if boot_nodes.is_empty() {
            // Custom chain: preserve CLI-supplied bootnodes from the default builder.
            // Explicitly annotate the NetworkPrimitives type to avoid E0283.
            let default_builder: NetworkConfigBuilder<
                BasicNetworkPrimitives<
                    reth_node_api::PrimitivesTy<N::Types>,
                    reth_transaction_pool::PoolPooledTx<Pool>,
                    XdcNewBlock,
                >,
            > = ctx.network_config_builder()?;
            boot_nodes = default_builder
                .boot_nodes_iter()
                .filter_map(|n| n.resolve_blocking().ok())
                .collect();
            if !boot_nodes.is_empty() {
                info!(
                    target: "xdc::network",
                    chain_id,
                    num_bootnodes = boot_nodes.len(),
                    "Using CLI-supplied bootnodes for custom XDC chain"
                );
            }
        }
        info!(
            target: "xdc::network",
            chain_id,
            num_bootnodes = boot_nodes.len(),
            "Injecting XDC bootnodes into discv4"
        );

        let mut discv4 = Discv4ConfigBuilder::default();
        discv4.add_boot_nodes(boot_nodes.clone());

        // Override the default `EthHandshake` with `XdcHandshake`, which performs
        // an Ethereum-compatible status exchange but skips EIP-2124 ForkID
        // validation. Canonical XDC peers don't emit a ForkID we can validate
        // against — the upstream `EthHandshake` unconditionally calls
        // `fork_filter.validate(...)` and disconnects on any mismatch, which
        // is why PR-1 saw 0 sessions established despite the bootnode
        // injection completing successfully. The rest of the negotiation
        // (eth/69, optionally eth/70) is the standard reth flow.
        // Pattern: `examples/bsc-p2p/src/main.rs:62`. Probe Q1 in
        // `docs/port/M5B_SEAM_AUDIT.md` confirmed xdc-wire has no
        // `IntoRlpxSubProtocol` impl, so the eth_rlpx_handshake fallback is the
        // M5b-scope unblock; a real xdpos/100 sub-protocol is deferred to M5c.
        //
        // `.with_pow()` flips `NetworkMode` from the post-merge default
        // (`Stake`) to `Work`. XDC is genuinely a pre-merge PoA chain, so
        // peers do broadcast `NewBlock` / `NewBlockHashes`; without this
        // call `NetworkManager::within_pow_or_disconnect`
        // (`crates/net/network/src/manager.rs:629-642`) would disconnect any
        // peer who announces a block. Documented as the first of the four
        // sync-trigger fixes in Opus #5's verdict.
        let mut network_config_builder = ctx
            .network_config_builder()?
            .boot_nodes(boot_nodes)
            .discovery(discv4)
            .eth_rlpx_handshake(Arc::new(XdcHandshake::default()))
            .with_pow();

        // M5f: Explicitly advertise eth/66 through eth/70 in the Hello frame.
        //
        // Default `HelloMessageBuilder::build()` (`crates/net/eth-wire/src/hello.rs:207-209`)
        // populates capabilities from `EthVersion::ALL_VERSIONS`, which today is
        // `[Eth69, Eth68, Eth67, Eth66]` — Eth70 is NOT in the default set even though
        // reth supports it (`crates/net/eth-wire-types/src/version.rs:41`). go-XDC peers
        // advertise `[XDPOS2 (eth/100), eth/70, eth/69]` (see XDCIndia/go-ethereum
        // `eth/protocols/eth/protocol.go:45`). The eth subprotocol can negotiate down to
        // eth/69 with the default Hello, but the post-Hello session has been observed to
        // terminate within ~4 s, suggesting peers prefer eth/70 and the asymmetric
        // capability advertisement is causing the session to be torn down. Force a Hello
        // that includes eth/70 so the negotiation lands on eth/70 (preferred by go-XDC)
        // with eth/66-69 retained as fallback for any older peers.
        //
        // M16l: advertise eth/100 (XDPOS2) FIRST so XDC peers prefer it over the upstream
        // ETH/* family. Canonical comment at go-ethereum eth/protocols/eth/protocol.go:44-45
        // reads "XDPOS2 is offered first so XDC peers prefer it over the upstream ETH/*
        // family". eth/100 uses 229 message codes (protocolLengths[XDPOS2] = 229).
        // eth/63 stays — it is the peer-list shibboleth for legacy XDC fleet nodes
        // (XDPoSChain v2.7.0 and older) that only offer {eth/62, eth/63, eth/100}.
        network_config_builder = network_config_builder.apply(|builder| {
            let peer_id = builder.get_peer_id();
            let hello = HelloMessageWithProtocols::builder(peer_id)
                // M16l: Eth100/XDPOS2 advertised first — highest priority for XDC peers.
                .protocol(Protocol::eth(EthVersion::Eth100))
                .protocol(Protocol::eth(EthVersion::Eth70))
                .protocol(Protocol::eth(EthVersion::Eth69))
                .protocol(Protocol::eth(EthVersion::Eth68))
                .protocol(Protocol::eth(EthVersion::Eth67))
                .protocol(Protocol::eth(EthVersion::Eth66))
                // M16k: advertise eth/63 so we can peer with XDC mainnet legacy nodes
                // that only offer {eth/62, eth/63, eth/100} and won't peer with reth's
                // eth/66-70 (no overlap → UselessPeer disconnect). EthVersion::Eth63
                // was added to the enum specifically for this. eth/63 uses 17 messages
                // (0x00..=0x10); Protocol::eth() computes that from EthMessageID::max().
                // See go-ethereum eth/protocols/eth/protocol.go for the reference.
                .protocol(Protocol::eth(EthVersion::Eth63))
                .build();
            builder.hello_message(hello)
        });

        // Install `XdcBlockImport` when the bin crate has handed us a
        // sender. The default `ProofOfStakeBlockImport` no-ops every
        // announcement (`crates/net/network/src/import.rs:89-97`) so without
        // this the engine never learns peer heads even with `.with_pow()`.
        //
        // #131 fix-B: also wire a peer-height update channel so that when a
        // peer pushes a NewBlock (the only height signal in a 2-reth-only
        // devnet with no BFT votes), the peer's best_number is updated via
        // xdc_update_peer_height and the sync driver can route to it.
        // The channel sender goes into XdcBlockImport; the receiver is
        // consumed AFTER start_network (below) when the NetworkHandle exists.
        let peer_height_rx_slot: std::sync::Mutex<
            Option<tokio::sync::mpsc::Receiver<(reth_network_peers::PeerId, u64)>>,
        > = std::sync::Mutex::new(None);

        if let Some(new_heads_tx) = self.new_heads_tx.clone() {
            // Create the peer-height channel before the NetworkHandle exists.
            let (ph_tx, ph_rx) =
                tokio::sync::mpsc::channel::<(reth_network_peers::PeerId, u64)>(256);
            *peer_height_rx_slot.lock().unwrap() = Some(ph_rx);

            let importer = XdcBlockImport::new(new_heads_tx).with_peer_height_update(
                ph_tx,
                // Plain function pointer: extract number from XdcNewBlock.
                // SAFETY: B is always XdcNewBlock in production; the fn ptr
                // is only called when both peer_height_tx and height_extractor are Some.
                |b: &XdcNewBlock| b.block.header.number,
            );
            network_config_builder =
                network_config_builder.block_import(Box::new(importer));
            info!(
                target: "xdc::network",
                chain_id,
                "XdcBlockImport installed — peer block announcements will reach the FCU feeder \
                 (peer-height update wired for 2-reth devnet bootstrap, #131 fix-B)"
            );
        } else {
            warn!(
                target: "xdc::network",
                chain_id,
                "no new_heads sender supplied; XDC will rely on canonical_state_stream only \
                 and may never advance past genesis if no peer FCU bridge runs"
            );
        }

        let network_config = ctx.build_network_config(network_config_builder);
        let network_builder = NetworkManager::builder(network_config).await?;

        info!(
            target: "xdc::network",
            chain_id,
            "XDC bootnodes wired + xdc-wire handshake registered \
             (ForkID validation skipped; Hello advertises eth/100/XDPOS2 first, \
              then eth/66-eth/70 and eth/63 for legacy XDC fleet compatibility)"
        );

        let handle = ctx.start_network(network_builder, pool);

        // #131 fix-B: now that the handle exists, spawn the peer-height consumer
        // that drains the channel and calls xdc_update_peer_height.
        if let Some(ph_rx) = peer_height_rx_slot.into_inner().unwrap() {
            let handle_for_height = handle.clone();
            tokio::spawn(async move {
                crate::block_import::drain_peer_height_updates(handle_for_height, ph_rx).await;
            });
            debug!(
                target: "xdc::network",
                chain_id,
                "peer-height update task spawned (#131 fix-B)"
            );
        }

        // ── Wire the live BFT transport (roadmap PR6) ──────────────────────
        //
        // Connect the orphaned V2 engine to the network: install the inbound
        // listener (manager forwards 0xe0/0xe1/0xe2 frames here), wire the
        // engine's egress channel (`set_broadcast_sender` — previously NEVER
        // called, so `broadcast_bft` was a permanent no-op), and spawn the
        // dispatcher that decodes+routes inbound and fans out egress.
        if let Some(consensus) = crate::XDPOS_CONSENSUS_GLOBAL.get() {
            if let Some(v2_engine) = consensus.v2_engine_arc() {
                let (in_tx, in_rx) = tokio::sync::mpsc::unbounded_channel();
                handle.set_bft_listener(in_tx);
                let egress_rx = crate::bft_dispatch::install_egress_channel(&v2_engine);

                // Chain-height closure for the maxBlockDist distance guard.
                let provider = ctx.provider().clone();
                let chain_height: crate::bft_dispatch::ChainHeightFn = Arc::new(move || {
                    use reth_storage_api::BlockNumReader;
                    provider.best_block_number().unwrap_or(0)
                });

                crate::bft_dispatch::spawn(
                    v2_engine,
                    handle.clone(),
                    in_rx,
                    egress_rx,
                    chain_height,
                );
                info!(
                    target: "xdc::network",
                    chain_id,
                    "BFT p2p transport wired: inbound 0xe0/0xe1/0xe2 → engine, egress RLP fan-out live (PR6)"
                );
            } else {
                info!(
                    target: "xdc::network",
                    chain_id,
                    "no V2 engine for this chain — BFT dispatcher not spawned (V1-only)"
                );
            }
        } else {
            warn!(
                target: "xdc::network",
                chain_id,
                "XDPOS consensus singleton not yet initialised at network build — BFT transport NOT wired"
            );
        }

        Ok(handle)
    }
}

/// XDC-aware handshake logic
///
/// Helpers for code paths that need to know whether a given chain is XDC.
/// The actual handshake lives in `reth_xdc_wire::XdcHandshake`, installed
/// via `eth_rlpx_handshake(...)` above. ForkID validation is skipped for
/// XDC chains; the eth subprotocol version is negotiated normally (eth/69
/// and optionally eth/70 if both peers advertise it).
pub mod handshake {
    use super::*;

    /// Check if ForkID validation should be skipped for this chain
    pub fn should_skip_forkid_validation(chain_id: u64) -> bool {
        is_xdc_chain(chain_id)
    }

    /// Reports the minimum eth subprotocol version we'll accept for a chain.
    ///
    /// For XDC we pin the floor at Eth66 (the lowest reth-supported
    /// version); actual session negotiation walks up to Eth69 / Eth70 when
    /// the peer offers it. Standard Ethereum stays at the Eth68 floor.
    pub fn protocol_version_for_chain(chain_id: u64) -> EthVersion {
        if is_xdc_chain(chain_id) {
            EthVersion::Eth66
        } else {
            EthVersion::Eth68
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_is_xdc_chain() {
        assert!(is_xdc_chain(50));
        assert!(is_xdc_chain(51));
        assert!(!is_xdc_chain(1));
        assert!(!is_xdc_chain(137));
    }

    #[test]
    fn test_xdc_bootnodes() {
        let mainnet_nodes = xdc_bootnodes(50);
        assert_eq!(mainnet_nodes.len(), 33);

        let testnet_nodes = xdc_bootnodes(51);
        assert_eq!(testnet_nodes.len(), 30);

        let eth_nodes = xdc_bootnodes(1);
        assert!(eth_nodes.is_empty());
    }

    #[test]
    fn test_xdc_boot_node_records_parse_all() {
        // Every static enode in the list must parse — silent drops would
        // shrink the bootlist and could leave discv4 with zero nodes.
        let mainnet = xdc_boot_node_records(XDC_MAINNET_CHAIN_ID);
        assert_eq!(mainnet.len(), XDC_MAINNET_BOOTNODES.len());

        let apothem = xdc_boot_node_records(XDC_APOTHEM_CHAIN_ID);
        assert_eq!(apothem.len(), XDC_APOTHEM_BOOTNODES.len());

        assert!(xdc_boot_node_records(1).is_empty());
    }

    #[test]
    fn test_protocol_version() {
        assert_eq!(handshake::protocol_version_for_chain(50), EthVersion::Eth66);
        assert_eq!(handshake::protocol_version_for_chain(51), EthVersion::Eth66);
        assert_eq!(handshake::protocol_version_for_chain(1), EthVersion::Eth68);
    }

    #[test]
    fn test_should_skip_forkid() {
        assert!(handshake::should_skip_forkid_validation(50));
        assert!(handshake::should_skip_forkid_validation(51));
        assert!(!handshake::should_skip_forkid_validation(1));
    }
}
