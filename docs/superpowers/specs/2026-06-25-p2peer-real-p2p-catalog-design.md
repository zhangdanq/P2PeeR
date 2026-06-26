# P2PeeR 真实基础 P2P 会话与媒体目录设计

## 1. 目标

本设计文档定义 P2PeeR 下一轮实现范围：在局域网或开发环境中，打通真实的基础 P2P 会话，并在该会话上通过真实的 `DataChannel` 返回“可播放级”媒体目录数据。

这一轮的重点不是跨 NAT 打洞成功率，也不是媒体流正式播放，而是验证下面这条最关键的主链路已经从占位模型升级为真实模型：

1. 桌面端登录控制面
2. 桌面端选择家庭节点
3. 控制面转发真实 `offer / answer / ICE candidate`
4. 桌面端与家庭节点建立真实 `PeerConnection`
5. 双方建立 `control` 与 `catalog` 两条 `DataChannel`
6. 桌面端通过 `catalog` 通道请求真实媒体目录
7. 家庭节点返回可直接支撑后续播放子会话的目录数据

## 2. 范围

### 2.1 本轮必须完成

- 真实 `offer / answer / ICE candidate` 信令交换
- 真实 `PeerConnection` 建立
- 双 `DataChannel` 架构：
  - `control`
  - `catalog`
- 家庭节点输出真实媒体目录响应
- 桌面端消费真实目录响应，替换当前占位媒体数据
- 基础错误分类与日志
- 局域网 / 开发环境下的集成测试与手工验收路径

### 2.2 本轮明确不做

- 跨 NAT 成功率优化
- TURN / relay 深度联动
- 真实媒体流传输
- 转码执行链路
- Android / iOS 客户端
- 复杂媒体信息提取器
- 复杂权限体系扩展

## 3. 设计原则

- 优先打通真实会话层，而不是继续堆占位逻辑
- 控制面只负责信令交换，不承载目录数据
- 节点基础会话和播放子会话严格分离
- 协议显式化，避免把所有命令糊在一个匿名消息通道里
- 保持后续向真实播放链路扩展时无需推翻本轮结构

## 4. 总体方案

本轮采用：

- 单条 `PeerConnection`
- 多条 `DataChannel`

至少建立两条逻辑通道：

- `control`
  - 握手
  - 协议版本协商
  - 节点状态
  - 错误消息
  - 通用命令
- `catalog`
  - 目录请求
  - 目录响应
  - 分页或分批响应的预留扩展

控制面继续保留“公网引导入口”角色，但它在本轮只承担：

- WebSocket 信令入口
- offer / answer / ICE candidate 转发
- 会话标识路由

目录数据不走控制面，必须走桌面端与家庭节点之间已经建立的真实基础 P2P 会话。

## 5. 组件边界

### 5.1 控制面 signaling

当前控制面的 signaling 已经具备最小 Hub 和 WebSocket 入口，但仍偏“占位转发”。本轮需要升级为支撑真实会话协商的消息模型。

职责：

- 接收桌面端和家庭节点的信令连接
- 根据 `node_id`、`peer_id`、`session_id` 路由消息
- 转发以下消息类型：
  - `webrtc.offer`
  - `webrtc.answer`
  - `webrtc.ice_candidate`
  - `webrtc.error`
- 不解析 SDP 业务内容，只做透明转发和基础校验

不负责：

- 目录响应
- 媒体数据
- 复杂 session 编排引擎

### 5.2 家庭节点 webrtc 层

新增家庭节点侧 WebRTC 会话管理层。

职责：

- 创建和维护 `PeerConnection`
- 响应桌面端发起的 `offer`
- 回传 `answer`
- 交换 ICE candidates
- 创建并维护 `control` / `catalog` 通道
- 在 `catalog` 通道上处理目录查询请求
- 把扫描后的媒体数据转成协议响应

不负责：

- 正式媒体流推送
- 播放器控制
- 转码执行

### 5.3 桌面端 webrtc 层

桌面端当前只有“建链占位调用”，本轮升级为真实基础会话发起方。

职责：

- 在用户点击节点后创建 `PeerConnection`
- 主动创建 `control` / `catalog` 通道
- 生成 `offer` 并通过控制面 signaling 发出
- 接收 `answer` 与 `ICE candidate`
- 监听 DataChannel 就绪状态
- 在 `catalog` 通道就绪后发起真实目录请求
- 把目录响应更新到前端状态

### 5.4 共享协议层

新增共享消息协议定义，避免桌面端与家庭节点各自手写匿名 JSON。

本轮至少定义两组协议：

- `control` 通道协议
- `catalog` 通道协议

协议必须具备：

- `type`
- `request_id`
- `payload`
- `error`

后续所有通道消息都应基于这一套基础协议壳，而不是直接裸传字符串。

### 5.5 家庭节点目录服务

当前家庭节点已经能扫描本地目录，但结果只停留在本地结构。现在需要把扫描结果升级为“可播放级目录模型”。

职责：

- 将本地扫描结果映射为协议对象
- 为后续播放子会话准备稳定的 `media_id`
- 输出最小但可扩展的媒体元数据

## 6. 目录数据模型

本轮目录响应采用“可播放级”模型，字段如下：

- `media_id`
  - 稳定媒体标识
  - 后续播放子会话以此作为主键
- `name`
  - 显示名称
- `path`
  - 逻辑路径或开发期路径提示
- `size_bytes`
  - 文件大小
- `kind`
  - `video` / `audio`
- `container`
  - 例如 `mp4`、`mkv`、`mp3`
- `duration_sec`
  - 时长
- `playable`
  - 当前节点是否允许进入播放子会话
- `playback_profile`
  - `requires_transcode`
  - `preferred_delivery`
  - `estimated_bitrate_kbps`

### 6.1 本轮字段说明

- `duration_sec` 在本轮允许先采用开发期简化值或基础探测值
- `playback_profile` 不要求绝对准确，但必须有结构
- `path` 仅作为开发期调试辅助，后续可替换为更严格的逻辑路径

## 7. 通道协议

### 7.1 control 通道

`control` 通道用于连接建立后的基础命令与状态同步。

本轮至少支持以下消息：

- `control.hello`
  - 双方声明角色、协议版本、节点或客户端标识
- `control.ready`
  - 标记基础控制通道已可用
- `control.error`
  - 返回协议级错误
- `control.ping`
  - 保活或延迟观测

建议消息格式：

```json
{
  "type": "control.hello",
  "request_id": "req-001",
  "payload": {
    "role": "desktop",
    "protocol_version": 1
  }
}
```

### 7.2 catalog 通道

`catalog` 通道专门用于媒体目录请求和响应。

本轮至少支持：

- `catalog.list.request`
- `catalog.list.response`
- `catalog.error`

建议消息格式：

```json
{
  "type": "catalog.list.request",
  "request_id": "req-100",
  "payload": {
    "path": "/",
    "limit": 100
  }
}
```

```json
{
  "type": "catalog.list.response",
  "request_id": "req-100",
  "payload": {
    "items": [
      {
        "media_id": "movie-001",
        "name": "movie.mp4",
        "path": "/movie.mp4",
        "size_bytes": 1024,
        "kind": "video",
        "container": "mp4",
        "duration_sec": 0,
        "playable": true,
        "playback_profile": {
          "requires_transcode": false,
          "preferred_delivery": "direct",
          "estimated_bitrate_kbps": 768
        }
      }
    ]
  }
}
```

## 8. 会话建立流程

### 8.1 信令阶段

1. 桌面端选择节点
2. 桌面端向控制面 signaling 建立 WebSocket
3. 家庭节点通过控制通道或独立 signaling 连接等待信令
4. 桌面端创建 `PeerConnection`
5. 桌面端创建 `control` / `catalog` DataChannel
6. 桌面端生成 `offer`
7. 控制面将 `offer` 转发给目标家庭节点
8. 家庭节点设置远端描述并生成 `answer`
9. 控制面将 `answer` 回传给桌面端
10. 双方持续交换 `ICE candidate`

### 8.2 通道阶段

1. `PeerConnection` 进入 `connected`
2. `control` 通道打开
3. 双方交换 `control.hello`
4. `catalog` 通道打开
5. 桌面端发出 `catalog.list.request`
6. 家庭节点返回 `catalog.list.response`
7. 桌面端用真实目录数据替换当前占位列表

## 9. 状态机

### 9.1 桌面端连接状态

建议桌面端前端和应用层区分以下状态：

- `idle`
- `signaling`
- `offering`
- `awaiting_answer`
- `connecting`
- `connected`
- `catalog_loading`
- `catalog_ready`
- `failed`

### 9.2 错误分类

必须至少区分：

- 控制面 signaling 建立失败
- `offer` 发送失败
- `answer` 未返回
- ICE 超时
- `control` 通道未打开
- `catalog` 通道未打开
- 目录请求失败
- 目录响应解析失败
- 协议版本不匹配

这些状态应当直接反馈到桌面端 UI，而不是只记日志。

## 10. 错误处理策略

### 10.1 PeerConnection 失败

桌面端需要明确提示：

- 信令失败
- 远端未响应
- ICE 超时
- DataChannel 未就绪

### 10.2 catalog 通道失败

如果基础会话已建立，但 `catalog` 通道失败：

- UI 显示“节点已连接，但目录服务暂不可用”
- 不应直接把整个节点状态打成离线

### 10.3 协议版本不一致

双方通过 `control.hello` 交换 `protocol_version`。

若版本不一致：

- 返回 `control.error`
- 中止 catalog 请求
- 前端给出明确提示，而不是沉默失败

## 11. 测试策略

### 11.1 单元测试

至少覆盖：

- 协议消息编解码
- 目录模型转换
- `playback_profile` 生成
- WebRTC 辅助状态转换函数

### 11.2 集成测试

至少覆盖：

- 桌面端与家庭节点在测试环境中建立一对真实 `PeerConnection`
- 完成 `offer -> answer -> ICE`
- `control` 通道成功打开
- `catalog` 通道成功打开
- 桌面端发出真实目录请求
- 家庭节点返回真实目录响应

### 11.3 回归测试

以下现有能力不得回归：

- 登录
- 节点列表
- 控制面 healthz
- 节点心跳
- 当前桌面端最小闭环

### 11.4 手工验收

手工验收步骤：

1. 启动控制面
2. 启动家庭节点
3. 启动桌面端
4. 登录桌面端
5. 选择目标节点
6. 观察真实建链状态从 `signaling` 进入 `connected`
7. 观察目录状态从 `catalog_loading` 进入 `catalog_ready`
8. 确认前端显示真实媒体目录，而不是假数据

## 12. 实现顺序

推荐实现顺序如下：

1. 抽出共享协议层
2. 升级控制面 signaling 消息结构
3. 实现家庭节点侧 WebRTC 管理器
4. 实现桌面端侧 WebRTC 管理器
5. 打通 `control` 通道握手
6. 打通 `catalog` 请求与响应
7. 接入真实目录状态到桌面端 UI
8. 补集成测试和开发文档

## 13. 与上一轮代码的关系

本轮不是推翻上一轮，而是替换其中的“占位连接”和“占位目录”部分：

- 保留控制面认证、节点注册、基础 signaling 骨架
- 保留家庭节点扫描逻辑
- 保留桌面端登录与节点选择流程
- 替换：
  - 桌面端 `ConnectNode` 占位调用
  - 桌面端假媒体列表
  - 控制面占位 signaling 消息模型

## 14. 风险与约束

### 14.1 风险

- `pion/webrtc` 集成会显著提高状态复杂度
- 若过早把媒体流一起做，会导致范围失控
- 如果协议层不先收敛，后续播放链路会反复返工

### 14.2 约束

- 本轮优先局域网 / 开发环境，不以跨 NAT 为目标
- 本轮不追求 relay 兜底
- 本轮不追求真实视频播放

## 15. 结论

这一轮的目标是让 P2PeeR 从“控制面 + 占位建链 + 占位目录”升级为“真实基础 P2P 会话 + 真实目录 RPC”。

只要本轮完成，系统就会首次具备真正的节点基础会话层，这一层将成为后续：

- 真实播放链路
- 存储命令
- 点对点传输命令

的统一承载基础。
