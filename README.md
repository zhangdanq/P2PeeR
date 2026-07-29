# P2PeeR

P2PeeR 是一个自托管的点对点远程访问系统。桌面客户端通过 WebRTC 连接家庭节点，提供共享目录浏览、文件上传下载和 SSH 隧道；公网服务器只负责账号、节点心跳、信令、STUN 与 TURN 中继，不承载文件或 SSH 数据流。

项目**不依赖 Tailscale 或其他组网产品**。可直连时优先走 LAN / NAT 打洞；直连不可用时，自动使用本项目自建 TURN 服务中继。

## 功能与边界

| 功能 | 数据路径 | 说明 |
| --- | --- | --- |
| 节点发现与信令 | 控制面 WebSocket | 只交换 offer、answer 和 ICE candidate |
| 目录浏览 | WebRTC `catalog` DataChannel | 节点只暴露配置的共享根目录 |
| 文件上传/下载 | WebRTC `transfer` DataChannel | 文件不经过控制面服务器 |
| SSH | WebRTC `ssh` DataChannel → 节点本机 SSH | 桌面端创建本地 `127.0.0.1:<随机端口>` 隧道 |
| NAT 穿透 | 自建 STUN / TURN | TURN 是失败回退，不是第三方依赖 |

## 架构

```text
桌面客户端 ── HTTPS/HTTP + WebSocket ── 控制面
     │                                      │
     └──────── WebRTC 信令 ─────────────────┘
     │
     ├── 直连：LAN / NAT 打洞 ───────────── 家庭节点
     └── 回退：自建 TURN relay ──────────── 家庭节点
```

控制面不会代理共享文件和 SSH 会话；只有 TURN 回退时，经过中继的是加密的 WebRTC 数据包。

## 仓库结构

| 目录 | 职责 |
| --- | --- |
| `apps/controlplane` | 账号、节点状态和 WebRTC 信令控制面 |
| `apps/stun`、`apps/turn` | 自建 STUN 与 TURN 服务 |
| `apps/homenode` | 部署在被访问设备上的节点代理 |
| `apps/desktop` | Wails 桌面客户端（macOS 发行目标） |
| `apps/shared` | 桌面端、节点端共用的协议和 ICE 配置 |
| `deploy` | Linux 服务模板与安装脚本 |
| `scripts/build-release.sh` | 构建可发布的服务端、节点和桌面端包 |
| `docs/DEVELOPMENT.md` | 后续开发规范与代码导读 |

## 快速部署

完整可复现的步骤在 [部署指南](#部署指南)；最短路径如下：

```bash
# 开发机：构建发行包
make release

# 公网 Linux 服务器：解压 p2peer-server-linux-amd64 后执行
./install.sh <公网_IP> [TURN_密码]

# 家庭节点 Linux/WSL：解压 p2peer-node-linux-amd64 后执行
./install.sh <公网_IP> <TURN_密码> <唯一节点_ID> <共享目录>
```

首次使用时通过控制面注册账号，再使用该账号登录桌面客户端：

```bash
curl -X POST http://<公网_IP>:18080/v1/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"username":"your-name","password":"choose-a-strong-password"}'
```

> 当前注册接口面向部署者开放。生产环境应在受信任网络中完成首次注册，并使用 HTTPS、访问控制或反向代理限制该接口。

## 部署指南

### 1. 准备公网服务器

要求：Linux `amd64`、systemd 用户服务、Go 编译产物可执行。放行以下端口（云安全组和本机防火墙都要配置）：

| 端口 | 协议 | 用途 |
| --- | --- | --- |
| `18080` | TCP | 控制面 HTTP/WebSocket |
| `3478` | UDP | STUN |
| `3479` | UDP、TCP | TURN 分配与控制 |
| `49160-49200` | UDP | TURN relay 端口范围 |

将 `dist/release/p2peer-server-linux-amd64` 上传并执行：

```bash
chmod +x install.sh
./install.sh <公网_IP> '<高强度_TURN_密码>'
systemctl --user status p2peer-control p2peer-stun p2peer-turn
curl -fsS http://127.0.0.1:18080/healthz
```

安装后记录控制面地址、TURN 用户名和 TURN 密码。不要把密码、JWT 密钥或生成的 `turn.env` 提交到 Git。

### 2. 部署家庭节点

节点 ID 必须全局唯一，例如 `node-office-pc`，不要复用 IP 变动的临时名称。上传 `dist/release/p2peer-node-linux-amd64` 到目标 Linux 或 WSL 设备后执行：

```bash
chmod +x install.sh
./install.sh <公网_IP> '<同一个_TURN_密码>' node-office-pc /home/user/p2peer-share
systemctl --user status p2peer-node
journalctl --user -u p2peer-node -f
```

生成的节点配置中必须存在 `webrtc:` 层级，且保留 UDP 和 TCP 两个 TURN URL：

```yaml
webrtc:
  ice_servers:
    - "stun:<公网_IP>:3478"
    - "turn:<公网_IP>:3479?transport=udp"
    - "turn:<公网_IP>:3479?transport=tcp"
  turn_username: "p2peer"
  turn_credential: "<TURN_密码>"
```

### 3. 构建并启动桌面端

开发机需要 Go 1.24、Node.js/npm、Wails CLI 和 macOS 构建依赖：

```bash
cd apps/desktop/frontend && npm ci
cd ../../..
make frontend-build
make desktop-build
open apps/desktop/build/bin/P2PeeR.app
```

桌面端从以下位置按优先级读取 ICE 配置：

1. `~/Library/Application Support/P2PeeR/webrtc.yaml`
2. `P2PEER_ICE_SERVERS`、`P2PEER_TURN_USERNAME`、`P2PEER_TURN_PASSWORD` 环境变量
3. 内置 STUN 默认值（仅适合开发，不足以保证外网连接）

推荐创建私有配置文件并设置为 `0600`：

```yaml
ice_servers:
  - "stun:<公网_IP>:3478"
  - "turn:<公网_IP>:3479?transport=udp"
  - "turn:<公网_IP>:3479?transport=tcp"
turn_username: "p2peer"
turn_credential: "<TURN_密码>"
```

### 4. 验收与排障

```bash
# 公网服务器
systemctl --user is-active p2peer-control p2peer-stun p2peer-turn
journalctl --user -u p2peer-turn -f

# 节点
systemctl --user is-active p2peer-node
journalctl --user -u p2peer-node -f
```

- 节点出现在列表但外网 `wait for control hello` 超时：先检查节点 `webrtc:` 配置、TURN 用户/密码、UDP `49160-49200` 是否开放。
- `webrtc session failed`：检查双方是否都生成 `relay` ICE candidate；日志中没有 relay 通常是 TURN 配置或鉴权错误。
- `SSH terminal is already running`：这是桌面端当前只允许一个内置终端的限制；关闭现有终端或重启客户端后再启动。

## 开发与验证

```bash
make test             # Go 全量测试
make integration      # WebRTC 集成测试
make smoke            # 端到端冒烟测试
make frontend-build   # React 前端构建
make release          # 构建发行包
```

修改信令、WebRTC、文件传输、SSH 或部署脚本前，请先阅读 [开发规范](docs/DEVELOPMENT.md)。

## 安全说明

- WebRTC 数据通道由 DTLS 加密；TURN 不解析业务数据。
- 控制面 JWT 仅用于桌面端登录会话；当前节点心跳/信令模型仍应部署在可信网络或由反向代理补充访问控制。
- 节点只允许访问 `share.root` 目录；不要将系统根目录设为共享目录。
- SSH 使用节点本机 SSH 服务和账号权限，P2PeeR 不创建或提升系统账号权限。
