package config

import (
	"strings"
	"testing"
)

func TestLoadHomeNodeConfig(t *testing.T) {
	raw := `
node:
  id: "node-dev-001"
  name: "home-node-dev"
  runtime: "wsl"
control_plane:
  base_url: "http://127.0.0.1:18080"
media:
  root: "./sample-media"
`

	cfg, err := LoadHomeNodeConfig(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("LoadHomeNodeConfig() error = %v", err)
	}
	if cfg.Node.ID != "node-dev-001" {
		t.Fatalf("unexpected node id: %s", cfg.Node.ID)
	}
	if cfg.ControlPlane.BaseURL != "http://127.0.0.1:18080" {
		t.Fatalf("unexpected control plane url: %s", cfg.ControlPlane.BaseURL)
	}
	if cfg.Media.Root != "./sample-media" {
		t.Fatalf("unexpected media root: %s", cfg.Media.Root)
	}
}

func TestLoadHomeNodeConfig_ValidateRequiredFields(t *testing.T) {
	raw := `
node:
  id: "node-dev-001"
  name: "home-node-dev"
  runtime: "wsl"
media:
  root: "./sample-media"
`

	_, err := LoadHomeNodeConfig(strings.NewReader(raw))
	if err == nil {
		t.Fatal("expected error for missing control_plane.base_url")
	}
}
