package webrtcconfig

import (
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"unicode"

	pion "github.com/pion/webrtc/v4"
	"gopkg.in/yaml.v3"
)

// DefaultSTUNURL is only the project development default. Production clients
// should load their own STUN/TURN values from webrtc.yaml or environment vars.
const DefaultSTUNURL = "stun:49.232.132.184:3478"

// ICEConfig is the configuration boundary shared by the desktop and home node.
// It keeps transport credentials out of UI/business code and is serialized as
// the `webrtc:` block in a home-node YAML file.
type ICEConfig struct {
	ICEServers     []string `yaml:"ice_servers" json:"ice_servers"`
	TURNUsername   string   `yaml:"turn_username,omitempty" json:"turn_username,omitempty"`
	TURNCredential string   `yaml:"turn_credential,omitempty" json:"turn_credential,omitempty"`
}

// Default returns a minimal direct-connect configuration. It intentionally has
// no TURN credential, so it cannot guarantee connectivity through restrictive
// NATs until callers add the self-hosted TURN entries.
func Default() ICEConfig {
	return ICEConfig{ICEServers: []string{DefaultSTUNURL}}
}

// ParseURLs accepts comma, semicolon, or whitespace separated values from an
// environment variable and normalizes them before use.
func ParseURLs(raw string) []string {
	return NormalizeURLs(strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	}))
}

// NormalizeURLs trims empty values and de-duplicates URLs while preserving the
// caller's order. ICE server order can affect which candidate gathers first.
func NormalizeURLs(urls []string) []string {
	seen := make(map[string]struct{}, len(urls))
	result := make([]string, 0, len(urls))
	for _, value := range urls {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func Configuration(urls []string) pion.Configuration {
	return ConfigurationFromICEConfig(ICEConfig{ICEServers: urls})
}

// ConfigurationFromICEConfig separates STUN and TURN because Pion requires
// TURN credentials on the server entry that contains TURN URLs. Supplying a
// password to a STUN-only entry is both unnecessary and misleading.
func ConfigurationFromICEConfig(config ICEConfig) pion.Configuration {
	var stunURLs []string
	var turnURLs []string
	for _, rawURL := range NormalizeURLs(config.ICEServers) {
		switch {
		case strings.HasPrefix(rawURL, "stun:") || strings.HasPrefix(rawURL, "stuns:"):
			stunURLs = append(stunURLs, rawURL)
		case strings.HasPrefix(rawURL, "turn:") || strings.HasPrefix(rawURL, "turns:"):
			turnURLs = append(turnURLs, rawURL)
		}
	}
	servers := make([]pion.ICEServer, 0, 2)
	if len(stunURLs) > 0 {
		servers = append(servers, pion.ICEServer{URLs: stunURLs})
	}
	if len(turnURLs) > 0 {
		servers = append(servers, pion.ICEServer{
			URLs:           turnURLs,
			Username:       strings.TrimSpace(config.TURNUsername),
			Credential:     config.TURNCredential,
			CredentialType: pion.ICECredentialTypePassword,
		})
	}
	return pion.Configuration{ICEServers: servers}
}

// NewPeerConnection creates a P2P connection without advertising addresses
// owned by Tailscale. LAN, public-reflexive, and self-hosted TURN candidates
// remain available, so disabling Tailscale does not affect connectivity.
func NewPeerConnection(config ICEConfig) (*pion.PeerConnection, error) {
	settings := pion.SettingEngine{}
	settings.SetIPFilter(allowCandidateIP)
	api := pion.NewAPI(pion.WithSettingEngine(settings))
	return api.NewPeerConnection(ConfigurationFromICEConfig(config))
}

// allowCandidateIP removes only Tailscale-owned addresses. LAN, public
// reflexive and self-hosted TURN candidates must remain available; filtering
// them would make P2P fail whenever a direct route is unavailable.
func allowCandidateIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ipv4 := ip.To4(); ipv4 != nil {
		// Tailscale IPv4 addresses occupy 100.64.0.0/10.
		return !(ipv4[0] == 100 && ipv4[1] >= 64 && ipv4[1] <= 127)
	}
	// Tailscale IPv6 addresses occupy fd7a:115c:a1e0::/48.
	return !(len(ip) == net.IPv6len && ip[0] == 0xfd && ip[1] == 0x7a && ip[2] == 0x11 && ip[3] == 0x5c && ip[4] == 0xa1 && ip[5] == 0xe0)
}

func Load(r io.Reader) (ICEConfig, error) {
	var config ICEConfig
	if err := yaml.NewDecoder(r).Decode(&config); err != nil {
		return ICEConfig{}, fmt.Errorf("decode ICE config: %w", err)
	}
	config.ICEServers = NormalizeURLs(config.ICEServers)
	return config, nil
}

func LoadFile(path string) (ICEConfig, error) {
	file, err := os.Open(path)
	if err != nil {
		return ICEConfig{}, fmt.Errorf("open ICE config: %w", err)
	}
	defer file.Close()
	return Load(file)
}
