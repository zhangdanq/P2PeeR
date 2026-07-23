package webrtcconfig

import (
	"strings"
	"unicode"

	pion "github.com/pion/webrtc/v4"
)

// ICEConfig is the stable configuration boundary shared by desktop and mobile
// clients. Callers provide transport policy; Pion-specific details stay in the
// core package so UI clients do not change when the WebRTC implementation does.
type ICEConfig struct {
	ICEServers     []string `json:"ice_servers" yaml:"ice_servers"`
	TURNUsername   string   `json:"turn_username,omitempty" yaml:"turn_username,omitempty"`
	TURNCredential string   `json:"turn_credential,omitempty" yaml:"turn_credential,omitempty"`
}

func ParseURLs(raw string) []string {
	return NormalizeURLs(strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	}))
}

func NormalizeURLs(urls []string) []string {
	seen := make(map[string]struct{}, len(urls))
	result := make([]string, 0, len(urls))
	for _, raw := range urls {
		url := strings.TrimSpace(raw)
		if url == "" {
			continue
		}
		if _, exists := seen[url]; exists {
			continue
		}
		seen[url] = struct{}{}
		result = append(result, url)
	}
	return result
}

func Configuration(urls []string) pion.Configuration {
	return ConfigurationFromICEConfig(ICEConfig{ICEServers: urls})
}

func ConfigurationFromICEConfig(config ICEConfig) pion.Configuration {
	urls := NormalizeURLs(config.ICEServers)
	if len(urls) == 0 {
		return pion.Configuration{}
	}

	stunURLs := make([]string, 0, len(urls))
	turnURLs := make([]string, 0, len(urls))
	for _, rawURL := range urls {
		lower := strings.ToLower(rawURL)
		if strings.HasPrefix(lower, "turn:") || strings.HasPrefix(lower, "turns:") {
			turnURLs = append(turnURLs, rawURL)
			continue
		}
		stunURLs = append(stunURLs, rawURL)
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
