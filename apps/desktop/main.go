package main

import (
	"embed"
	"log"
	"os"

	desktopapp "github.com/zth/p2peer/apps/desktop/app"
	"github.com/zth/p2peer/apps/shared/webrtcconfig"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	controlPlaneURL := os.Getenv("P2PEER_CONTROLPLANE_URL")
	if controlPlaneURL == "" {
		controlPlaneURL = "http://127.0.0.1:18080"
	}

	iceServers := webrtcconfig.ParseURLs(os.Getenv("P2PEER_ICE_SERVERS"))
	application := desktopapp.New(
		desktopapp.NewHTTPControlPlaneClient(controlPlaneURL),
		desktopapp.WithWebRTCICEServers(iceServers),
	)

	err := wails.Run(&options.App{
		Title:     "P2PeeR",
		Width:     1024,
		Height:    768,
		MinWidth:  900,
		MinHeight: 600,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup: application.Startup,
		Bind: []interface{}{
			application,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
