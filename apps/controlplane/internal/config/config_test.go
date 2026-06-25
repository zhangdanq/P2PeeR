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

func TestLoadControlPlaneConfig_ValidateRequiredFields(t *testing.T) {
	raw := `
http:
  addr: ":18080"
`

	_, err := LoadControlPlaneConfig(strings.NewReader(raw))
	if err == nil {
		t.Fatal("expected error for missing jwt.secret")
	}
}
