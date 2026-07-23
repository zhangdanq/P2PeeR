package mobilecore

import (
	"encoding/json"
	"testing"
)

func TestNewClientRequiresControlPlaneURL(t *testing.T) {
	if _, err := NewClient(`{}`); err == nil {
		t.Fatal("expected missing control_plane_url to fail")
	}
}

func TestNewClientAcceptsVersionedJSONConfiguration(t *testing.T) {
	client, err := NewClient(`{
		"control_plane_url":"http://49.232.132.184:18080",
		"peer_id":"ios-test",
		"ice_servers":["stun:49.232.132.184:3478","turn:49.232.132.184:3479?transport=tcp"],
		"turn_username":"p2peer-client",
		"turn_credential":"secret"
	}`)
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	if client.APIVersion() != 1 {
		t.Fatalf("APIVersion() = %d", client.APIVersion())
	}
}

func TestEncodeResultProducesJSON(t *testing.T) {
	raw, err := encodeResult(map[string]any{"ok": true, "count": 2})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
}
