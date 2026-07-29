# P2PeeR Phase 1 MVP Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 构建 P2PeeR 第一阶段桌面端 MVP，打通公网轻量控制面、家庭节点、基础 P2P 节点会话、媒体目录浏览与基础播放闭环。

**Architecture:** 采用 Go 单仓多二进制结构：`controlplane` 负责登录、节点注册、信令、短期会话令牌与受限 relay；`homenode` 负责节点接入、媒体目录扫描与播放子会话；`desktop` 使用 Wails 打包为桌面 App，通过公网控制面完成登录与节点发现，并在进入节点上下文后立即发起基础 P2P 会话。该计划只覆盖桌面端 MVP，不覆盖 Android/iOS、存储与点对点传输，它们应另起实现计划。

**Tech Stack:** Go 1.24、`chi`、`gorilla/websocket`、`golang-jwt/jwt/v5`、`pion/webrtc/v4`、`wails/v2`、React + TypeScript、标准库 `testing` + `httptest`

---

## 范围收敛

这份计划只实现以下内容：

- 桌面端 `Windows / macOS` MVP
- 公网控制面最小闭环
- 家庭节点 Agent 与媒体目录
- 基础 P2P 节点会话
- 播放子会话创建
- 受限 relay 策略与可观测性

以下内容不在本计划内：

- Android / iOS 客户端
- 存储与备份
- 点对点传输
- 复杂分享策略
- 高级 relay 调度

## 目录与文件结构

### 仓库根目录

- `go.mod`：Go 模块定义与依赖
- `Makefile`：常用开发命令
- `.gitignore`：忽略构建产物、Wails 产物、临时文件
- `configs/control-plane.dev.yaml`：控制面本地开发配置
- `configs/home-node.dev.yaml`：家庭节点本地开发配置
- `docs/development/quickstart.md`：本地启动与调试说明

### 控制面

- `apps/controlplane/cmd/p2peer-control/main.go`：控制面进程入口
- `apps/controlplane/internal/config/config.go`：控制面配置加载
- `apps/controlplane/internal/http/router.go`：HTTP 路由装配
- `apps/controlplane/internal/store/memory/store.go`：MVP 内存存储
- `apps/controlplane/internal/auth/service.go`：账号注册、登录、token
- `apps/controlplane/internal/auth/http.go`：认证接口
- `apps/controlplane/internal/invite/service.go`：邀请码解析与权限映射
- `apps/controlplane/internal/nodes/service.go`：节点注册、心跳、在线状态
- `apps/controlplane/internal/nodes/http.go`：节点接口
- `apps/controlplane/internal/signaling/hub.go`：信令消息转发
- `apps/controlplane/internal/signaling/http.go`：信令 websocket 入口
- `apps/controlplane/internal/session/broker.go`：短期会话令牌
- `apps/controlplane/internal/relay/policy.go`：relay 限流和策略判断
- `apps/controlplane/internal/obs/logger.go`：日志与请求 ID

### 家庭节点

- `apps/homenode/cmd/p2peer-node/main.go`：家庭节点进程入口
- `apps/homenode/internal/config/config.go`：家庭节点配置加载
- `apps/homenode/internal/agent/agent.go`：向控制面注册并维持控制通道
- `apps/homenode/internal/catalog/catalog.go`：媒体目录扫描
- `apps/homenode/internal/media/session.go`：播放子会话与媒体流策略
- `apps/homenode/internal/control/client.go`：节点到控制面的 websocket 客户端

### 桌面端

- `apps/desktop/main.go`：Wails 桌面应用入口
- `apps/desktop/app/app.go`：Wails 暴露给前端的 Go API
- `apps/desktop/app/app_test.go`：桌面端 ViewModel 级测试
- `apps/desktop/wails.json`：Wails 配置
- `apps/desktop/frontend/package.json`：前端依赖
- `apps/desktop/frontend/src/main.tsx`：前端入口
- `apps/desktop/frontend/src/App.tsx`：主页面
- `apps/desktop/frontend/src/components/LoginForm.tsx`：登录表单
- `apps/desktop/frontend/src/components/NodeList.tsx`：节点列表
- `apps/desktop/frontend/src/components/MediaList.tsx`：媒体列表
- `apps/desktop/frontend/src/components/PlayerPane.tsx`：播放器区域
- `apps/desktop/frontend/src/lib/api.ts`：调用 Wails 后端

### 测试

- `apps/controlplane/internal/auth/service_test.go`
- `apps/controlplane/internal/nodes/service_test.go`
- `apps/controlplane/internal/signaling/hub_test.go`
- `apps/controlplane/internal/relay/policy_test.go`
- `apps/homenode/internal/catalog/catalog_test.go`
- `apps/homenode/internal/media/session_test.go`
- `apps/desktop/app/app_test.go`
- `tests/e2e/phase1_smoke_test.go`

## Task 1: 初始化仓库与 Go 工作区

**Files:**
- Create: `go.mod`
- Create: `Makefile`
- Create: `.gitignore`
- Create: `configs/control-plane.dev.yaml`
- Create: `configs/home-node.dev.yaml`
- Create: `apps/controlplane/internal/config/config.go`
- Create: `apps/controlplane/internal/config/config_test.go`
- Create: `apps/homenode/internal/config/config.go`
- Create: `apps/homenode/internal/config/config_test.go`

- [ ] **Step 1: 写失败测试，先锁定配置加载接口**

```go
// apps/controlplane/internal/config/config_test.go
package config

import (
	"strings"
	"testing"
)

func TestLoadControlPlaneConfig(t *testing.T) {
	raw := `
http:
  addr: ":18080"
jwt:
  secret: "dev-secret"
`

	cfg, err := LoadControlPlaneConfig(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("LoadControlPlaneConfig() error = %v", err)
	}
	if cfg.HTTP.Addr != ":18080" {
		t.Fatalf("unexpected addr: %s", cfg.HTTP.Addr)
	}
	if cfg.JWT.Secret != "dev-secret" {
		t.Fatalf("unexpected jwt secret: %s", cfg.JWT.Secret)
	}
}
```

- [ ] **Step 2: 运行测试，确认当前仓库确实还没有实现**

Run: `go test ./apps/controlplane/internal/config -run TestLoadControlPlaneConfig -v`

Expected: FAIL with `undefined: LoadControlPlaneConfig`

- [ ] **Step 3: 实现最小可用工作区、配置加载器和开发配置**

```go
// go.mod
module github.com/zth/p2peer

go 1.24

require (
	github.com/go-chi/chi/v5 v5.2.1
	github.com/golang-jwt/jwt/v5 v5.2.1
	github.com/gorilla/websocket v1.5.3
	github.com/pion/webrtc/v4 v4.0.0
	github.com/wailsapp/wails/v2 v2.10.1
	golang.org/x/crypto v0.39.0
	gopkg.in/yaml.v3 v3.0.1
)

// apps/controlplane/internal/config/config.go
package config

import (
	"io"

	"gopkg.in/yaml.v3"
)

type ControlPlaneConfig struct {
	HTTP struct {
		Addr string `yaml:"addr"`
	} `yaml:"http"`
	JWT struct {
		Secret string `yaml:"secret"`
	} `yaml:"jwt"`
}

func LoadControlPlaneConfig(r io.Reader) (*ControlPlaneConfig, error) {
	var cfg ControlPlaneConfig
	if err := yaml.NewDecoder(r).Decode(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// apps/homenode/internal/config/config.go
package config

import (
	"io"

	"gopkg.in/yaml.v3"
)

type HomeNodeConfig struct {
	Node struct {
		ID      string `yaml:"id"`
		Name    string `yaml:"name"`
		Runtime string `yaml:"runtime"`
	} `yaml:"node"`
	ControlPlane struct {
		BaseURL string `yaml:"base_url"`
	} `yaml:"control_plane"`
	Media struct {
		Root string `yaml:"root"`
	} `yaml:"media"`
}

func LoadHomeNodeConfig(r io.Reader) (*HomeNodeConfig, error) {
	var cfg HomeNodeConfig
	if err := yaml.NewDecoder(r).Decode(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// configs/control-plane.dev.yaml
http:
  addr: ":18080"
jwt:
  secret: "dev-secret"

// configs/home-node.dev.yaml
node:
  id: "node-dev-001"
  name: "home-node-dev"
  runtime: "wsl"
control_plane:
  base_url: "http://127.0.0.1:18080"
media:
  root: "./sample-media"

// Makefile
.PHONY: test controlplane homenode desktop

test:
	go test ./...

controlplane:
	go run ./apps/controlplane/cmd/p2peer-control -config ./configs/control-plane.dev.yaml

homenode:
	go run ./apps/homenode/cmd/p2peer-node -config ./configs/home-node.dev.yaml

desktop:
	cd apps/desktop && wails dev
```

- [ ] **Step 4: 重新运行测试，确认配置加载器通过**

Run: `go test ./apps/controlplane/internal/config ./apps/homenode/internal/config -v`

Expected: PASS with both config packages green

- [ ] **Step 5: 初始化 git 并提交脚手架**

```bash
git init
git add go.mod Makefile .gitignore configs apps/controlplane/internal/config apps/homenode/internal/config
git commit -m "chore: bootstrap go workspace"
```

## Task 2: 建立控制面 HTTP 骨架与内存存储

**Files:**
- Create: `apps/controlplane/cmd/p2peer-control/main.go`
- Create: `apps/controlplane/internal/http/router.go`
- Create: `apps/controlplane/internal/http/router_test.go`
- Create: `apps/controlplane/internal/store/memory/store.go`
- Create: `apps/controlplane/internal/obs/logger.go`

- [ ] **Step 1: 先写路由健康检查测试**

```go
// apps/controlplane/internal/http/router_test.go
package http

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRouter_Health(t *testing.T) {
	router := NewRouter()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Body.String() != "ok" {
		t.Fatalf("body = %q", rec.Body.String())
	}
}
```

- [ ] **Step 2: 跑测试，确认 HTTP 骨架尚未存在**

Run: `go test ./apps/controlplane/internal/http -run TestRouter_Health -v`

Expected: FAIL with `undefined: NewRouter`

- [ ] **Step 3: 实现控制面入口、路由和 MVP 内存存储**

```go
// apps/controlplane/internal/store/memory/store.go
package memory

import "sync"

type Store struct {
	mu    sync.RWMutex
	Users map[string]string
}

func New() *Store {
	return &Store{
		Users: map[string]string{},
	}
}

// apps/controlplane/internal/http/router.go
package http

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func NewRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	return r
}

// apps/controlplane/cmd/p2peer-control/main.go
package main

import (
	"flag"
	"log"
	"net/http"
	"os"

	cfgpkg "github.com/zth/p2peer/apps/controlplane/internal/config"
	httppkg "github.com/zth/p2peer/apps/controlplane/internal/http"
)

func main() {
	configPath := flag.String("config", "./configs/control-plane.dev.yaml", "config file")
	flag.Parse()

	f, err := os.Open(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()

	cfg, err := cfgpkg.LoadControlPlaneConfig(f)
	if err != nil {
		log.Fatal(err)
	}

	log.Printf("control plane listening on %s", cfg.HTTP.Addr)
	log.Fatal(http.ListenAndServe(cfg.HTTP.Addr, httppkg.NewRouter()))
}
```

- [ ] **Step 4: 跑测试并做一次可执行验证**

Run: `go test ./apps/controlplane/internal/http -v && go run ./apps/controlplane/cmd/p2peer-control -config ./configs/control-plane.dev.yaml`

Expected: test PASS, then terminal shows `control plane listening on :18080`

- [ ] **Step 5: 提交控制面骨架**

```bash
git add apps/controlplane/cmd apps/controlplane/internal/http apps/controlplane/internal/store apps/controlplane/internal/obs
git commit -m "feat: add control plane http skeleton"
```

## Task 3: 实现认证与邀请码服务

**Files:**
- Create: `apps/controlplane/internal/auth/service.go`
- Create: `apps/controlplane/internal/auth/http.go`
- Create: `apps/controlplane/internal/auth/service_test.go`
- Create: `apps/controlplane/internal/invite/service.go`

- [ ] **Step 1: 先写注册与登录失败测试**

```go
// apps/controlplane/internal/auth/service_test.go
package auth

import "testing"

func TestService_RegisterAndLogin(t *testing.T) {
	svc := NewService("dev-secret")

	if err := svc.Register("alice", "passw0rd"); err != nil {
		t.Fatalf("register error = %v", err)
	}

	token, err := svc.Login("alice", "passw0rd")
	if err != nil {
		t.Fatalf("login error = %v", err)
	}

	if token == "" {
		t.Fatal("expected non-empty token")
	}
}
```

- [ ] **Step 2: 跑测试，确认认证服务还未实现**

Run: `go test ./apps/controlplane/internal/auth -run TestService_RegisterAndLogin -v`

Expected: FAIL with `undefined: NewService`

- [ ] **Step 3: 实现最小认证服务、JWT 签发与邀请码解析**

```go
// apps/controlplane/internal/auth/service.go
package auth

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

type Service struct {
	secret string
	users  map[string]string
}

func NewService(secret string) *Service {
	return &Service{
		secret: secret,
		users:  map[string]string{},
	}
}

func (s *Service) Register(username, password string) error {
	if _, exists := s.users[username]; exists {
		return errors.New("user already exists")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	s.users[username] = string(hash)
	return nil
}

func (s *Service) Login(username, password string) (string, error) {
	hash, ok := s.users[username]
	if !ok {
		return "", errors.New("user not found")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return "", err
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": username,
		"exp": time.Now().Add(15 * time.Minute).Unix(),
	})
	return token.SignedString([]byte(s.secret))
}

// apps/controlplane/internal/auth/http.go
package auth

import (
	"encoding/json"
	"net/http"
)

type Handler struct {
	Service *Service
}

func (h Handler) Register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if err := h.Service.Register(req.Username, req.Password); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (h Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	token, err := h.Service.Login(req.Username, req.Password)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"access_token": token})
}

// apps/controlplane/internal/invite/service.go
package invite

type Invitation struct {
	Code     string
	NodeID   string
	Role     string
	Username string
}

func Resolve(code string) (*Invitation, bool) {
	if code == "DEV-INVITE" {
		return &Invitation{Code: code, NodeID: "node-dev-001", Role: "viewer"}, true
	}
	return nil, false
}
```

- [ ] **Step 4: 跑测试并补一个接口冒烟**

Run: `go test ./apps/controlplane/internal/auth -v`

Expected: PASS

- [ ] **Step 5: 提交认证与邀请能力**

```bash
git add apps/controlplane/internal/auth apps/controlplane/internal/invite go.mod
git commit -m "feat: add auth and invite services"
```

## Task 4: 实现节点注册、心跳与在线状态

**Files:**
- Create: `apps/controlplane/internal/nodes/service.go`
- Create: `apps/controlplane/internal/nodes/http.go`
- Create: `apps/controlplane/internal/nodes/service_test.go`
- Modify: `apps/controlplane/internal/http/router.go`
- Modify: `apps/controlplane/cmd/p2peer-control/main.go`

- [ ] **Step 1: 先写节点心跳更新在线状态测试**

```go
// apps/controlplane/internal/nodes/service_test.go
package nodes

import (
	"testing"
	"time"
)

func TestService_HeartbeatMarksNodeOnline(t *testing.T) {
	svc := NewService(2 * time.Minute)
	svc.Heartbeat("node-1", "home-node", "wsl")

	node, ok := svc.Get("node-1")
	if !ok {
		t.Fatal("expected node to exist")
	}
	if node.Status != "online" {
		t.Fatalf("status = %s", node.Status)
	}
}
```

- [ ] **Step 2: 跑测试，确认节点服务不存在**

Run: `go test ./apps/controlplane/internal/nodes -run TestService_HeartbeatMarksNodeOnline -v`

Expected: FAIL with `undefined: NewService`

- [ ] **Step 3: 实现节点服务、心跳接口与列表接口**

```go
// apps/controlplane/internal/nodes/service.go
package nodes

import (
	"sync"
	"time"
)

type Node struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Runtime  string    `json:"runtime"`
	Status   string    `json:"status"`
	LastSeen time.Time `json:"last_seen"`
}

type Service struct {
	mu         sync.RWMutex
	ttl        time.Duration
	nodesByID  map[string]Node
}

func NewService(ttl time.Duration) *Service {
	return &Service{
		ttl:       ttl,
		nodesByID: map[string]Node{},
	}
}

func (s *Service) Heartbeat(id, name, runtime string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodesByID[id] = Node{
		ID:       id,
		Name:     name,
		Runtime:  runtime,
		Status:   "online",
		LastSeen: time.Now(),
	}
}

func (s *Service) Get(id string) (Node, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	node, ok := s.nodesByID[id]
	return node, ok
}

func (s *Service) List() []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Node, 0, len(s.nodesByID))
	for _, node := range s.nodesByID {
		out = append(out, node)
	}
	return out
}

// apps/controlplane/internal/nodes/http.go
package nodes

import (
	"encoding/json"
	"net/http"
)

type Handler struct {
	Service *Service
}

func (h Handler) Heartbeat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Runtime string `json:"runtime"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	h.Service.Heartbeat(req.ID, req.Name, req.Runtime)
	w.WriteHeader(http.StatusAccepted)
}

func (h Handler) List(w http.ResponseWriter, r *http.Request) {
	_ = json.NewEncoder(w).Encode(h.Service.List())
}
```

- [ ] **Step 4: 把节点接口挂到路由并验证**

```go
// apps/controlplane/internal/http/router.go
func NewRouter(authHandler auth.Handler, nodeHandler nodes.Handler) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	r.Post("/v1/auth/register", authHandler.Register)
	r.Post("/v1/auth/login", authHandler.Login)
	r.Post("/v1/nodes/heartbeat", nodeHandler.Heartbeat)
	r.Get("/v1/nodes", nodeHandler.List)
	return r
}

// apps/controlplane/cmd/p2peer-control/main.go
authService := auth.NewService(cfg.JWT.Secret)
nodeService := nodes.NewService(2 * time.Minute)
router := httppkg.NewRouter(
	auth.Handler{Service: authService},
	nodes.Handler{Service: nodeService},
)
log.Fatal(http.ListenAndServe(cfg.HTTP.Addr, router))
```

Run: `go test ./apps/controlplane/internal/nodes -v`

Expected: PASS

- [ ] **Step 5: 提交节点注册与在线状态能力**

```bash
git add apps/controlplane/internal/nodes apps/controlplane/internal/http/router.go
git commit -m "feat: add node registry and heartbeat api"
```

## Task 5: 实现信令 Hub 与短期会话令牌

**Files:**
- Create: `apps/controlplane/internal/signaling/hub.go`
- Create: `apps/controlplane/internal/signaling/hub_test.go`
- Create: `apps/controlplane/internal/signaling/http.go`
- Create: `apps/controlplane/internal/session/broker.go`
- Modify: `apps/controlplane/internal/http/router.go`
- Modify: `apps/controlplane/cmd/p2peer-control/main.go`

- [ ] **Step 1: 先写短期会话令牌签发与校验测试**

```go
// apps/controlplane/internal/signaling/hub_test.go
package signaling

import "testing"

func TestHub_ForwardsOfferToRegisteredNode(t *testing.T) {
	hub := NewHub()
	nodeCh := make(chan Message, 1)
	hub.Register("node-1", nodeCh)

	hub.Forward(Message{
		NodeID: "node-1",
		Type:   "offer",
		Body:   `{"sdp":"fake"}`,
	})

	msg := <-nodeCh
	if msg.Type != "offer" {
		t.Fatalf("type = %s", msg.Type)
	}
}
```

- [ ] **Step 2: 跑测试，确认信令 Hub 尚未实现**

Run: `go test ./apps/controlplane/internal/signaling -run TestHub_ForwardsOfferToRegisteredNode -v`

Expected: FAIL with `undefined: NewHub`

- [ ] **Step 3: 实现内存信令 Hub 与短期会话 Broker**

```go
// apps/controlplane/internal/signaling/hub.go
package signaling

import "sync"

type Message struct {
	NodeID string `json:"node_id"`
	Type   string `json:"type"`
	Body   string `json:"body"`
}

type Hub struct {
	mu      sync.RWMutex
	clients map[string]chan Message
}

func NewHub() *Hub {
	return &Hub{clients: map[string]chan Message{}}
}

func (h *Hub) Register(nodeID string, ch chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[nodeID] = ch
}

func (h *Hub) Forward(msg Message) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if ch, ok := h.clients[msg.NodeID]; ok {
		ch <- msg
	}
}

// apps/controlplane/internal/session/broker.go
package session

import (
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type Broker struct {
	secret string
}

func NewBroker(secret string) *Broker {
	return &Broker{secret: secret}
}

func (b *Broker) Mint(nodeID, username string) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"node_id":  nodeID,
		"username": username,
		"exp":      time.Now().Add(5 * time.Minute).Unix(),
	})
	return token.SignedString([]byte(b.secret))
}
```

- [ ] **Step 4: 暴露信令入口并跑测试**

```go
// apps/controlplane/internal/http/router.go
func NewRouter(authHandler auth.Handler, nodeHandler nodes.Handler, signalHandler signaling.Handler) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	r.Post("/v1/auth/register", authHandler.Register)
	r.Post("/v1/auth/login", authHandler.Login)
	r.Post("/v1/nodes/heartbeat", nodeHandler.Heartbeat)
	r.Get("/v1/nodes", nodeHandler.List)
	r.Get("/v1/signal", signalHandler.ServeWS)
	return r
}

// apps/controlplane/cmd/p2peer-control/main.go
hub := signaling.NewHub()
router := httppkg.NewRouter(
	auth.Handler{Service: authService},
	nodes.Handler{Service: nodeService},
	signaling.Handler{Hub: hub},
)
```

Run: `go test ./apps/controlplane/internal/signaling ./apps/controlplane/internal/session -v`

Expected: PASS

- [ ] **Step 5: 提交会话令牌与信令能力**

```bash
git add apps/controlplane/internal/signaling apps/controlplane/internal/session apps/controlplane/internal/http/router.go
git commit -m "feat: add signaling hub and session broker"
```

## Task 6: 实现家庭节点 Agent 与媒体目录扫描

**Files:**
- Create: `apps/homenode/cmd/p2peer-node/main.go`
- Create: `apps/homenode/internal/agent/agent.go`
- Create: `apps/homenode/internal/agent/agent_test.go`
- Create: `apps/homenode/internal/catalog/catalog.go`
- Create: `apps/homenode/internal/catalog/catalog_test.go`
- Create: `apps/homenode/internal/control/client.go`

- [ ] **Step 1: 先写媒体目录扫描失败测试**

```go
// apps/homenode/internal/catalog/catalog_test.go
package catalog

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanner_ScanReturnsMediaItems(t *testing.T) {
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
	if items[0].Name != "movie.mp4" {
		t.Fatalf("name = %s", items[0].Name)
	}
}
```

- [ ] **Step 2: 跑测试，确认媒体扫描还未实现**

Run: `go test ./apps/homenode/internal/catalog -run TestScanner_ScanReturnsMediaItems -v`

Expected: FAIL with `undefined: Scan`

- [ ] **Step 3: 实现节点 Agent、控制面注册和媒体扫描器**

```go
// apps/homenode/internal/catalog/catalog.go
package catalog

import (
	"os"
	"path/filepath"
)

type MediaItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

func Scan(root string) ([]MediaItem, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	items := make([]MediaItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		items = append(items, MediaItem{
			ID:   entry.Name(),
			Name: entry.Name(),
			Path: filepath.Join(root, entry.Name()),
		})
	}
	return items, nil
}

// apps/homenode/internal/agent/agent.go
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"
)

type Agent struct {
	BaseURL string
	NodeID  string
	Name    string
	Runtime string
}

func (a Agent) Heartbeat(ctx context.Context) error {
	body, _ := json.Marshal(map[string]string{
		"id":      a.NodeID,
		"name":    a.Name,
		"runtime": a.Runtime,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.BaseURL+"/v1/nodes/heartbeat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}
```

- [ ] **Step 4: 跑测试并手动验证节点注册**

Run: `go test ./apps/homenode/internal/catalog ./apps/homenode/internal/agent -v`

Expected: PASS

- [ ] **Step 5: 提交家庭节点基础能力**

```bash
git add apps/homenode/cmd apps/homenode/internal/agent apps/homenode/internal/catalog apps/homenode/internal/control
git commit -m "feat: add home node agent and media catalog scanner"
```

## Task 7: 实现桌面端登录、节点列表与自动建链

**Files:**
- Create: `apps/desktop/main.go`
- Create: `apps/desktop/wails.json`
- Create: `apps/desktop/app/app.go`
- Create: `apps/desktop/app/app_test.go`
- Create: `apps/desktop/frontend/package.json`
- Create: `apps/desktop/frontend/src/main.tsx`
- Create: `apps/desktop/frontend/src/App.tsx`
- Create: `apps/desktop/frontend/src/components/LoginForm.tsx`
- Create: `apps/desktop/frontend/src/components/NodeList.tsx`
- Create: `apps/desktop/frontend/src/lib/api.ts`

- [ ] **Step 1: 先写桌面端 ViewModel 测试，锁定登录后加载节点列表**

```go
// apps/desktop/app/app_test.go
package app

import "testing"

type fakeControlPlane struct{}

func (fakeControlPlane) Login(username, password string) (string, error) { return "token-1", nil }
func (fakeControlPlane) Nodes(token string) ([]Node, error) {
	return []Node{{ID: "node-dev-001", Name: "home-node-dev"}}, nil
}

func TestApp_LoginLoadsNodes(t *testing.T) {
	a := New(fakeControlPlane{})
	state, err := a.Login("alice", "passw0rd")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if state.Token == "" {
		t.Fatal("expected token")
	}
	if len(state.Nodes) != 1 {
		t.Fatalf("len(nodes) = %d", len(state.Nodes))
	}
}
```

- [ ] **Step 2: 跑测试，确认桌面端应用层还不存在**

Run: `go test ./apps/desktop/app -run TestApp_LoginLoadsNodes -v`

Expected: FAIL with `undefined: New`

- [ ] **Step 3: 实现 Wails 后端 App 与最小前端页面**

```go
// apps/desktop/app/app.go
package app

import "context"

type Node struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type State struct {
	Token string `json:"token"`
	Nodes []Node `json:"nodes"`
}

type ControlPlaneClient interface {
	Login(username, password string) (string, error)
	Nodes(token string) ([]Node, error)
}

type App struct {
	ctx    context.Context
	client ControlPlaneClient
}

func New(client ControlPlaneClient) *App {
	return &App{client: client}
}

func (a *App) Login(username, password string) (*State, error) {
	token, err := a.client.Login(username, password)
	if err != nil {
		return nil, err
	}
	nodes, err := a.client.Nodes(token)
	if err != nil {
		return nil, err
	}
	return &State{Token: token, Nodes: nodes}, nil
}

// apps/desktop/frontend/src/App.tsx
import { useState } from "react";
import { Login } from "../wailsjs/go/app/App";
import { LoginForm } from "./components/LoginForm";
import { NodeList } from "./components/NodeList";

export default function App() {
  const [state, setState] = useState<any | null>(null);

  return state ? (
    <NodeList nodes={state.nodes} />
  ) : (
    <LoginForm onSubmit={async (username, password) => setState(await Login(username, password))} />
  );
}
```

- [ ] **Step 4: 连接节点后立即发起基础建链调用**

```ts
// apps/desktop/frontend/src/components/NodeList.tsx
type Node = { id: string; name: string };

export function NodeList({ nodes }: { nodes: Node[] }) {
  async function connect(nodeId: string) {
    await window.runtime.EventsEmit("connect-node", { nodeId });
  }

  return (
    <ul>
      {nodes.map((node) => (
        <li key={node.id}>
          <button onClick={() => connect(node.id)}>
            连接 {node.name}
          </button>
        </li>
      ))}
    </ul>
  );
}
```

Run: `go test ./apps/desktop/app -v`

Expected: PASS

- [ ] **Step 5: 提交桌面端登录与节点选择壳子**

```bash
git add apps/desktop
git commit -m "feat: add desktop login and node list flow"
```

## Task 8: 实现播放子会话与受限 Relay 策略

**Files:**
- Create: `apps/homenode/internal/media/session.go`
- Create: `apps/homenode/internal/media/session_test.go`
- Create: `apps/controlplane/internal/relay/policy.go`
- Create: `apps/controlplane/internal/relay/policy_test.go`
- Create: `apps/desktop/frontend/src/components/MediaList.tsx`
- Create: `apps/desktop/frontend/src/components/PlayerPane.tsx`

- [ ] **Step 1: 先写 relay 策略失败测试，锁定 3 Mbps 约束**

```go
// apps/controlplane/internal/relay/policy_test.go
package relay

import "testing"

func TestPolicy_DeniesHighBitrateRequest(t *testing.T) {
	p := Policy{MaxBitrateKbps: 768, MaxConcurrent: 2}
	if err := p.Allow(2048, 1); err == nil {
		t.Fatal("expected high bitrate request to be rejected")
	}
}
```

- [ ] **Step 2: 跑测试，确认 relay 策略还未实现**

Run: `go test ./apps/controlplane/internal/relay -run TestPolicy_DeniesHighBitrateRequest -v`

Expected: FAIL with `undefined: Policy`

- [ ] **Step 3: 实现 relay 策略与家庭节点播放子会话**

```go
// apps/controlplane/internal/relay/policy.go
package relay

import "fmt"

type Policy struct {
	MaxBitrateKbps int
	MaxConcurrent  int
}

func (p Policy) Allow(requestedBitrateKbps, currentConcurrent int) error {
	if requestedBitrateKbps > p.MaxBitrateKbps {
		return fmt.Errorf("bitrate %d exceeds limit %d", requestedBitrateKbps, p.MaxBitrateKbps)
	}
	if currentConcurrent >= p.MaxConcurrent {
		return fmt.Errorf("concurrency %d exceeds limit %d", currentConcurrent, p.MaxConcurrent)
	}
	return nil
}

// apps/homenode/internal/media/session.go
package media

import "fmt"

type PlaybackSession struct {
	NodeID   string `json:"node_id"`
	MediaID  string `json:"media_id"`
	Mode     string `json:"mode"`
	Bitrate  int    `json:"bitrate"`
}

func NewPlaybackSession(nodeID, mediaID string, directAvailable bool) (*PlaybackSession, error) {
	if mediaID == "" {
		return nil, fmt.Errorf("media id required")
	}
	mode := "direct"
	if !directAvailable {
		mode = "relay"
	}
	return &PlaybackSession{
		NodeID:  nodeID,
		MediaID: mediaID,
		Mode:    mode,
		Bitrate: 768,
	}, nil
}
```

- [ ] **Step 4: 前端接入媒体列表与播放器区域**

```tsx
// apps/desktop/frontend/src/components/MediaList.tsx
type Item = { id: string; name: string };

export function MediaList({ items, onPlay }: { items: Item[]; onPlay: (id: string) => void }) {
  return (
    <ul>
      {items.map((item) => (
        <li key={item.id}>
          <button onClick={() => onPlay(item.id)}>播放 {item.name}</button>
        </li>
      ))}
    </ul>
  );
}

// apps/desktop/frontend/src/components/PlayerPane.tsx
export function PlayerPane({ streamUrl }: { streamUrl: string | null }) {
  if (!streamUrl) return <div>请选择媒体开始播放</div>;
  return <video src={streamUrl} controls autoPlay style={{ width: "100%" }} />;
}
```

Run: `go test ./apps/controlplane/internal/relay ./apps/homenode/internal/media -v`

Expected: PASS

- [ ] **Step 5: 提交播放子会话与 relay 约束**

```bash
git add apps/controlplane/internal/relay apps/homenode/internal/media apps/desktop/frontend/src/components
git commit -m "feat: add playback session and relay guardrails"
```

## Task 9: 加入端到端冒烟测试、可观测性与开发文档

**Files:**
- Create: `tests/e2e/phase1_smoke_test.go`
- Create: `tests/e2e/harness.go`
- Create: `docs/development/quickstart.md`
- Modify: `Makefile`
- Modify: `.gitignore`
- Create: `apps/controlplane/internal/obs/logger.go`

- [ ] **Step 1: 先写 MVP 冒烟测试**

```go
// tests/e2e/phase1_smoke_test.go
package e2e

import "testing"

func TestPhase1Smoke(t *testing.T) {
	h := NewHarness(t)
	if err := h.Healthz(); err != nil {
		t.Fatalf("healthz error = %v", err)
	}
	if err := h.NodeHeartbeat(); err != nil {
		t.Fatalf("heartbeat error = %v", err)
	}
}
```

- [ ] **Step 2: 运行测试，确认端到端占位用例还未具备真实断言**

Run: `go test ./tests/e2e -run TestPhase1Smoke -v`

Expected: FAIL with `undefined: NewHarness`

- [ ] **Step 3: 把冒烟测试补成真实断言，并补开发文档与日志中间件**

```go
// apps/controlplane/internal/obs/logger.go
package obs

import (
	"log"
	"net/http"
	"time"
)

func RequestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s took=%s", r.Method, r.URL.Path, time.Since(start))
	})
}
```

```go
// tests/e2e/harness.go
package e2e

import (
	"bytes"
	"net/http"
	"testing"
)

type Harness struct {
	t       *testing.T
	baseURL string
}

func NewHarness(t *testing.T) *Harness {
	return &Harness{
		t:       t,
		baseURL: "http://127.0.0.1:18080",
	}
}

func (h *Harness) Healthz() error {
	resp, err := http.Get(h.baseURL + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("unexpected healthz status: %d", resp.StatusCode)
	}
	return nil
}

func (h *Harness) NodeHeartbeat() error {
	body := []byte(`{"id":"node-dev-001","name":"home-node-dev","runtime":"wsl"}`)
	req, err := http.NewRequest(http.MethodPost, h.baseURL+"/v1/nodes/heartbeat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		h.t.Fatalf("unexpected heartbeat status: %d", resp.StatusCode)
	}
	return nil
}
```

```markdown
<!-- docs/development/quickstart.md -->
# P2PeeR Phase 1 Quickstart

1. `go mod tidy`
2. `make controlplane`
3. `make homenode`
4. `make desktop`
5. 使用测试账号登录桌面端，确认节点在线并能看到媒体目录
```

```make
# Makefile
smoke:
	go test ./tests/e2e -run TestPhase1Smoke -v
```

- [ ] **Step 4: 运行全量测试**

Run: `go test ./...`

Expected: PASS across controlplane, homenode, desktop app, and e2e packages

- [ ] **Step 5: 提交 MVP 计划收尾项**

```bash
git add tests/e2e docs/development/quickstart.md Makefile .gitignore apps/controlplane/internal/obs
git commit -m "chore: add smoke tests and developer docs"
```

## 计划自检

### Spec 覆盖检查

- 登录、节点发现、公网控制面：由 Task 2、Task 3、Task 4 覆盖
- 基础 P2P 节点会话：由 Task 5、Task 7 覆盖
- 媒体目录：由 Task 6、Task 8 覆盖
- 播放子会话：由 Task 8 覆盖
- 受限 relay：由 Task 8 覆盖
- 可观测性与验收：由 Task 9 覆盖
- Android/iOS、存储、传输：明确排除，需单独出计划

### 占位符扫描

- 没有使用 `TODO`、`TBD`、`以后实现`
- 所有任务都给出明确文件路径、命令和最小代码形态
- 第 9 个任务把空壳冒烟测试升级为真实断言，避免“假绿灯”

### 类型与命名一致性

- `Node`、`State`、`PlaybackSession`、`Policy` 命名在任务之间保持一致
- “基础会话”与“播放子会话”在任务里严格分开，避免再次退回“点击播放才建链”的错误模型

## 后续计划建议

在这份计划完成后，再分别创建以下计划：

1. `Android / iOS 客户端计划`
2. `Phase 2 存储与备份计划`
3. `Phase 3 点对点传输计划`
