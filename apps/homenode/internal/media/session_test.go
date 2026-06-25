package media

import "testing"

func TestNewPlaybackSession_UsesDirectModeWhenAvailable(t *testing.T) {
	session, err := NewPlaybackSession("node-1", "media-1", true)
	if err != nil {
		t.Fatalf("NewPlaybackSession() error = %v", err)
	}

	if session.Mode != ModeDirect {
		t.Fatalf("Mode = %s", session.Mode)
	}
	if session.Relay {
		t.Fatal("expected relay to be false")
	}
	if session.BitrateKbps != DefaultPlaybackBitrateKbps {
		t.Fatalf("BitrateKbps = %d", session.BitrateKbps)
	}
}

func TestNewPlaybackSession_FallsBackToRelay(t *testing.T) {
	session, err := NewPlaybackSession("node-1", "media-1", false)
	if err != nil {
		t.Fatalf("NewPlaybackSession() error = %v", err)
	}

	if session.Mode != ModeRelay {
		t.Fatalf("Mode = %s", session.Mode)
	}
	if !session.Relay {
		t.Fatal("expected relay to be true")
	}
}

func TestNewPlaybackSession_RequiresIdentifiers(t *testing.T) {
	if _, err := NewPlaybackSession("", "media-1", true); err == nil {
		t.Fatal("expected node id validation error")
	}
	if _, err := NewPlaybackSession("node-1", "", true); err == nil {
		t.Fatal("expected media id validation error")
	}
}
