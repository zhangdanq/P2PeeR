#!/usr/bin/env bash
#
# P2PeeR 发布构建脚本
# 一键交叉编译所有组件并打包为可部署的发行包
#
# 用法:
#   ./scripts/build-release.sh [version]
#
# 默认版本号取 git tag 或 git short SHA
#
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${REPO_DIR}"

VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
GO_LDFLAGS="-w -s -X main.version=${VERSION}"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="${GO_LDFLAGS} -X main.buildDate=${BUILD_DATE}"

# 目标平台
SERVER_OS="linux"
SERVER_ARCH="amd64"
DESKTOP_OS="darwin"
DESKTOP_ARCH="arm64"

DIST_DIR="${REPO_DIR}/dist"
RELEASE_DIR="${DIST_DIR}/release"
STAGING="${DIST_DIR}/staging"

echo "================================================"
echo "  P2PeeR Release Build"
echo "  Version: ${VERSION}"
echo "  Date:    ${BUILD_DATE}"
echo "================================================"
echo ""

# 清理旧产物
rm -rf "${STAGING}" "${RELEASE_DIR}"
mkdir -p "${STAGING}" "${RELEASE_DIR}"

export GOCACHE="${GOCACHE:-/tmp/p2peer-go-cache}"

# ─── 1. 构建服务器端二进制 (linux/amd64) ──────────────────
echo "[1/4] 构建服务器端二进制 (linux/${SERVER_ARCH})..."

SERVER_BIN_DIR="${STAGING}/p2peer-server-linux-${SERVER_ARCH}/bin"
mkdir -p "${SERVER_BIN_DIR}"

# 目录名:二进制名 映射
build_server_component() {
    local dir_name="$1"
    local bin_name="$2"
    local src="./apps/${dir_name}/cmd/${bin_name}"
    local out="${SERVER_BIN_DIR}/${bin_name}"
    echo "  → ${bin_name}"
    CGO_ENABLED=0 GOOS=${SERVER_OS} GOARCH=${SERVER_ARCH} \
        go build -buildvcs=false -trimpath \
        -ldflags "${LDFLAGS}" \
        -o "${out}" \
        "${src}"
}

build_server_component "controlplane" "p2peer-control"
build_server_component "stun" "p2peer-stun"
build_server_component "turn" "p2peer-turn"

# 打包服务器端配置和脚本
SERVER_PKG="${STAGING}/p2peer-server-linux-${SERVER_ARCH}"
mkdir -p "${SERVER_PKG}/config"
	cp deploy/config/control-plane.example.yaml "${SERVER_PKG}/config/"
	cp deploy/config/turn.env.example "${SERVER_PKG}/config/"
cp -r deploy/systemd "${SERVER_PKG}/systemd"
cp deploy/scripts/install-server.sh "${SERVER_PKG}/install.sh"
chmod +x "${SERVER_PKG}/install.sh"

cat > "${SERVER_PKG}/README.md" << 'EOF'
# P2PeeR 服务器端

## 快速安装

```bash
# 在公网服务器上执行
./install.sh <服务器公网IP> [TURN密码]

# 示例
./install.sh 49.232.132.184 mySecretPass123
```

安装脚本会自动：
1. 安装控制面、STUN、TURN 三个二进制到 ~/services/
2. 生成配置文件（含随机 JWT 密钥）
3. 注册并启动 systemd 用户服务
4. 输出节点和客户端需要的连接信息

## 需要放行的防火墙端口

| 端口 | 协议 | 用途 |
|------|------|------|
| 18080 | TCP | 控制面 HTTP |
| 3478 | UDP | STUN |
| 3479 | UDP+TCP | TURN |
| 49160-49200 | UDP | TURN 中继端口段 |

## 服务管理

```bash
systemctl --user status p2peer-control p2peer-stun p2peer-turn
systemctl --user restart p2peer-control
journalctl --user -u p2peer-control -f
```
EOF

# ─── 2. 构建家庭节点二进制 (linux/amd64) ──────────────────
echo "[2/4] 构建家庭节点二进制 (linux/${SERVER_ARCH})..."

NODE_BIN_DIR="${STAGING}/p2peer-node-linux-${SERVER_ARCH}/bin"
mkdir -p "${NODE_BIN_DIR}"

echo "  → p2peer-node"
CGO_ENABLED=0 GOOS=${SERVER_OS} GOARCH=${SERVER_ARCH} \
    go build -buildvcs=false -trimpath \
    -ldflags "${LDFLAGS}" \
    -o "${NODE_BIN_DIR}/p2peer-node" \
    "./apps/homenode/cmd/p2peer-node"

# 打包节点配置和脚本
NODE_PKG="${STAGING}/p2peer-node-linux-${SERVER_ARCH}"
mkdir -p "${NODE_PKG}/config"
cp deploy/config/home-node.example.yaml "${NODE_PKG}/config/"
cp deploy/scripts/install-node.sh "${NODE_PKG}/install.sh"
chmod +x "${NODE_PKG}/install.sh"

cat > "${NODE_PKG}/README.md" << 'EOF'
# P2PeeR 家庭节点

## 快速安装

```bash
# 在需要远程访问的设备上执行
./install.sh <服务器公网IP> <TURN密码> [节点ID] [共享目录]

# 示例
./install.sh 49.232.132.184 mySecretPass123 home-living-room /home/z/p2peer-share
```

安装脚本会自动：
1. 安装节点二进制到 ~/services/p2peer-node/
2. 生成配置文件（含服务器地址和TURN凭据）
3. 创建共享目录
4. 注册并启动 systemd 用户服务

## 服务管理

```bash
systemctl --user status p2peer-node
systemctl --user restart p2peer-node
journalctl --user -u p2peer-node -f
```

## 修改配置

编辑 `~/services/p2peer-node/config/home-node.yaml` 后重启服务：
```bash
systemctl --user restart p2peer-node
```
EOF

# ─── 3. 构建桌面客户端 (darwin/arm64) ─────────────────────
echo "[3/4] 构建桌面客户端 (darwin/${DESKTOP_ARCH})..."

DESKTOP_DIR="${REPO_DIR}/apps/desktop"

# 构建前端
echo "  → 构建前端..."
cd "${DESKTOP_DIR}/frontend"
npm ci --silent 2>/dev/null || npm install --silent
npm run build

# 构建桌面应用
echo "  → 构建 macOS 应用..."
cd "${DESKTOP_DIR}"
DESKTOP_BIN="${DESKTOP_DIR}/build/bin/p2peer-desktop"
DESKTOP_BUNDLE="${DESKTOP_DIR}/build/bin/P2PeeR.app"

CGO_LDFLAGS="-framework UniformTypeIdentifiers" \
    go build -buildvcs=false -trimpath \
    -tags desktop,wv2runtime.download,production \
    -ldflags "${LDFLAGS}" \
    -o "${DESKTOP_BIN}"

# 打包 .app
mkdir -p "${DESKTOP_BUNDLE}/Contents/MacOS" "${DESKTOP_BUNDLE}/Contents/Resources"
install -m 755 "${DESKTOP_BIN}" "${DESKTOP_BUNDLE}/Contents/MacOS/p2peer-desktop"
install -m 644 "${DESKTOP_DIR}/packaging/darwin/Info.plist" "${DESKTOP_BUNDLE}/Contents/Info.plist"
install -m 644 "${DESKTOP_DIR}/packaging/darwin/iconfile.icns" "${DESKTOP_BUNDLE}/Contents/Resources/iconfile.icns"
codesign --force --deep --sign - "${DESKTOP_BUNDLE}"

# 复制到发布目录
DESKTOP_PKG="${STAGING}/p2peer-desktop-darwin-${DESKTOP_ARCH}"
mkdir -p "${DESKTOP_PKG}"
cp -R "${DESKTOP_BUNDLE}" "${DESKTOP_PKG}/"

cat > "${DESKTOP_PKG}/README.md" << 'EOF'
# P2PeeR 桌面客户端 (macOS)

## 使用方法

1. 将 P2PeeR.app 拖入「应用程序」文件夹
2. 首次打开时，右键选择「打开」以绕过 Gatekeeper
3. 在登录界面输入控制面地址（默认 http://49.232.132.184:18080）
4. 登录后选择要连接的节点

## ICE 配置（可选）

如需自定义 STUN/TURN 服务器，创建文件：
`~/Library/Application Support/P2PeeR/webrtc.yaml`

```yaml
ice_servers:
  - "stun:你的服务器IP:3478"
  - "turn:你的服务器IP:3479"
turn_username: "p2peer"
turn_credential: "你的TURN密码"
```

或通过环境变量设置：
- P2PEER_CONTROLPLANE_URL
- P2PEER_ICE_SERVERS
- P2PEER_TURN_USERNAME
- P2PEER_TURN_PASSWORD
EOF

cd "${REPO_DIR}"

# ─── 4. 打包发行包 ────────────────────────────────────────
echo "[4/4] 打包发行包..."

for pkg_dir in "${STAGING}"/*/; do
    pkg_name="$(basename "${pkg_dir}")"
    echo "  → ${pkg_name}.tar.gz"

    # 添加版本信息
    cat > "${pkg_dir}/VERSION" << VEREOF
P2PeeR ${VERSION}
Build: ${BUILD_DATE}
Commit: $(git rev-parse --short HEAD 2>/dev/null || echo unknown)
VEREOF

    tar -czf "${RELEASE_DIR}/${pkg_name}.tar.gz" \
        -C "${STAGING}" \
        "${pkg_name}"
done

# 生成校验和
echo ""
echo "生成校验和..."
cd "${RELEASE_DIR}"
shasum -a 256 *.tar.gz > SHA256SUMS

cd "${REPO_DIR}"

# 清理临时目录
rm -rf "${STAGING}"

echo ""
echo "================================================"
echo "  构建完成！"
echo "================================================"
echo ""
echo "发行包位于: dist/release/"
echo ""
ls -lh dist/release/
echo ""
echo "校验和:"
cat dist/release/SHA256SUMS
