package catalog

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanner_ScanReturnsSharedFilesAndMediaMetadata(t *testing.T) {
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
	if err := os.WriteFile(filepath.Join(dir, "subdir", "archive.zip"), []byte("shared-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".p2peer-part"), []byte("incomplete"), 0o600); err != nil {
		t.Fatal(err)
	}

	items, err := Scan(dir)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("len(items) = %d", len(items))
	}
	if items[0].Name != "archive.zip" {
		t.Fatalf("first item name = %s", items[0].Name)
	}
	if items[1].Name != "movie.mp4" {
		t.Fatalf("second item name = %s", items[1].Name)
	}
	if items[1].Path != "movie.mp4" {
		t.Fatalf("path = %s", items[1].Path)
	}
	if items[1].MediaID == "" {
		t.Fatal("expected non-empty media id")
	}
	if items[1].SizeBytes != int64(len("demo-video")) {
		t.Fatalf("size bytes = %d", items[1].SizeBytes)
	}
	if items[1].Kind != "video" {
		t.Fatalf("kind = %s", items[1].Kind)
	}
	if items[1].Container != "mp4" {
		t.Fatalf("container = %s", items[1].Container)
	}
	if !items[1].Playable {
		t.Fatal("expected video item to be playable")
	}
	if items[1].PlaybackProfile.PreferredDelivery != "direct" {
		t.Fatalf("preferred delivery = %s", items[1].PlaybackProfile.PreferredDelivery)
	}
	if items[1].PlaybackProfile.EstimatedBitrateKbps <= 0 {
		t.Fatalf("estimated bitrate = %d", items[1].PlaybackProfile.EstimatedBitrateKbps)
	}
	if items[2].Kind != "file" || items[2].Playable {
		t.Fatalf("notes item = %#v", items[2])
	}
	if items[2].PlaybackProfile.PreferredDelivery != "download" {
		t.Fatalf("preferred delivery = %s", items[2].PlaybackProfile.PreferredDelivery)
	}
	if items[3].Kind != "audio" {
		t.Fatalf("kind = %s", items[3].Kind)
	}
	if items[3].PlaybackProfile.PreferredDelivery != "stream" {
		t.Fatalf("preferred delivery = %s", items[3].PlaybackProfile.PreferredDelivery)
	}
	if items[0].Path != "subdir/archive.zip" || items[0].Kind != "file" {
		t.Fatalf("nested shared item = %#v", items[0])
	}
}

func TestScanReturnsLogicalRelativePath(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "movie.mp4"), []byte("movie"), 0o644); err != nil {
		t.Fatal(err)
	}

	items, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := items[0].Path; got != "movie.mp4" {
		t.Fatalf("Path = %q, want logical relative path", got)
	}
}
