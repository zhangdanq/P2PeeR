package main

import (
	"context"
	"flag"
	"log"
	"os/signal"
	"syscall"

	"github.com/zth/p2peer/apps/homenode/internal/agent"
	"github.com/zth/p2peer/apps/homenode/internal/config"
	"github.com/zth/p2peer/apps/homenode/internal/control"
	homewebrtc "github.com/zth/p2peer/apps/homenode/internal/webrtc"
)

func main() {
	configPath := flag.String("config", "./configs/home-node.dev.yaml", "config file")
	flag.Parse()

	cfg, err := config.LoadHomeNodeConfigFile(*configPath)
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client := control.NewClient(cfg.ControlPlane.BaseURL, nil)
	sharedRoot := cfg.SharedRoot()
	manager, err := homewebrtc.NewManager(
		cfg.Node.ID,
		homewebrtc.WithSharedRoot(sharedRoot),
		homewebrtc.WithICEConfig(cfg.WebRTC),
	)
	if err != nil {
		log.Fatal(err)
	}
	nodeAgent := agent.New(
		cfg.Node.ID,
		cfg.Node.Name,
		cfg.Node.Runtime,
		sharedRoot,
		client,
		agent.WithWebRTCManager(manager),
	)

	log.Printf("home node %s starting against %s", cfg.Node.ID, cfg.ControlPlane.BaseURL)
	if err := nodeAgent.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
