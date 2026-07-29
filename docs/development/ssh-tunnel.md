# P2P SSH Tunnel

## 方案评估

当前 WebRTC 会话适合承载 SSH。实现使用独立、可靠、有序的 `ssh` DataChannel 转发原始 TCP 字节流，而不是在 P2PeeR 中重新实现终端、认证或远程命令协议。

这样可以直接复用系统 OpenSSH 的能力：

- SSH 密钥、`ssh-agent`、密码认证和主机密钥校验
- PTY、SFTP、SCP 和 SSH 端口转发
- SSH 自身的端到端加密和完整性校验
- 用户已有的 `~/.ssh/config` 与运维习惯

## 安全边界

- 桌面端只监听 `127.0.0.1` 的动态端口，不暴露到局域网或公网。
- 家庭节点只连接服务端配置的 loopback IP，默认 `127.0.0.1:22`。
- 桌面请求不携带目标地址，无法借此扫描或访问家庭节点所在网络的其他服务。
- SSH 用户名只允许字母、数字、点、下划线和连字符，生成的命令不经过 shell 执行。
- P2PeeR 不读取、不传递、不保存 SSH 密码或私钥，认证由本机 OpenSSH 与家庭节点 `sshd` 完成。
- `HostKeyAlias=p2peer-<node-id>` 为同一节点提供稳定的主机密钥身份，避免动态本地端口导致重复记录。

当前 MVP 每个 WebRTC 会话只允许一个活跃 SSH TCP 连接。需要多个并发终端时，应先扩展 tunnel ID 多路复用和会话上限，而不是放宽目标地址限制。

当前控制面尚未把已认证账号、peer capability 与家庭节点 WebRTC session 做生产级绑定，因此本功能只能用于当前受控测试环境。SSH 自身仍会执行主机密钥校验和用户密钥/密码认证，但在补齐控制面授权、撤销和审计前，不应把该版本作为公网生产远程访问入口。

## 数据流

```text
OpenSSH -> 127.0.0.1:<dynamic> -> desktop ssh proxy
        -> reliable ordered WebRTC DataChannel "ssh"
        -> home-node ssh bridge -> 127.0.0.1:22 -> sshd
```

控制消息使用 `ssh.open.request`、`ssh.open.accepted`、`ssh.close` 和 `ssh.error`。SSH 数据使用带版本、tunnel ID 和长度校验的二进制帧；为避免公网 UDP 路径上的 SCTP 分片丢包，单帧数据上限为 512 B，并使用 DataChannel buffered amount 做背压。

## 使用方法

1. 确认家庭节点运行 `sshd`，并且 `127.0.0.1:22` 可连接。
2. 在桌面端登录、连接家庭节点，等待目录状态就绪。
3. 在“P2P SSH”区域填写家庭节点上的 SSH 用户名并启动隧道。
4. 在系统终端执行桌面端生成的命令，例如：

```bash
ssh -o HostKeyAlias=p2peer-node-dev-001 -p 49152 z@127.0.0.1
```

首次连接仍应核对并接受家庭节点的 SSH 主机密钥。若本机公钥已写入家庭节点的 `~/.ssh/authorized_keys`，OpenSSH 会直接复用现有密钥认证。

## 验证

代码回归：

```bash
go test -race ./... -count=1
go vet ./...
npm --prefix apps/desktop/frontend run build
```

真实链路验收必须通过 P2P 隧道执行系统 OpenSSH，而不是只检查 WebRTC 状态：

```bash
ssh \
  -o BatchMode=yes \
  -o StrictHostKeyChecking=accept-new \
  -o UserKnownHostsFile=/tmp/p2peer-known-hosts \
  -o HostKeyAlias=p2peer-node-dev-001 \
  -p <desktop-port> \
  z@127.0.0.1 'printf P2PEER_SSH_OK'
```

验收结果应返回 `P2PEER_SSH_OK`。停止活跃隧道后再次启动，还应能建立新连接，且旧 tunnel ID 的迟到帧不能进入新 SSH 连接。

## 故障定位

- 本地端口连接被拒绝：确认桌面端 SSH 隧道仍处于监听状态。
- 返回 `ssh_connect_failed`：在家庭节点执行 `ss -ltn | grep ':22'` 检查 `sshd`。
- 返回 `ssh_busy`：当前 MVP 已有一个活跃 SSH 连接，先退出该 SSH 客户端再重试。
- 主机密钥冲突：先核对家庭节点真实主机密钥，再删除对应 `HostKeyAlias` 的旧记录，不能直接关闭主机密钥校验。
- P2P 建链失败：先分别验证公网 `/healthz`、登录、节点心跳、`/v1/signal` WebSocket 和基础目录 DataChannel。
