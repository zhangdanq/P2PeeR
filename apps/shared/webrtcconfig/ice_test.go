package webrtcconfig

import (
	"net"
	"reflect"
	"strings"
	"testing"
)

func TestParseURLs(t *testing.T) {
	want := []string{"stun:49.232.132.184:3478", "turn:49.232.132.184:3479?transport=udp"}
	got := ParseURLs(" stun:49.232.132.184:3478,turn:49.232.132.184:3479?transport=udp; stun:49.232.132.184:3478 ")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseURLs() = %#v, want %#v", got, want)
	}
}

func TestAllowCandidateIPExcludesTailscaleRanges(t *testing.T) {
	for _, raw := range []string{"100.64.0.1", "100.127.255.254", "fd7a:115c:a1e0::1"} {
		if allowCandidateIP(net.ParseIP(raw)) {
			t.Fatalf("allowCandidateIP(%s) = true, want false", raw)
		}
	}
	for _, raw := range []string{"192.168.112.94", "113.248.221.17", "fd00::1"} {
		if !allowCandidateIP(net.ParseIP(raw)) {
			t.Fatalf("allowCandidateIP(%s) = false, want true", raw)
		}
	}
}

func TestConfigurationFromICEConfig(t *testing.T) {
	cfg := ConfigurationFromICEConfig(ICEConfig{
		ICEServers:     []string{DefaultSTUNURL, "turn:49.232.132.184:3479?transport=udp", "turn:49.232.132.184:3479?transport=tcp"},
		TURNUsername:   "p2peer",
		TURNCredential: "secret",
	})
	if len(cfg.ICEServers) != 2 {
		t.Fatalf("len(ICEServers) = %d, want 2", len(cfg.ICEServers))
	}
	if got := cfg.ICEServers[1]; got.Username != "p2peer" || got.Credential != "secret" || len(got.URLs) != 2 {
		t.Fatalf("unexpected TURN server: %#v", got)
	}
}

func TestLoad(t *testing.T) {
	config, err := Load(strings.NewReader(`
ice_servers:
  - stun:49.232.132.184:3478
  - turn:49.232.132.184:3479?transport=udp
turn_username: p2peer
turn_credential: secret
`))
	if err != nil {
		t.Fatal(err)
	}
	if config.TURNUsername != "p2peer" || config.TURNCredential != "secret" || len(config.ICEServers) != 2 {
		t.Fatalf("unexpected config: %#v", config)
	}
}
