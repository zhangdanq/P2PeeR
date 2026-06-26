package catalog

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanner_ScanReturnsMediaItems(t *testing.T) {
	dir := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "movie.mp4"), []byte("demo-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "song.mp3"), []byte("demo-audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignore-me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	items, err := Scan(dir)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("len(items) = %d", len(items))
	}
	if items[0].Name != "movie.mp4" {
		t.Fatalf("first item name = %s", items[0].Name)
	}
	if items[1].Name != "song.mp3" {
		t.Fatalf("second item name = %s", items[1].Name)
	}
	if filepath.Dir(items[0].Path) != dir {
		t.Fatalf("path dir = %s", filepath.Dir(items[0].Path))
	}
	if items[0].MediaID == "" {
		t.Fatal("expected non-empty media id")
	}
	if items[0].SizeBytes != int64(len("demo-video")) {
		t.Fatalf("size bytes = %d", items[0].SizeBytes)
	}
	if items[0].Kind != "video" {
		t.Fatalf("kind = %s", items[0].Kind)
	}
	if items[0].Container != "mp4" {
		t.Fatalf("container = %s", items[0].Container)
	}
	if !items[0].Playable {
		t.Fatal("expected video item to be playable")
	}
	if items[0].PlaybackProfile.PreferredDelivery != "direct" {
		t.Fatalf("preferred delivery = %s", items[0].PlaybackProfile.PreferredDelivery)
	}
	if items[0].PlaybackProfile.EstimatedBitrateKbps <= 0 {
		t.Fatalf("estimated bitrate = %d", items[0].PlaybackProfile.EstimatedBitrateKbps)
	}
	if items[1].Kind != "audio" {
		t.Fatalf("kind = %s", items[1].Kind)
	}
	if items[1].PlaybackProfile.PreferredDelivery != "stream" {
		t.Fatalf("preferred delivery = %s", items[1].PlaybackProfile.PreferredDelivery)
	}
}
