#!/usr/bin/env bash
#
# P2PeeR 服务器端一键安装脚本
# 在公网服务器上执行，安装控制面 + STUN + TURN 三个服务
#
# 用法:
#   ./install-server.sh <server-ip> [turn-password]
#
# 示例:
#   ./install-server.sh 49.232.132.184 mySecretPass123
#
set -euo pipefail

SERVER_IP="${1:?用法: $0 <server-ip> [turn-password]}"
TURN_PASSWORD="${2:-$(openssl rand -base64 18)}"
JWT_SECRET="$(openssl rand -hex 32)"
TURN_USERNAME="p2peer"
TURN_REALM="p2peer"
REALM="${TURN_REALM}"

echo "================================================"
echo "  P2PeeR 服务器端安装"
echo "  服务器IP: ${SERVER_IP}"
echo "  TURN用户: ${TURN_USERNAME}"
echo "  TURN密码: ${TURN_PASSWORD}"
echo "  JWT密钥: ${JWT_SECRET}"
echo "================================================"
echo ""

# 确定脚本所在目录（release 包根目录）
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RELEASE_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

BINS_DIR="${HOME}/services"
CONTROL_DIR="${BINS_DIR}/p2peer-control"
STUN_DIR="${BINS_DIR}/p2peer-stun"
TURN_DIR="${BINS_DIR}/p2peer-turn"

# 创建目录结构
echo "[1/6] 创建服务目录..."
mkdir -p "${CONTROL_DIR}/current" "${CONTROL_DIR}/config"
mkdir -p "${STUN_DIR}/current"
mkdir -p "${TURN_DIR}/current" "${TURN_DIR}/config"
mkdir -p "${HOME}/.config/systemd/user"

# 安装二进制
echo "[2/6] 安装二进制文件..."
install -m 755 "${RELEASE_DIR}/bin/p2peer-control" "${CONTROL_DIR}/current/p2peer-control"
install -m 755 "${RELEASE_DIR}/bin/p2peer-stun" "${STUN_DIR}/current/p2peer-stun"
install -m 755 "${RELEASE_DIR}/bin/p2peer-turn" "${TURN_DIR}/current/p2peer-turn"

# 生成配置文件
echo "[3/6] 生成配置文件..."
cat > "${CONTROL_DIR}/config/control-plane.yaml" << CFGEOF
http:
  addr: ":18080"
jwt:
  secret: "${JWT_SECRET}"
auth:
  users_file: "${CONTROL_DIR}/config/users.json"
CFGEOF
touch "${CONTROL_DIR}/config/users.json"
chmod 600 "${CONTROL_DIR}/config/users.json"

cat > "${TURN_DIR}/config/turn.env" << CFGEOF
P2PEER_TURN_USERNAME=${TURN_USERNAME}
P2PEER_TURN_PASSWORD=${TURN_PASSWORD}
CFGEOF
chmod 600 "${TURN_DIR}/config/turn.env"

# 安装 systemd 服务
echo "[4/6] 安装 systemd 服务..."
# 控制面服务（使用变量替换公网IP）
sed "s|YOUR_SERVER_IP|${SERVER_IP}|g" "${RELEASE_DIR}/systemd/p2peer-control.service" \
  > "${HOME}/.config/systemd/user/p2peer-control.service"
cp "${RELEASE_DIR}/systemd/p2peer-stun.service" \
  "${HOME}/.config/systemd/user/p2peer-stun.service"
# TURN 服务（替换公网IP和端口范围）
sed "s|49.232.132.184|${SERVER_IP}|g" "${RELEASE_DIR}/systemd/p2peer-turn.service" \
  > "${HOME}/.config/systemd/user/p2peer-turn.service"

systemctl --user daemon-reload

# 创建共享目录
echo "[5/6] 创建工作目录..."
mkdir -p "${HOME}/p2peer-share"

# 启动服务
echo "[6/6] 启动服务..."
systemctl --user enable p2peer-control p2peer-stun p2peer-turn
systemctl --user restart p2peer-control p2peer-stun p2peer-turn

# 等待服务就绪
sleep 2

echo ""
echo "================================================"
echo "  安装完成！"
echo "================================================"
echo ""
echo "服务状态:"
systemctl --user is-active p2peer-control p2peer-stun p2peer-turn
echo ""
echo "请记录以下信息（节点配置需要）:"
echo "  控制面地址: http://${SERVER_IP}:18080"
echo "  STUN地址:   stun:${SERVER_IP}:3478"
echo "  TURN地址:   turn:${SERVER_IP}:3479"
echo "  TURN用户:   ${TURN_USERNAME}"
echo "  TURN密码:   ${TURN_PASSWORD}"
echo "  JWT密钥:    ${JWT_SECRET}"
echo ""
echo "防火墙需放行端口:"
echo "  TCP 18080  (控制面 HTTP)"
echo "  UDP 3478   (STUN)"
echo "  UDP/TCP 3479 (TURN)"
echo "  UDP 49160-49200 (TURN 中继端口段)"
echo ""
echo "查看日志:"
echo "  journalctl --user -u p2peer-control -f"
echo "  journalctl --user -u p2peer-stun -f"
echo "  journalctl --user -u p2peer-turn -f"
