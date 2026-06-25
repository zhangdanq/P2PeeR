package catalog

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

type MediaItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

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
		items = append(items, MediaItem{
			ID:   mediaID(entry.Name()),
			Name: entry.Name(),
			Path: fullPath,
			Size: info.Size(),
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
