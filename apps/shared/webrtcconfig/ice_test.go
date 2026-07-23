package webrtcconfig

import (
	"reflect"
	"testing"
)

func TestParseURLs(t *testing.T) {
	got := ParseURLs(" stun:49.232.132.184:3478,stun:49.232.132.184:3478; stun:backup.example:3478 ")
	want := []string{"stun:49.232.132.184:3478", "stun:backup.example:3478"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseURLs() = %#v, want %#v", got, want)
	}
}

func TestConfiguration(t *testing.T) {
	cfg := Configuration([]string{"stun:49.232.132.184:3478"})
	if len(cfg.ICEServers) != 1 {
		t.Fatalf("len(ICEServers) = %d, want 1", len(cfg.ICEServers))
	}
	if got := cfg.ICEServers[0].URLs; !reflect.DeepEqual(got, []string{"stun:49.232.132.184:3478"}) {
		t.Fatalf("URLs = %#v", got)
	}
}
