package config

import (
	"fmt"
	"io"
	"os"

	"github.com/zth/p2peer/apps/shared/webrtcconfig"
	"gopkg.in/yaml.v3"
)

type HomeNodeConfig struct {
	Node         NodeConfig             `yaml:"node"`
	ControlPlane ControlPlaneConfig     `yaml:"control_plane"`
	Media        MediaConfig            `yaml:"media"`
	Share        ShareConfig            `yaml:"share"`
	WebRTC       webrtcconfig.ICEConfig `yaml:"webrtc"`
}

type NodeConfig struct {
	ID      string `yaml:"id"`
	Name    string `yaml:"name"`
	Runtime string `yaml:"runtime"`
}

type ControlPlaneConfig struct {
	BaseURL string `yaml:"base_url"`
}

type MediaConfig struct {
	Root string `yaml:"root"`
}

// ShareConfig defines the single directory that is exposed through the P2P
// catalog and transfer DataChannel. Media.Root remains a backward-compatible
// fallback for existing deployments.
type ShareConfig struct {
	Name string `yaml:"name"`
	Root string `yaml:"root"`
}

func (c HomeNodeConfig) SharedRoot() string {
	if c.Share.Root != "" {
		return c.Share.Root
	}
	return c.Media.Root
}

func LoadHomeNodeConfig(r io.Reader) (*HomeNodeConfig, error) {
	var cfg HomeNodeConfig
	if err := yaml.NewDecoder(r).Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode home node config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func LoadHomeNodeConfigFile(path string) (*HomeNodeConfig, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open home node config: %w", err)
	}
	defer file.Close()

	return LoadHomeNodeConfig(file)
}

func (c HomeNodeConfig) Validate() error {
	if c.Node.ID == "" {
		return fmt.Errorf("node.id is required")
	}
	if c.Node.Name == "" {
		return fmt.Errorf("node.name is required")
	}
	if c.Node.Runtime == "" {
		return fmt.Errorf("node.runtime is required")
	}
	if c.ControlPlane.BaseURL == "" {
		return fmt.Errorf("control_plane.base_url is required")
	}
	if c.SharedRoot() == "" {
		return fmt.Errorf("share.root or media.root is required")
	}
	return nil
}
