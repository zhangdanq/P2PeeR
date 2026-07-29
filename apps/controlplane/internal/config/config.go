package config

import (
	"fmt"
	"io"
	"os"

	"gopkg.in/yaml.v3"
)

type ControlPlaneConfig struct {
	HTTP HTTPConfig `yaml:"http"`
	JWT  JWTConfig  `yaml:"jwt"`
	Auth AuthConfig `yaml:"auth"`
}

type HTTPConfig struct {
	Addr string `yaml:"addr"`
}

type JWTConfig struct {
	Secret string `yaml:"secret"`
}

type AuthConfig struct {
	UsersFile string `yaml:"users_file"`
}

func LoadControlPlaneConfig(r io.Reader) (*ControlPlaneConfig, error) {
	var cfg ControlPlaneConfig
	if err := yaml.NewDecoder(r).Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode control plane config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func LoadControlPlaneConfigFile(path string) (*ControlPlaneConfig, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open control plane config: %w", err)
	}
	defer file.Close()

	return LoadControlPlaneConfig(file)
}

func (c ControlPlaneConfig) Validate() error {
	if c.HTTP.Addr == "" {
		return fmt.Errorf("http.addr is required")
	}
	if c.JWT.Secret == "" {
		return fmt.Errorf("jwt.secret is required")
	}
	return nil
}
