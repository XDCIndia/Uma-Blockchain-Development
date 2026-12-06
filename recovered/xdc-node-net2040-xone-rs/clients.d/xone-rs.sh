#!/usr/bin/env bash
# =============================================================================
#  XDC xone-rs client fragment  —  sourced by one.sh   (xOneRS v0.2.0, Rust)
#  Modes: snap (default, --syncmode snap) | full.  Chains: --network apothem|mainnet|net2040|devnet; private: --override.genesis <file> --networkid N --chainspec <forks file>
#  The node key is always passed (--keystore <file> --password <file> --miner.etherbase); block production needs --mine, set only by --validator.
#  Snap needs two peers that agree on the epoch-switch header, or a pins file (XDC_SNAP_PINS=<file>: '<number> <0xhash>' per line).
#  Snap needs at least one peer that serves snap/1 (geth-XDC v1.17+, xone-rs). The 0x88 gap state comes from xOne peers, from the pivot
#  state walked back (v0.2.6+), or from an archive RPC that serves eth_getProof (--gap-rpc URL or XDC_GAP_RPC, optional).
#  Release build refuses block production on mainnet (chain 50).
#  mainnet / apothem snap: most public peers speak eth/100 only and serve no snap/1, so a new datadir gets <datadir>/static-nodes.json with
#  the snap/1 nodes run by XDCIndia (snap-mainnet.xdc.dev: xOne, with the 0x88 gap window; snap-apothem.xdc.dev: geth-XDC), by DNS name
#  (xone-rs resolves it at each dial, so the
#  name can move to another host without a one.sh change). They are dialed again until a slot opens.
#  Override with XONE_MAINNET_SNAP_PEERS / XONE_APOTHEM_SNAP_PEERS=<enode,...> (empty: none). An existing static-nodes.json is not changed.
#  mainnet / apothem: --state.disk (state in MDBX, not RAM; the memory state of mainnet passed 51 GB RSS) on a new datadir,
#  when the binary has the flag. A datadir that already holds xone tables without the marker <datadir>/.xone-state-disk keeps its mode.
# =============================================================================
client_sync_estimate(){ echo "snap: about a minute on net2040, 10-30 min on apothem/mainnet once a snap/1 peer is connected; full: days on apothem/mainnet, hours on net2040"; }
client_requirements(){
  :
  return 0
}
client_start_args(){
  local _d="${DATADIR:-$DIR/data}" _net _sync="snap" _gap="" _key _bn="" _name="xone-rs-${1}-${HOST:-xdcnode}"
  local _xone_snap_peers="enode://7c85aec14c29134878b883c9b08328fc67b5d242f397c03c758a9a919acb6d2625b1eda37189579e5ef197843da55a28ffe1b0028e0264928b13c486f239145d@snap-mainnet.xdc.dev:30382,enode://a9f23f800ccd7fdcd2d2ad1c18e006ba90caef4303ed6a400b835c186dcb9fe601adb3eaa817c1bc3ed240ac7cfab3c1fc8395c49dce7e4021b373621656cf94@snap-mainnet.xdc.dev:30384,enode://60b013e02047922ce08355307541fff996cf3725613e04f112bef5195701bc7561cf377dfd71911b931fa1dd38547174ca34ab78980e0136ad3810df509796d7@snap-mainnet.xdc.dev:30340"
  local _xone_apothem_snap_peers="enode://10f3cfe53b64b93aab58250295173f4192dbb15b66ea1be974e5aa12b56a7abe3049e8328856f3867884d2942ba0ecc35c29cd4bbd9a01ace193fb892e8cce33@snap-apothem.xdc.dev:30950"
  case "$1" in apothem|mainnet|devnet) _net="--network $1" ;; net2040) _net="--network net2040" ;; *) _net="--override.genesis \"$GENESIS_FILE\" --networkid $NETID --chainspec \"$CHAINSPEC_ARG\"" ;; esac
  [ "$2" = "full" ] && _sync="full"
  [ "$_sync" = snap ] && [ -n "${GAP_RPC:-}" ] && "$DIR/xone-rs" --help 2>&1 | grep -q 'snap\.gap-rpc' && _gap="--snap.gap-rpc \"$GAP_RPC\""
  case "$1" in mainnet|apothem)
    if "$DIR/xone-rs" --help 2>&1 | grep -q -- '--state\.disk'; then
      if [ -f "$_d/.xone-state-disk" ] || [ -z "$(ls -A "$_d/xone" 2>/dev/null)" ]; then
        _gap="$_gap --state.disk"; [ "${DRY:-0}" = 1 ] || : > "$_d/.xone-state-disk"
      fi
    fi ;;
  esac
  local _sp=""
  case "$1" in mainnet) _sp="${XONE_MAINNET_SNAP_PEERS-$_xone_snap_peers}" ;; apothem) _sp="${XONE_APOTHEM_SNAP_PEERS-$_xone_apothem_snap_peers}" ;; esac
  if [ "$_sync" = snap ] && [ "${DRY:-0}" != 1 ] && [ ! -f "$_d/static-nodes.json" ] && [ -n "$_sp" ]; then
    mkdir -p "$_d"
    printf '%s' "$_sp" | tr ',' '\n' | awk 'NF{printf "%s\"%s\"", (n++ ? ",\n  " : "[\n  "), $0} END{if (n) print "\n]"}' > "$_d/static-nodes.json"
  fi
  [ "$_sync" = snap ] && [ -n "${XDC_SNAP_PINS:-}" ] && _gap="$_gap --snap.pins \"$XDC_SNAP_PINS\""
  # the release builds refuse --keystore on public chains they cannot mine on, so the key file is passed only where it is accepted
  _key="--keystore \"$KS_FILE\" --password \"$PW_FILE\" --miner.etherbase $COINBASE"
  if [ "${VALIDATOR:-0}" = 1 ]; then _key="--mine $_key"
  else case "$1" in mainnet) _key="--miner.etherbase $COINBASE" ;; esac; fi
  [ -n "${BOOT:-}" ] && _bn="--bootnodes \"$BOOT\""
  printf '%s' "$_net --syncmode $_sync $_gap $_key --datadir \"$_d\" --port ${P2P_PORT:-30366} $_bn --maxpeers ${MAXPEERS:-50} \
--http --http.addr 127.0.0.1 --http.port ${RPC_PORT:-8625} --http.api eth,net,web3,XDPoS \
--ws --ws.addr 127.0.0.1 --ws.port ${WS_PORT:-8626} --identity \"$_name\" \
--ethstats \"${NODE_NAME}:${STATS_SECRET}@stats.xdcindia.com:443\""
}
client_rpc_port(){ echo "${RPC_PORT:-8625}"; }
