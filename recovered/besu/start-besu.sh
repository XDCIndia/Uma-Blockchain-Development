#!/bin/bash
cd ~/projects/ItWorksinMyLocal

# besu with static nodes
bin/besu/Linux-x86_64/besu \
  --data-path=nodes/8-besu \
  --genesis-file=genesis/genesis.json \
  --bootnodes="enode://ec569f5d52cefee5c5405a0c5db720dc7061f3085e0682dd8321413430ddda6a177b85db75b0daf83d2e68760ba3f5beb4ba9e333e7d52072fba4d39b05a0451@172.20.148.189:30401" \
  --p2p-port=30418 \
  --rpc-http-port=8618 \
  --rpc-http-enabled \
  --rpc-http-api=ETH,NET,WEB3,ADMIN,DEBUG \
  --network-id=20250 \
  --sync-min-peers=1 \
  --max-peers=50 > nodes/mixed-logs/node8-besu.log 2>&1 &

echo "besu: $!"
sleep 15
grep -iE "peer|sync|connect|static" nodes/mixed-logs/node8-besu.log | tail -15