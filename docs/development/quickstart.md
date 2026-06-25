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
2. 运行端到端冒烟测试：`make smoke`
3. 登录桌面端，确认节点在线并可看到媒体目录

## 常见问题

- `make smoke` 失败：确认本机可以执行 `go build`，并且 `127.0.0.1` 未被本地安全软件拦截
- `make desktop` 失败：确认已经安装 `wails` CLI，并完成对应平台依赖配置
- 家庭节点未上线：检查 `configs/home-node.dev.yaml` 中的 `control_plane.base_url` 是否指向控制面地址
