#!/usr/bin/env bash
#
# P2PeeR 家庭节点一键安装脚本
# 在需要远程访问的设备上执行
#
# 用法:
#   ./install-node.sh <server-ip> <turn-password> [node-id] [share-dir]
#
# 示例:
#   ./install-node.sh 49.232.132.184 mySecretPass123 home-living-room /home/z/p2peer-share
#
set -euo pipefail

SERVER_IP="${1:?用法: $0 <server-ip> <turn-password> [node-id] [share-dir]}"
TURN_PASSWORD="${2:?用法: $0 <server-ip> <turn-password> [node-id] [share-dir]}"
NODE_ID="${3:-home-node-$(hostname)}"
SHARE_DIR="${4:-${HOME}/p2peer-share}"
TURN_USERNAME="p2peer"

echo "================================================"
echo "  P2PeeR 家庭节点安装"
echo "  节点ID:   ${NODE_ID}"
echo "  服务器IP: ${SERVER_IP}"
echo "  共享目录: ${SHARE_DIR}"
echo "================================================"
echo ""

# 确定脚本所在目录（release 包根目录）
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RELEASE_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

NODE_DIR="${HOME}/services/p2peer-node"

# 创建目录结构
echo "[1/5] 创建服务目录..."
mkdir -p "${NODE_DIR}/current" "${NODE_DIR}/config" "${SHARE_DIR}"

# 安装二进制
echo "[2/5] 安装二进制文件..."
install -m 755 "${RELEASE_DIR}/bin/p2peer-node" "${NODE_DIR}/current/p2peer-node"

# 生成配置文件
echo "[3/5] 生成配置文件..."
cat > "${NODE_DIR}/config/home-node.yaml" << CFGEOF
node:
  id: "${NODE_ID}"
  name: "${NODE_ID}"
  runtime: "linux"

control_plane:
  base_url: "http://${SERVER_IP}:18080"

share:
  name: "P2PeeR 共享目录"
  root: "${SHARE_DIR}"

webrtc:
  ice_servers:
    - "stun:${SERVER_IP}:3478"
    - "turn:${SERVER_IP}:3479?transport=udp"
    - "turn:${SERVER_IP}:3479?transport=tcp"
  turn_username: "${TURN_USERNAME}"
  turn_credential: "${TURN_PASSWORD}"
CFGEOF
chmod 600 "${NODE_DIR}/config/home-node.yaml"

# 创建 systemd 服务
echo "[4/5] 安装 systemd 服务..."
mkdir -p "${HOME}/.config/systemd/user"
cat > "${HOME}/.config/systemd/user/p2peer-node.service" << SVCEOF
[Unit]
Description=P2PeeR Home Node
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
WorkingDirectory=${NODE_DIR}/current
ExecStart=${NODE_DIR}/current/p2peer-node -config ${NODE_DIR}/config/home-node.yaml
Restart=on-failure
RestartSec=3s
NoNewPrivileges=true
PrivateTmp=true
UMask=0077
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=default.target
SVCEOF

systemctl --user daemon-reload

# 启动服务
echo "[5/5] 启动服务..."
systemctl --user enable p2peer-node
systemctl --user restart p2peer-node

sleep 2

echo ""
echo "================================================"
echo "  安装完成！"
echo "================================================"
echo ""
echo "服务状态:"
systemctl --user is-active p2peer-node
echo ""
echo "节点配置:"
echo "  节点ID:     ${NODE_ID}"
echo "  控制面:     http://${SERVER_IP}:18080"
echo "  共享目录:   ${SHARE_DIR}"
echo ""
echo "查看日志:"
echo "  journalctl --user -u p2peer-node -f"
echo ""
echo "修改配置后重启:"
echo "  systemctl --user restart p2peer-node"
