// Package mobilecore exposes the versioned, gomobile-compatible facade used by
// iOS and Android. Platform code must depend on this package only, never on the
// internal WebRTC implementation.
package mobilecore

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	desktopapp "github.com/zth/p2peer/apps/desktop/app"
	"github.com/zth/p2peer/apps/shared/webrtcconfig"
)

const APIVersion = 1

type Config struct {
	ControlPlaneURL string   `json:"control_plane_url"`
	PeerID          string   `json:"peer_id,omitempty"`
	ICEServers      []string `json:"ice_servers,omitempty"`
	TURNUsername    string   `json:"turn_username,omitempty"`
	TURNCredential  string   `json:"turn_credential,omitempty"`
}

type Client struct {
	mu  sync.RWMutex
	app *desktopapp.App
}

// NewClient accepts JSON to keep the generated Obj-C and Java APIs stable when
// optional Core settings are added later.
func NewClient(configJSON string) (*Client, error) {
	var config Config
	if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
		return nil, fmt.Errorf("decode core config: %w", err)
	}
	config.ControlPlaneURL = strings.TrimSpace(config.ControlPlaneURL)
	if config.ControlPlaneURL == "" {
		return nil, errors.New("control_plane_url is required")
	}
	config.PeerID = strings.TrimSpace(config.PeerID)
	if config.PeerID == "" {
		config.PeerID = "p2peer-mobile"
	}

	control := desktopapp.NewHTTPControlPlaneClientWithPeerID(config.ControlPlaneURL, config.PeerID)
	coreApp := desktopapp.New(control, desktopapp.WithWebRTCConfiguration(config.PeerID, webrtcconfig.ICEConfig{
		ICEServers:     config.ICEServers,
		TURNUsername:   config.TURNUsername,
		TURNCredential: config.TURNCredential,
	}))
	return &Client{app: coreApp}, nil
}

func (c *Client) APIVersion() int { return APIVersion }

func (c *Client) Login(username, password string) (string, error) {
	coreApp, err := c.coreApp()
	if err != nil {
		return "", err
	}
	result, err := coreApp.Login(username, password)
	if err != nil {
		return "", err
	}
	return encodeResult(result)
}

func (c *Client) Nodes() (string, error) {
	coreApp, err := c.coreApp()
	if err != nil {
		return "", err
	}
	result, err := coreApp.Nodes()
	if err != nil {
		return "", err
	}
	return encodeResult(result)
}

func (c *Client) Connect(nodeID string) (string, error) {
	coreApp, err := c.coreApp()
	if err != nil {
		return "", err
	}
	result, err := coreApp.ConnectNode(nodeID)
	if err != nil {
		return "", err
	}
	return encodeResult(result)
}

func (c *Client) coreApp() (*desktopapp.App, error) {
	if c == nil {
		return nil, errors.New("core client is nil")
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.app == nil {
		return nil, errors.New("core client is closed")
	}
	return c.app, nil
}

func encodeResult(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
