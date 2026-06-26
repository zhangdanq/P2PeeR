package catalog

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/zth/p2peer/apps/homenode/internal/media"
	"github.com/zth/p2peer/apps/shared/protocol"
)

var supportedExtensions = map[string]struct{}{
	".avi":  {},
	".flac": {},
	".m4a":  {},
	".mkv":  {},
	".mov":  {},
	".mp3":  {},
	".mp4":  {},
	".wav":  {},
}

type PlaybackProfile = protocol.PlaybackProfile

type MediaItem = protocol.CatalogItem

func Scan(root string) ([]MediaItem, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read media root: %w", err)
	}

	items := make([]MediaItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if _, ok := supportedExtensions[ext]; !ok {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("stat media item %q: %w", entry.Name(), err)
		}

		fullPath := filepath.Join(root, entry.Name())
		kind := mediaKind(ext)
		items = append(items, MediaItem{
			MediaID:     mediaID(entry.Name()),
			Name:        entry.Name(),
			Path:        fullPath,
			SizeBytes:   info.Size(),
			Kind:        kind,
			Container:   strings.TrimPrefix(ext, "."),
			DurationSec: 0,
			Playable:    true,
			PlaybackProfile: PlaybackProfile{
				RequiresTranscode:    false,
				PreferredDelivery:    preferredDeliveryForKind(kind),
				EstimatedBitrateKbps: media.DefaultPlaybackBitrateKbps,
			},
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].Name < items[j].Name
	})

	return items, nil
}

func mediaID(name string) string {
	sum := sha1.Sum([]byte(name))
	return hex.EncodeToString(sum[:8])
}

func mediaKind(ext string) string {
	switch ext {
	case ".mp3", ".flac", ".wav", ".m4a":
		return "audio"
	default:
		return "video"
	}
}

func preferredDeliveryForKind(kind string) string {
	switch kind {
	case "audio":
		return "stream"
	default:
		return media.ModeDirect
	}
}
