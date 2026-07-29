package media

import (
	"testing"

	"github.com/zth/p2peer/apps/shared/protocol"
)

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
	if session.PreferredDelivery != ModeDirect {
		t.Fatalf("PreferredDelivery = %s", session.PreferredDelivery)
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
	if session.PreferredDelivery != ModeRelay {
		t.Fatalf("PreferredDelivery = %s", session.PreferredDelivery)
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

func TestNewPlaybackSessionFromCatalogItem_UsesPlayableProfile(t *testing.T) {
	session, err := NewPlaybackSessionFromCatalogItem("node-1", protocol.CatalogItem{
		MediaID:  "media-1",
		Playable: true,
		PlaybackProfile: protocol.PlaybackProfile{
			RequiresTranscode:    true,
			PreferredDelivery:    "stream",
			EstimatedBitrateKbps: 1536,
		},
	}, true)
	if err != nil {
		t.Fatalf("NewPlaybackSessionFromCatalogItem() error = %v", err)
	}

	if session.MediaID != "media-1" {
		t.Fatalf("MediaID = %s", session.MediaID)
	}
	if session.BitrateKbps != 1536 {
		t.Fatalf("BitrateKbps = %d", session.BitrateKbps)
	}
	if session.PreferredDelivery != "stream" {
		t.Fatalf("PreferredDelivery = %s", session.PreferredDelivery)
	}
	if !session.RequiresTranscode {
		t.Fatal("expected RequiresTranscode to be true")
	}
}

func TestNewPlaybackSessionFromCatalogItem_RejectsUnplayableItem(t *testing.T) {
	if _, err := NewPlaybackSessionFromCatalogItem("node-1", protocol.CatalogItem{
		MediaID:  "media-1",
		Playable: false,
	}, true); err == nil {
		t.Fatal("expected unplayable item error")
	}
}
