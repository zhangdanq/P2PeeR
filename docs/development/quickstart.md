# P2PeeR Phase 1 Quickstart

## 前置条件

- Go 1.24 或更高版本
- `wails` CLI，仅在需要启动桌面端时安装
- macOS 或 Windows 开发环境

## 初始化

1. 在仓库根目录执行 `go mod tidy`
2. 准备控制面配置 `configs/control-plane.dev.yaml`
3. 准备家庭节点配置 `configs/home-node.dev.yaml`

## 启动本地开发环境

1. 启动控制面：`make controlplane`
2. 启动家庭节点：`make homenode`
3. 启动桌面端：`make desktop`

控制面默认监听 `http://127.0.0.1:18080`，桌面端通过 Wails 调用后端 API。

## 验证闭环

1. 运行全量 Go 测试：`make test`
2. 运行真实 P2P 集成测试：`make integration`
3. 运行端到端冒烟测试：`make smoke`
4. 运行前端构建验证：`make frontend-build`
5. 针对文件传输改动，可单独运行：
   `go test -race ./apps/desktop/app ./apps/homenode/internal/webrtc ./apps/homenode/internal/transfer ./apps/shared/protocol ./tests/integration -count=1`

## 真实 P2P 目录链路验证

1. 分别在独立终端执行 `make controlplane`、`make homenode`、`make desktop`
2. 在桌面端登录并等待节点列表加载
3. 选择目标节点，观察连接状态依次进入 `connecting`、`control_ready`、`catalog_ready`
4. 确认媒体列表来自家庭节点真实目录，能够看到扫描到的媒体文件名，而不是前端占位假数据
5. 如需回归验证命令行链路，可依次执行 `make test`、`make integration`、`make smoke`、`make frontend-build`

## 文件传输验证

1. 在家庭节点配置中设置共享目录。推荐使用 `share.root`；旧的 `media.root` 仍可作为兼容回退：

```yaml
share:
  name: "家庭共享目录"
  root: "/mnt/d/Download"
```

2. 连接家庭节点并等待共享目录进入就绪状态
3. 点击“上传文件”，选择本地测试文件，确认进度、实时速度和最终状态显示为完成；完成卡片会显示家庭节点的实际保存绝对路径
4. 上传完成后确认目录自动刷新，并能看到新上传文件
5. 在共享目录列表中点击“下载文件”，选择保存位置，确认下载完成且进度到达 100%
6. 共享目录会递归扫描普通文件和媒体文件；媒体可以播放，普通文件只提供下载。下载和上传均通过现有 WebRTC `transfer` DataChannel，不经控制面中转
7. 对非空测试文件，分别在源文件、家庭节点共享根目录和下载文件上计算 SHA-256，确认内容一致
8. 建议至少覆盖 0 字节、小于 32 KiB、10 MiB、256 MiB 四类文件

## P2P SSH 验证

1. 确认家庭节点的 SSH 服务监听 `127.0.0.1:22` 或 `0.0.0.0:22`
2. 连接家庭节点并等待媒体目录进入就绪状态
3. 在“P2P SSH”区域填写家庭节点用户名并启动隧道
4. 在系统终端运行界面生成的 `ssh -o HostKeyAlias=... -p <port> <user>@127.0.0.1` 命令
5. 确认登录、PTY、命令执行与退出均正常，再停止并重启隧道验证重连

详细架构、安全边界与自动验收命令见 [P2P SSH Tunnel](./ssh-tunnel.md)。

## 公网 + WSL 调试路径

当前测试环境约定：

- 公网控制面：`zth@49.232.132.184`
- 控制面入口：`http://49.232.132.184:18080`
- WSL 家庭节点：`z@192.168.1.2`
- WSL 家庭节点配置：`/home/z/services/p2peer/shared/home-node.yaml`
- WSL 媒体根目录：`/mnt/d/Download`

部署控制面：

```bash
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o /tmp/p2peer-control ./apps/controlplane/cmd/p2peer-control
scp /tmp/p2peer-control zth@49.232.132.184:/home/zth/services/p2peer-control/p2peer-control
ssh zth@49.232.132.184 'systemctl --user restart p2peer-control.service && systemctl --user is-active p2peer-control.service'
curl -fsS http://49.232.132.184:18080/healthz
```

部署 WSL 家庭节点：

```bash
TMP=/tmp/p2peer-home-ssh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o "$TMP" ./apps/homenode/cmd/p2peer-node
SHA="$(shasum -a 256 "$TMP" | awk '{print $1}')"
REV="$(git rev-parse --short=12 HEAD)"
STATE=clean; test -z "$(git status --porcelain)" || STATE=dirty
REL="$(date +%Y%m%d-%H%M%S)-ssh-${REV}-${STATE}-b$(printf %.12s "$SHA")"
BASE=/home/z/services/p2peer

ssh z@192.168.1.2 "mkdir -p '$BASE/releases/$REL/bin' '$BASE/logs'"
scp "$TMP" "z@192.168.1.2:$BASE/releases/$REL/bin/p2peer-home"
ssh z@192.168.1.2 "REL='$REL' SHA='$SHA' REV='$REV' STATE='$STATE' bash -s" <<'REMOTE'
set -euo pipefail
BASE=/home/z/services/p2peer
NEW="$BASE/releases/$REL"
CFG="$BASE/shared/home-node.yaml"
test "$(sha256sum "$NEW/bin/p2peer-home" | awk '{print $1}')" = "$SHA"
chmod 0755 "$NEW/bin/p2peer-home"
printf 'source_head=%s\nsource_state=%s\nsha256=%s\n' "$REV" "$STATE" "$SHA" > "$NEW/DEPLOY_INFO"

if test -L "$BASE/current" && test -x "$(readlink -f "$BASE/current")/bin/p2peer-home"; then
  ln -sfn "$(readlink -f "$BASE/current")" "$BASE/previous.next"
  mv -Tf "$BASE/previous.next" "$BASE/previous"
fi
ln -sfn "$NEW" "$BASE/current.next"
mv -Tf "$BASE/current.next" "$BASE/current"

tmux kill-session -t p2peer-home 2>/dev/null || true
tmux new-session -d -s p2peer-home "while true; do $BASE/current/bin/p2peer-home -config $CFG >> $BASE/logs/home-node.log 2>&1; sleep 5; done"
sleep 3
test "$(readlink -f "/proc/$(pgrep -n -x p2peer-home)/exe")" = "$(readlink -f "$BASE/current/bin/p2peer-home")"
REMOTE
ssh z@192.168.1.2 'tail -n 100 /home/z/services/p2peer/logs/home-node.log'
```

启动桌面端：

```bash
PATH="$HOME/.local/bin:$PATH" P2PEER_CONTROLPLANE_URL=http://49.232.132.184:18080 make desktop
```

注意：`P2PEER_CONTROLPLANE_URL` 只在桌面进程启动时读取，修改后需要重启桌面端。

## 常见问题

- `make smoke` 失败：确认本机可以执行 `go build`，并且 `127.0.0.1` 未被本地安全软件拦截
- `make integration` 失败：确认本机支持 WebRTC 测试所需的 UDP/本地环回，并且没有安全软件阻断本地 ICE candidate 交换
- `make desktop` 失败：确认已经安装 `wails` CLI，并完成对应平台依赖配置
- `make frontend-build` 失败：先在 `apps/desktop/frontend` 执行 `npm install`
- 家庭节点未上线：检查 `configs/home-node.dev.yaml` 中的 `control_plane.base_url` 是否指向控制面地址
- 公网 `/healthz` 正常但桌面无法建链：单独检查 `/v1/signal` WebSocket 升级路径和控制面日志
