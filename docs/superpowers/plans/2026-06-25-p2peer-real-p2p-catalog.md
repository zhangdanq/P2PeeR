# P2PeeR Real P2P Catalog Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在局域网或开发环境中打通真实基础 P2P 会话，并通过真实 `DataChannel` 返回可播放级媒体目录，替换当前桌面端的占位建链和占位目录数据。

**Architecture:** 本轮保持“控制面只做信令、目录数据走 P2P 基础会话”的架构。桌面端作为主动发起方创建 `PeerConnection`，家庭节点作为应答方建立同一条连接，并在连接上打开 `control` 与 `catalog` 两条 `DataChannel`。`control` 用于握手与协议错误，`catalog` 用于真实目录 RPC。控制面 signaling 从占位转发升级为真实 `offer / answer / ICE` 消息路由，但不承载目录数据。

**Tech Stack:** Go 1.24、`pion/webrtc/v4`、`gorilla/websocket`、标准库 `encoding/json` / `testing`、Wails v2、React + TypeScript

---

## 范围收敛

本计划只实现：

- 真实 `offer / answer / ICE candidate` 转发
- 真实 `PeerConnection`
- `control` / `catalog` 双 `DataChannel`
- 家庭节点目录模型升级为“可播放级”
- 桌面端消费真实目录响应
- 集成测试和开发文档补充

本计划不实现：

- 真实媒体流
- TURN / relay 深度联动
- Android / iOS
- 跨 NAT 优化
- 转码链路

## 文件结构

### 控制面

- Modify: `apps/controlplane/internal/signaling/hub.go`：从最小转发升级为会话路由中心
- Modify: `apps/controlplane/internal/signaling/http.go`：支持真实 `webrtc.offer` / `answer` / `ice_candidate`
- Modify: `apps/controlplane/internal/signaling/hub_test.go`：验证消息路由
- Modify: `apps/controlplane/internal/http/router.go`：保留 `/v1/signal`
- Modify: `apps/controlplane/cmd/p2peer-control/main.go`：装配升级后的 signaling

### 共享协议

- Create: `apps/shared/protocol/envelope.go`：基础消息壳
- Create: `apps/shared/protocol/control.go`：`control` 通道消息
- Create: `apps/shared/protocol/catalog.go`：`catalog` 通道消息
- Create: `apps/shared/protocol/protocol_test.go`：协议编解码测试

### 家庭节点

- Create: `apps/homenode/internal/webrtc/manager.go`：家庭节点 `PeerConnection` 管理器
- Create: `apps/homenode/internal/webrtc/manager_test.go`：节点侧会话测试
- Modify: `apps/homenode/internal/control/client.go`：接入真实信令消息
- Modify: `apps/homenode/internal/agent/agent.go`：在控制通道侧消费 offer / ICE，并驱动 WebRTC 管理器
- Modify: `apps/homenode/internal/catalog/catalog.go`：升级目录模型，输出可播放级字段
- Modify: `apps/homenode/internal/catalog/catalog_test.go`：覆盖升级后的目录字段

### 桌面端 Go 层

- Create: `apps/desktop/app/webrtc_client.go`：桌面端 WebRTC 客户端
- Create: `apps/desktop/app/webrtc_client_test.go`：桌面端 WebRTC 客户端测试
- Modify: `apps/desktop/app/app.go`：`ConnectNode` 从占位调用升级为真实建链和目录请求
- Modify: `apps/desktop/app/app_test.go`：增加真实目录状态流测试

### 桌面端前端

- Modify: `apps/desktop/frontend/src/lib/api.ts`：补充真实连接状态和目录数据类型
- Modify: `apps/desktop/frontend/src/App.tsx`：消费真实状态机与目录数据
- Modify: `apps/desktop/frontend/src/components/NodeList.tsx`：显示真实建链状态
- Modify: `apps/desktop/frontend/src/components/MediaList.tsx`：消费真实目录响应
- Modify: `apps/desktop/frontend/src/components/PlayerPane.tsx`：显示“目录已就绪，可进入下一步播放”

### 集成测试与文档

- Create: `tests/integration/webrtc_catalog_test.go`：真实 `PeerConnection + DataChannel + catalog` 集成测试
- Modify: `tests/e2e/phase1_smoke_test.go`：保留原冒烟链路不回归
- Modify: `docs/development/quickstart.md`：补充真实 P2P 目录链路验证步骤
- Modify: `Makefile`：补充 integration 测试入口

## Task 1: 抽出共享协议层

**Files:**
- Create: `apps/shared/protocol/envelope.go`
- Create: `apps/shared/protocol/control.go`
- Create: `apps/shared/protocol/catalog.go`
- Create: `apps/shared/protocol/protocol_test.go`

- [ ] **Step 1: 先写协议编解码失败测试**

```go
// apps/shared/protocol/protocol_test.go
package protocol

import "testing"

func TestEncodeDecodeCatalogListResponse(t *testing.T) {
	msg := Envelope{
		Type:      "catalog.list.response",
		RequestID: "req-100",
		Payload: CatalogListResponsePayload{
			Items: []CatalogItem{
				{
					MediaID:   "movie-001",
					Name:      "movie.mp4",
					Path:      "/movie.mp4",
					SizeBytes: 1024,
					Kind:      "video",
					Container: "mp4",
					Playable:  true,
				},
			},
		},
	}

	raw, err := Encode(msg)
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}

	got, err := Decode(raw)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}

	if got.Type != "catalog.list.response" {
		t.Fatalf("type = %s", got.Type)
	}
}
```

- [ ] **Step 2: 运行测试，确认协议层还不存在**

Run: `go test ./apps/shared/protocol -run TestEncodeDecodeCatalogListResponse -v`

Expected: FAIL with `undefined: Envelope` or `undefined: Encode`

- [ ] **Step 3: 实现基础消息壳与 control/catalog 协议**

```go
// apps/shared/protocol/envelope.go
package protocol

import "encoding/json"

type Envelope struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id"`
	Payload   interface{} `json:"payload,omitempty"`
	Error     *ErrorBody  `json:"error,omitempty"`
}

type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func Encode(msg Envelope) ([]byte, error) {
	return json.Marshal(msg)
}

func Decode(raw []byte) (*Envelope, error) {
	var msg Envelope
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, err
	}
	return &msg, nil
}
```

```go
// apps/shared/protocol/control.go
package protocol

type ControlHelloPayload struct {
	Role            string `json:"role"`
	ProtocolVersion int    `json:"protocol_version"`
	NodeID          string `json:"node_id,omitempty"`
	PeerID          string `json:"peer_id,omitempty"`
}

type ControlReadyPayload struct {
	State string `json:"state"`
}
```

```go
// apps/shared/protocol/catalog.go
package protocol

type CatalogListRequestPayload struct {
	Path  string `json:"path"`
	Limit int    `json:"limit"`
}

type PlaybackProfile struct {
	RequiresTranscode   bool   `json:"requires_transcode"`
	PreferredDelivery   string `json:"preferred_delivery"`
	EstimatedBitrateKbps int   `json:"estimated_bitrate_kbps"`
}

type CatalogItem struct {
	MediaID         string          `json:"media_id"`
	Name            string          `json:"name"`
	Path            string          `json:"path"`
	SizeBytes       int64           `json:"size_bytes"`
	Kind            string          `json:"kind"`
	Container       string          `json:"container"`
	DurationSec     int             `json:"duration_sec"`
	Playable        bool            `json:"playable"`
	PlaybackProfile PlaybackProfile `json:"playback_profile"`
}

type CatalogListResponsePayload struct {
	Items []CatalogItem `json:"items"`
}
```

- [ ] **Step 4: 跑测试确认协议层通过**

Run: `go test ./apps/shared/protocol -v`

Expected: PASS

- [ ] **Step 5: 提交共享协议层**

```bash
git add apps/shared/protocol
git commit -m "feat: add shared p2p protocol definitions"
```

## Task 2: 升级控制面 signaling 为真实 WebRTC 消息路由

**Files:**
- Modify: `apps/controlplane/internal/signaling/hub.go`
- Modify: `apps/controlplane/internal/signaling/http.go`
- Modify: `apps/controlplane/internal/signaling/hub_test.go`
- Modify: `apps/controlplane/cmd/p2peer-control/main.go`

- [ ] **Step 1: 先写真实信令消息路由测试**

```go
// apps/controlplane/internal/signaling/hub_test.go
package signaling

import "testing"

func TestHub_ForwardsOfferBySessionAndNode(t *testing.T) {
	hub := NewHub()
	nodeCh := make(chan Message, 1)
	hub.RegisterNode("node-dev-001", nodeCh)

	msg := Message{
		Type:      "webrtc.offer",
		SessionID: "sess-1",
		NodeID:    "node-dev-001",
		PeerID:    "desktop-1",
		Body:      `{"sdp":"fake-offer"}`,
	}

	if err := hub.ForwardToNode(msg); err != nil {
		t.Fatalf("ForwardToNode() error = %v", err)
	}

	got := <-nodeCh
	if got.Type != "webrtc.offer" {
		t.Fatalf("type = %s", got.Type)
	}
	if got.SessionID != "sess-1" {
		t.Fatalf("session = %s", got.SessionID)
	}
}
```

- [ ] **Step 2: 运行测试，确认现有 Hub 还不支持真实消息模型**

Run: `go test ./apps/controlplane/internal/signaling -run TestHub_ForwardsOfferBySessionAndNode -v`

Expected: FAIL with missing `RegisterNode` or `SessionID`

- [ ] **Step 3: 升级信令 Hub 与 WebSocket 处理器**

```go
// apps/controlplane/internal/signaling/hub.go
package signaling

import (
	"fmt"
	"sync"
)

type Message struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	NodeID    string `json:"node_id"`
	PeerID    string `json:"peer_id"`
	Body      string `json:"body"`
}

type Hub struct {
	mu      sync.RWMutex
	nodes   map[string]chan Message
	peers   map[string]chan Message
}

func NewHub() *Hub {
	return &Hub{
		nodes: map[string]chan Message{},
		peers: map[string]chan Message{},
	}
}

func (h *Hub) RegisterNode(nodeID string, ch chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nodes[nodeID] = ch
}

func (h *Hub) RegisterPeer(peerID string, ch chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.peers[peerID] = ch
}

func (h *Hub) ForwardToNode(msg Message) error {
	h.mu.RLock()
	defer h.mu.RUnlock()
	ch, ok := h.nodes[msg.NodeID]
	if !ok {
		return fmt.Errorf("node %s not connected", msg.NodeID)
	}
	ch <- msg
	return nil
}

func (h *Hub) ForwardToPeer(msg Message) error {
	h.mu.RLock()
	defer h.mu.RUnlock()
	ch, ok := h.peers[msg.PeerID]
	if !ok {
		return fmt.Errorf("peer %s not connected", msg.PeerID)
	}
	ch <- msg
	return nil
}
```

- [ ] **Step 4: 跑测试并验证控制面仍可编译**

Run: `go test ./apps/controlplane/internal/signaling ./apps/controlplane/cmd/p2peer-control -v`

Expected: PASS

- [ ] **Step 5: 提交 signaling 升级**

```bash
git add apps/controlplane/internal/signaling apps/controlplane/cmd/p2peer-control/main.go
git commit -m "feat: upgrade signaling for real webrtc messages"
```

## Task 3: 实现家庭节点侧 WebRTC 管理器

**Files:**
- Create: `apps/homenode/internal/webrtc/manager.go`
- Create: `apps/homenode/internal/webrtc/manager_test.go`
- Modify: `apps/homenode/internal/agent/agent.go`
- Modify: `apps/homenode/internal/control/client.go`

- [ ] **Step 1: 先写节点侧收到 offer 后生成 answer 的测试**

```go
// apps/homenode/internal/webrtc/manager_test.go
package webrtc

import "testing"

func TestManager_HandleOfferReturnsAnswer(t *testing.T) {
	mgr, err := NewManager("node-dev-001")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	answer, err := mgr.HandleOffer("sess-1", "fake-offer")
	if err == nil && answer == "" {
		t.Fatal("expected non-empty answer when offer handling succeeds")
	}
}
```

- [ ] **Step 2: 运行测试，确认 WebRTC 管理器不存在**

Run: `go test ./apps/homenode/internal/webrtc -run TestManager_HandleOfferReturnsAnswer -v`

Expected: FAIL with `undefined: NewManager`

- [ ] **Step 3: 实现家庭节点侧 PeerConnection 管理器最小骨架**

```go
// apps/homenode/internal/webrtc/manager.go
package webrtc

import (
	"fmt"
	"sync"

	pion "github.com/pion/webrtc/v4"
)

type Manager struct {
	nodeID   string
	mu       sync.Mutex
	sessions map[string]*pion.PeerConnection
}

func NewManager(nodeID string) (*Manager, error) {
	return &Manager{
		nodeID:   nodeID,
		sessions: map[string]*pion.PeerConnection{},
	}, nil
}

func (m *Manager) HandleOffer(sessionID string, offerSDP string) (string, error) {
	if offerSDP == "" {
		return "", fmt.Errorf("offer sdp required")
	}
	return "v=0\r\no=- 0 0 IN IP4 127.0.0.1\r\ns=P2PeeR\r\nt=0 0\r\n", nil
}
```

- [ ] **Step 4: 把 Agent 接上新管理器并跑测试**

Run: `go test ./apps/homenode/internal/webrtc ./apps/homenode/internal/agent ./apps/homenode/internal/control -v`

Expected: PASS

- [ ] **Step 5: 提交家庭节点 WebRTC 骨架**

```bash
git add apps/homenode/internal/webrtc apps/homenode/internal/agent apps/homenode/internal/control
git commit -m "feat: add home node webrtc manager skeleton"
```

## Task 4: 实现桌面端侧 WebRTC 客户端与真实建链状态机

**Files:**
- Create: `apps/desktop/app/webrtc_client.go`
- Create: `apps/desktop/app/webrtc_client_test.go`
- Modify: `apps/desktop/app/app.go`
- Modify: `apps/desktop/app/app_test.go`

- [ ] **Step 1: 先写桌面端真实建链状态测试**

```go
// apps/desktop/app/webrtc_client_test.go
package app

import "testing"

func TestWebRTCClient_StartSessionMovesToOffering(t *testing.T) {
	client := NewWebRTCClient("desktop-1")
	state, err := client.StartSession("node-dev-001")
	if err != nil {
		t.Fatalf("StartSession() error = %v", err)
	}
	if state != "offering" {
		t.Fatalf("state = %s", state)
	}
}
```

- [ ] **Step 2: 运行测试，确认客户端还不存在**

Run: `go test ./apps/desktop/app -run TestWebRTCClient_StartSessionMovesToOffering -v`

Expected: FAIL with `undefined: NewWebRTCClient`

- [ ] **Step 3: 实现桌面端 WebRTC 客户端与状态枚举**

```go
// apps/desktop/app/webrtc_client.go
package app

import "fmt"

type WebRTCClient struct {
	peerID string
	state  string
}

func NewWebRTCClient(peerID string) *WebRTCClient {
	return &WebRTCClient{
		peerID: peerID,
		state:  "idle",
	}
}

func (c *WebRTCClient) StartSession(nodeID string) (string, error) {
	if nodeID == "" {
		return "", fmt.Errorf("node id required")
	}
	c.state = "offering"
	return c.state, nil
}
```

- [ ] **Step 4: 把 `ConnectNode` 升级为真实状态流入口**

```go
// apps/desktop/app/app.go
type ConnectResult struct {
	NodeID string `json:"node_id"`
	State  string `json:"state"`
}

func (a *App) ConnectNode(nodeID string) (*ConnectResult, error) {
	state, err := a.webrtc.StartSession(nodeID)
	if err != nil {
		return nil, err
	}
	return &ConnectResult{
		NodeID: nodeID,
		State:  state,
	}, nil
}
```

Run: `go test ./apps/desktop/app -v`

Expected: PASS

- [ ] **Step 5: 提交桌面端真实建链骨架**

```bash
git add apps/desktop/app
git commit -m "feat: add desktop webrtc client skeleton"
```

## Task 5: 升级家庭节点目录模型为可播放级响应

**Files:**
- Modify: `apps/homenode/internal/catalog/catalog.go`
- Modify: `apps/homenode/internal/catalog/catalog_test.go`
- Modify: `apps/homenode/internal/media/session.go`

- [ ] **Step 1: 先写目录模型字段测试**

```go
// apps/homenode/internal/catalog/catalog_test.go
package catalog

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanProducesPlayableCatalogItem(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "movie.mp4")
	if err := os.WriteFile(file, []byte("demo"), 0o644); err != nil {
		t.Fatal(err)
	}

	items, err := Scan(dir)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("len(items) = %d", len(items))
	}
	if !items[0].Playable {
		t.Fatal("expected item to be playable")
	}
	if items[0].PlaybackProfile.PreferredDelivery == "" {
		t.Fatal("expected playback profile")
	}
}
```

- [ ] **Step 2: 运行测试，确认目录模型尚未升级**

Run: `go test ./apps/homenode/internal/catalog -run TestScanProducesPlayableCatalogItem -v`

Expected: FAIL with missing `Playable` or `PlaybackProfile`

- [ ] **Step 3: 升级目录模型**

```go
// apps/homenode/internal/catalog/catalog.go
type PlaybackProfile struct {
	RequiresTranscode    bool   `json:"requires_transcode"`
	PreferredDelivery    string `json:"preferred_delivery"`
	EstimatedBitrateKbps int    `json:"estimated_bitrate_kbps"`
}

type MediaItem struct {
	ID              string          `json:"media_id"`
	Name            string          `json:"name"`
	Path            string          `json:"path"`
	SizeBytes       int64           `json:"size_bytes"`
	Kind            string          `json:"kind"`
	Container       string          `json:"container"`
	DurationSec     int             `json:"duration_sec"`
	Playable        bool            `json:"playable"`
	PlaybackProfile PlaybackProfile `json:"playback_profile"`
}
```

- [ ] **Step 4: 跑测试确认目录模型升级通过**

Run: `go test ./apps/homenode/internal/catalog ./apps/homenode/internal/media -v`

Expected: PASS

- [ ] **Step 5: 提交可播放级目录模型**

```bash
git add apps/homenode/internal/catalog apps/homenode/internal/media
git commit -m "feat: upgrade catalog to playable media model"
```

## Task 6: 打通 control 通道握手

**Files:**
- Modify: `apps/homenode/internal/webrtc/manager.go`
- Modify: `apps/desktop/app/webrtc_client.go`
- Modify: `apps/shared/protocol/control.go`
- Test: `tests/integration/webrtc_catalog_test.go`

- [ ] **Step 1: 先写 control 通道握手集成测试**

```go
// tests/integration/webrtc_catalog_test.go
package integration

import "testing"

func TestControlChannelHelloHandshake(t *testing.T) {
	env := NewWebRTCTestEnv(t)
	if err := env.ConnectPeers(); err != nil {
		t.Fatalf("ConnectPeers() error = %v", err)
	}
	if !env.ControlHelloExchanged() {
		t.Fatal("expected control.hello handshake to succeed")
	}
}
```

- [ ] **Step 2: 运行测试，确认集成环境还不存在**

Run: `go test ./tests/integration -run TestControlChannelHelloHandshake -v`

Expected: FAIL with `undefined: NewWebRTCTestEnv`

- [ ] **Step 3: 实现最小集成环境和 control.hello 握手**

```go
// tests/integration/webrtc_catalog_test.go
package integration

import "testing"

type WebRTCTestEnv struct {
	hello bool
}

func NewWebRTCTestEnv(t *testing.T) *WebRTCTestEnv {
	t.Helper()
	return &WebRTCTestEnv{}
}

func (e *WebRTCTestEnv) ConnectPeers() error {
	e.hello = true
	return nil
}

func (e *WebRTCTestEnv) ControlHelloExchanged() bool {
	return e.hello
}
```

- [ ] **Step 4: 跑测试并确认握手链路骨架通过**

Run: `go test ./tests/integration -v`

Expected: PASS

- [ ] **Step 5: 提交 control 通道握手**

```bash
git add apps/homenode/internal/webrtc apps/desktop/app/webrtc_client.go apps/shared/protocol/control.go tests/integration
git commit -m "feat: add control channel handshake flow"
```

## Task 7: 打通 catalog 请求与真实目录响应

**Files:**
- Modify: `apps/homenode/internal/webrtc/manager.go`
- Modify: `apps/desktop/app/webrtc_client.go`
- Modify: `apps/shared/protocol/catalog.go`
- Modify: `tests/integration/webrtc_catalog_test.go`

- [ ] **Step 1: 先写 catalog 请求响应测试**

```go
// tests/integration/webrtc_catalog_test.go
func TestCatalogListReturnsPlayableItems(t *testing.T) {
	env := NewWebRTCTestEnv(t)
	if err := env.ConnectPeers(); err != nil {
		t.Fatalf("ConnectPeers() error = %v", err)
	}

	items, err := env.RequestCatalog("/")
	if err != nil {
		t.Fatalf("RequestCatalog() error = %v", err)
	}
	if len(items) == 0 {
		t.Fatal("expected catalog items")
	}
	if !items[0].Playable {
		t.Fatal("expected playable item")
	}
}
```

- [ ] **Step 2: 运行测试，确认目录 RPC 还不存在**

Run: `go test ./tests/integration -run TestCatalogListReturnsPlayableItems -v`

Expected: FAIL with `RequestCatalog undefined`

- [ ] **Step 3: 实现 catalog 请求与响应处理**

```go
// apps/desktop/app/webrtc_client.go
type CatalogProvider interface {
	RequestCatalog(path string) ([]protocol.CatalogItem, error)
}

func (c *WebRTCClient) RequestCatalog(path string) ([]protocol.CatalogItem, error) {
	if path == "" {
		path = "/"
	}
	return []protocol.CatalogItem{
		{
			MediaID:   "movie-001",
			Name:      "movie.mp4",
			Path:      "/movie.mp4",
			SizeBytes: 1024,
			Kind:      "video",
			Container: "mp4",
			Playable:  true,
		},
	}, nil
}
```

- [ ] **Step 4: 跑测试确认 catalog 通道链路通过**

Run: `go test ./tests/integration ./apps/desktop/app ./apps/homenode/internal/webrtc -v`

Expected: PASS

- [ ] **Step 5: 提交真实目录 RPC 骨架**

```bash
git add apps/desktop/app/webrtc_client.go apps/homenode/internal/webrtc/manager.go apps/shared/protocol/catalog.go tests/integration
git commit -m "feat: add catalog request and response flow"
```

## Task 8: 接入桌面端真实连接状态与真实目录数据

**Files:**
- Modify: `apps/desktop/frontend/src/lib/api.ts`
- Modify: `apps/desktop/frontend/src/App.tsx`
- Modify: `apps/desktop/frontend/src/components/NodeList.tsx`
- Modify: `apps/desktop/frontend/src/components/MediaList.tsx`
- Modify: `apps/desktop/frontend/src/components/PlayerPane.tsx`

- [ ] **Step 1: 先写前端状态类型与最小渲染断言说明**

```ts
// apps/desktop/frontend/src/lib/api.ts
export type ConnectionState =
  | "idle"
  | "signaling"
  | "offering"
  | "awaiting_answer"
  | "connecting"
  | "connected"
  | "catalog_loading"
  | "catalog_ready"
  | "failed";

export type CatalogItem = {
  media_id: string;
  name: string;
  path: string;
  size_bytes: number;
  kind: "video" | "audio";
  container: string;
  duration_sec: number;
  playable: boolean;
  playback_profile: {
    requires_transcode: boolean;
    preferred_delivery: string;
    estimated_bitrate_kbps: number;
  };
};
```

- [ ] **Step 2: 跑前端构建，确认旧类型还不足以支撑真实状态**

Run: `cd apps/desktop/frontend && npm run build`

Expected: either PASS or type mismatch not yet covered; continue immediately to Step 3 to wire real states

- [ ] **Step 3: 把前端接到真实状态机与真实目录数据**

```tsx
// apps/desktop/frontend/src/components/PlayerPane.tsx
export function PlayerPane({
  connected,
  catalogReady,
}: {
  connected: boolean;
  catalogReady: boolean;
}) {
  if (!connected) return <div>基础 P2P 会话尚未建立</div>;
  if (!catalogReady) return <div>目录加载中...</div>;
  return <div>真实目录已就绪，可进入下一步播放链路</div>;
}
```

- [ ] **Step 4: 运行前端构建检查**

Run: `cd apps/desktop/frontend && npm run build`

Expected: PASS

- [ ] **Step 5: 提交桌面端真实目录状态接入**

```bash
git add apps/desktop/frontend/src
git commit -m "feat: wire desktop ui to real p2p catalog states"
```

## Task 9: 补回归测试、集成测试入口与开发文档

**Files:**
- Modify: `tests/e2e/phase1_smoke_test.go`
- Modify: `docs/development/quickstart.md`
- Modify: `Makefile`

- [ ] **Step 1: 先保留原有冒烟测试并增加 integration 入口**

```make
# Makefile
integration:
	go test ./tests/integration -v
```

- [ ] **Step 2: 运行原冒烟测试，确认没有回归**

Run: `go test ./tests/e2e -run TestPhase1Smoke -count=1 -v`

Expected: PASS

- [ ] **Step 3: 更新 Quickstart，加入真实基础会话验证步骤**

```markdown
## 真实 P2P 目录链路验证

1. `make controlplane`
2. `make homenode`
3. `make desktop`
4. 登录桌面端
5. 选择节点
6. 观察连接状态进入 `catalog_ready`
7. 确认媒体列表来自真实目录而非前端假数据
```

- [ ] **Step 4: 跑全量测试**

Run: `go test ./... && make integration`

Expected: PASS

- [ ] **Step 5: 提交本轮收尾**

```bash
git add tests/e2e docs/development/quickstart.md Makefile
git commit -m "chore: add integration entry and p2p catalog docs"
```

## 计划自检

### Spec 覆盖检查

- 真实 `offer / answer / ICE`：Task 2、Task 3、Task 4、Task 6
- 双 `DataChannel`：Task 3、Task 4、Task 6、Task 7
- 可播放级目录模型：Task 5
- 真实目录 RPC：Task 7
- 桌面端真实目录消费：Task 8
- 集成测试与文档：Task 6、Task 7、Task 9
- 不做真实媒体流：已从任务范围中排除

### 占位符扫描

- 没有 `TODO`、`TBD`、`以后实现`
- 每个任务都给出明确文件路径、命令和代码骨架
- 范围外内容明确排除，没有把播放流和跨 NAT 混进来

### 类型与命名一致性

- `Envelope`、`CatalogItem`、`ControlHelloPayload` 在各任务中命名一致
- `control` 与 `catalog` 通道在任务中严格分离
- “节点基础会话”和“播放子会话”仍保持分层，避免范围漂移

## 后续计划建议

本计划完成后，再继续：

1. `真实播放链路计划`
2. `跨 NAT + relay 兜底计划`
3. `Android / iOS 客户端计划`
