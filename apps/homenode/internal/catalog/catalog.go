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
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve shared root: %w", err)
	}

	items := make([]MediaItem, 0)
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".p2peer-") {
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat shared item %q: %w", entry.Name(), err)
		}
		relativePath, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("resolve shared item path %q: %w", path, err)
		}
		logicalPath := filepath.ToSlash(relativePath)
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		kind := "file"
		playable := false
		profile := PlaybackProfile{PreferredDelivery: "download"}
		if _, supported := supportedExtensions[ext]; supported {
			kind = mediaKind(ext)
			playable = true
			profile = PlaybackProfile{
				RequiresTranscode:    false,
				PreferredDelivery:    preferredDeliveryForKind(kind),
				EstimatedBitrateKbps: media.DefaultPlaybackBitrateKbps,
			}
		}
		items = append(items, MediaItem{
			MediaID:         mediaID(logicalPath),
			Name:            entry.Name(),
			Path:            logicalPath,
			SizeBytes:       info.Size(),
			Kind:            kind,
			Container:       strings.TrimPrefix(ext, "."),
			DurationSec:     0,
			Playable:        playable,
			PlaybackProfile: profile,
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan shared root: %w", err)
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].Name < items[j].Name
	})

	return items, nil
}

func mediaID(path string) string {
	sum := sha1.Sum([]byte(path))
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
