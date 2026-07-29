package main

import (
	"context"
	"embed"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	desktopapp "github.com/zth/p2peer/apps/desktop/app"
	"github.com/zth/p2peer/apps/shared/webrtcconfig"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	controlPlaneURL := os.Getenv("P2PEER_CONTROLPLANE_URL")
	if controlPlaneURL == "" {
		controlPlaneURL = "http://49.232.132.184:18080"
	}

	iceConfig := webrtcconfig.Default()
	if homeDir, homeErr := os.UserHomeDir(); homeErr == nil {
		configPath := filepath.Join(homeDir, "Library", "Application Support", "P2PeeR", "webrtc.yaml")
		if loaded, loadErr := webrtcconfig.LoadFile(configPath); loadErr == nil {
			iceConfig = loaded
		} else if !os.IsNotExist(loadErr) {
			log.Printf("load private ICE config: %v", loadErr)
		}
	}
	if raw := os.Getenv("P2PEER_ICE_SERVERS"); raw != "" {
		iceConfig.ICEServers = webrtcconfig.ParseURLs(raw)
	}
	if value := os.Getenv("P2PEER_TURN_USERNAME"); value != "" {
		iceConfig.TURNUsername = value
	}
	if value := os.Getenv("P2PEER_TURN_PASSWORD"); value != "" {
		iceConfig.TURNCredential = value
	}
	application := desktopapp.New(
		desktopapp.NewHTTPControlPlaneClient(controlPlaneURL),
		desktopapp.WithWebRTCICEConfig(iceConfig),
		desktopapp.WithCredentialStore(desktopapp.NewKeychainCredentialStore()),
	)

	err := wails.Run(&options.App{
		Title:     "P2PeeR",
		Width:     1180,
		Height:    860,
		MinWidth:  900,
		MinHeight: 600,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup: application.Startup,
		OnDomReady: func(ctx context.Context) {
			runtime.WindowUnminimise(ctx)
			runtime.WindowCenter(ctx)
			runtime.WindowShow(ctx)
		},
		OnShutdown: application.Shutdown,
		Bind: []interface{}{
			application,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
