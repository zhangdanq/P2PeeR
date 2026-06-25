package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/zth/p2peer/apps/controlplane/internal/auth"
	cfgpkg "github.com/zth/p2peer/apps/controlplane/internal/config"
	httppkg "github.com/zth/p2peer/apps/controlplane/internal/http"
)

func main() {
	configPath := flag.String("config", "./configs/control-plane.dev.yaml", "config file")
	flag.Parse()

	cfg, err := cfgpkg.LoadControlPlaneConfigFile(*configPath)
	if err != nil {
		log.Fatal(err)
	}

	authService := auth.NewService(cfg.JWT.Secret)
	router := httppkg.NewRouter(auth.Handler{Service: authService})

	log.Printf("control plane listening on %s", cfg.HTTP.Addr)
	log.Fatal(http.ListenAndServe(cfg.HTTP.Addr, router))
}
