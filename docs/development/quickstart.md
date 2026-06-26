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

## 真实 P2P 目录链路验证

1. 分别在独立终端执行 `make controlplane`、`make homenode`、`make desktop`
2. 在桌面端登录并等待节点列表加载
3. 选择目标节点，观察连接状态依次进入 `connecting`、`control_ready`、`catalog_ready`
4. 确认媒体列表来自家庭节点真实目录，能够看到扫描到的媒体文件名，而不是前端占位假数据
5. 如需回归验证命令行链路，可依次执行 `make test`、`make integration`、`make smoke`、`make frontend-build`

## 常见问题

- `make smoke` 失败：确认本机可以执行 `go build`，并且 `127.0.0.1` 未被本地安全软件拦截
- `make integration` 失败：确认本机支持 WebRTC 测试所需的 UDP/本地环回，并且没有安全软件阻断本地 ICE candidate 交换
- `make desktop` 失败：确认已经安装 `wails` CLI，并完成对应平台依赖配置
- `make frontend-build` 失败：先在 `apps/desktop/frontend` 执行 `npm install`
- 家庭节点未上线：检查 `configs/home-node.dev.yaml` 中的 `control_plane.base_url` 是否指向控制面地址
