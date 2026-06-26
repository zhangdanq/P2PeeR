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
	configPath := flag.String("config", "./configs/control-plane.dev.yaml", "config file")
	flag.Parse()

	cfg, err := cfgpkg.LoadControlPlaneConfigFile(*configPath)
	if err != nil {
		log.Fatal(err)
	}

	authService := auth.NewService(cfg.JWT.Secret)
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
