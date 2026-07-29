# P2PeeR 开发规范

本文是主分支后续开发的约束。目标是让没有 Go 背景的维护者也能安全修改项目，而不破坏已经验证的 P2P、文件传输和 SSH 链路。

## 1. 设计边界

1. **不依赖 Tailscale 或第三方组网。** 网络能力只可使用直连、STUN 和本项目自建 TURN；不要把 VPN 地址写入候选、配置或测试前提。
2. **控制面只做控制。** 不得把文件数据、SSH 字节流或共享目录内容改为经由控制面 HTTP 转发。
3. **共享协议优先。** 新增跨端消息先放入 `apps/shared/protocol`，再由桌面和节点同时实现；禁止两端各自定义相同 JSON 结构。
4. **配置结构稳定。** 节点 ICE 配置必须在 `webrtc:` 下；默认兼容已有字段，删除/改名配置前需提供迁移方案。
5. **节点 ID 全局唯一且稳定。** 不要使用会随 DHCP 变化的 IP 作为唯一身份；显示名可变，ID 不应变。

## 2. 开发流程

1. 从 `main` 建立 `codex/<topic>` 或 `feature/<topic>` 分支。
2. 修改前先定位调用方：`rg -n "函数名|消息类型" apps tests`。
3. 修改协议时同时更新桌面端、节点端、测试和文档。
4. 修改服务端、节点或桌面构建时，至少做一次对应二进制构建。
5. 先运行最小相关测试，再运行 `make test`；网络变更还必须运行 `make integration`。
6. 部署前记录版本/哈希、备份旧二进制和配置；部署后检查 service、心跳、日志和真实 P2P 会话。

禁止在未经用户确认时执行 `git reset --hard`、覆盖远端配置、删除用户共享目录或泄露任何密码/Token 到 Git、日志或文档。

## 3. Go 代码约定

### 包与依赖

- `cmd/` 只负责读取配置、组装依赖和启动进程；业务逻辑放在 `internal/`。
- `apps/shared/` 只能放可被多端安全复用的协议和配置，不能依赖桌面 UI 或节点本地路径。
- 通过接口注入外部依赖（HTTP、WebSocket、文件系统、时钟）以便单元测试；不要在核心逻辑中直接绑定全局状态。

### 并发与资源释放

- 所有后台 goroutine 都必须有退出条件（`context.Context`、关闭通道或明确的 `Wait`）。
- map 和共享会话状态必须由 mutex 保护；不要持锁执行网络 IO。
- WebSocket 写入必须串行化。多 goroutine 同时 `WriteJSON` 会破坏帧边界。
- 新建 `PeerConnection`、DataChannel、文件和 PTY 后，必须定义异常路径的关闭行为。

### 错误与日志

- 返回错误时使用 `%w` 保留根因；错误文字描述动作，例如 `"set remote description: %w"`。
- 日志记录 session ID、node ID 和状态转换；**不得**记录密码、JWT、TURN credential、完整共享文件内容或 SSH 输入。
- UI 错误要区分控制面、信令、ICE、DataChannel、业务协议五个阶段，避免只显示笼统的“未知错误”。

### 注释标准

- 导出的类型/函数必须说明“它做什么、输入输出、谁调用、失败时意味着什么”。
- 对状态机、锁、异步回调、二进制帧和安全检查写“为什么”，而不是重复代码本身。
- 普通赋值、显而易见的 `if`、测试夹具不要求逐行注释；过度注释会掩盖真正风险。

## 4. WebRTC 与信令规则

1. offer、answer 和 ICE candidate 必须带 `session_id`；节点向 peer 回传 candidate 必须能确定 `peer_id`。
2. candidate body 是 JSON 对象，不能把已编码的 JSON 再作为字符串编码。需要原样转发时使用 `json.RawMessage`。
3. 节点 answer 可先发送，后续候选通过 trickle ICE 推送；不要为了等待候选而阻塞 answer。
4. 候选优先级由 Pion ICE 决定。测试必须覆盖 LAN 直连和至少一次 TURN relay 候选生成。
5. 禁止把 Tailscale IPv4 `100.64.0.0/10` 或 IPv6 `fd7a:115c:a1e0::/48` 作为可依赖链路；过滤逻辑需保留 LAN、公网反射和 TURN 候选。

## 5. 文件传输与 SSH 规则

- 所有路径先以共享根目录解析，拒绝 `..`、绝对路径逃逸和符号链接穿透。
- 传输协议改动必须保持分块、取消、错误回收和大文件内存上限；不要一次读完整文件到内存。
- SSH 数据通道仅转发到节点明确配置的本机 SSH 目标。不要把客户端传入的任意主机/端口直接拨出。
- 当前内置终端是单实例；实现多终端前必须引入会话 ID、独立 PTY、独立关闭流程和前端标签页，不能移除互斥锁后直接并发启动。

## 6. 配置、密钥与发布

- 示例配置只能包含占位符；真实 `turn.env`、`users.json`、JWT 密钥和本地 `webrtc.yaml` 必须在 `.gitignore` 中。
- 控制面用户密码只存 bcrypt 哈希；桌面端“记住密码”只使用系统 Keychain。
- 所有公网部署都需同时检查云安全组和主机防火墙：TCP 18080、UDP 3478、UDP/TCP 3479、UDP 49160-49200。
- 发布包由 `scripts/build-release.sh` 产生。改变安装路径、服务名或配置字段时，必须同步更新：安装脚本、systemd 模板、根 README 和本文件。

## 7. 验收清单

提交前至少完成：

```bash
gofmt -w <已修改的 Go 文件>
go test ./...
make frontend-build                 # 修改桌面前端时
make integration                    # 修改 WebRTC/协议时
```

部署后至少确认：

1. 控制面、STUN、TURN 或节点 systemd 服务均为 `active`。
2. 节点产生新心跳，且信令 WebSocket 重连成功。
3. 客户端获得 control hello，并加载目录。
4. 在可用网络上记录选中的 ICE pair；外网回归时确认双方至少产生 relay candidate。
5. 文件传输和 SSH 改动分别做一次真实上传/下载、登录/命令执行测试。
