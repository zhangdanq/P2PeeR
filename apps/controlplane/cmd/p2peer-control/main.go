package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/zth/p2peer/apps/controlplane/internal/auth"
	cfgpkg "github.com/zth/p2peer/apps/controlplane/internal/config"
	httppkg "github.com/zth/p2peer/apps/controlplane/internal/http"
	"github.com/zth/p2peer/apps/controlplane/internal/nodes"
	"github.com/zth/p2peer/apps/controlplane/internal/session"
	"github.com/zth/p2peer/apps/controlplane/internal/signaling"
)

func main() {
	// cmd 层不处理业务请求；它只把配置读入、创建各个服务并把它们
	// 交给 HTTP 路由。这样 auth、nodes、signaling 可以分别单测。
	configPath := flag.String("config", "./configs/control-plane.dev.yaml", "config file")
	flag.Parse()

	cfg, err := cfgpkg.LoadControlPlaneConfigFile(*configPath)
	if err != nil {
		log.Fatal(err)
	}

	// 用户文件保存的是 bcrypt 哈希，不是明文密码。传入空路径时仍可
	// 运行，但重启后账号会丢失，因此生产配置必须设置 users_file。
	authService, err := auth.NewPersistentService(cfg.JWT.Secret, cfg.Auth.UsersFile)
	if err != nil {
		log.Fatal(err)
	}
	// 心跳超过两分钟的节点不再列为在线；这只影响展示和信令可达性，
	// 不会中断已经建立的 WebRTC 数据通道。
	nodeService := nodes.NewService(2 * time.Minute)
	sessionBroker := session.NewBroker(cfg.JWT.Secret)
	signalingHub := signaling.NewHub()
	signalHandler := signaling.Handler{
		Hub:    signalingHub,
		Broker: sessionBroker,
	}
	router := httppkg.NewRouter(
		auth.Handler{Service: authService},
		nodes.Handler{Service: nodeService},
		signalHandler,
	)

	log.Printf("control plane listening on %s", cfg.HTTP.Addr)
	log.Fatal(http.ListenAndServe(cfg.HTTP.Addr, router))
}
