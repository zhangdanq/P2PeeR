package media

import (
	"fmt"
	"strings"

	"github.com/zth/p2peer/apps/shared/protocol"
)

const (
	ModeDirect = "direct"
	ModeRelay  = "relay"

	DefaultPlaybackBitrateKbps = 768
)

type PlaybackSession struct {
	NodeID            string `json:"node_id"`
	MediaID           string `json:"media_id"`
	Mode              string `json:"mode"`
	BitrateKbps       int    `json:"bitrate_kbps"`
	Relay             bool   `json:"relay"`
	PreferredDelivery string `json:"preferred_delivery"`
	RequiresTranscode bool   `json:"requires_transcode"`
}

func NewPlaybackSession(nodeID, mediaID string, directAvailable bool) (*PlaybackSession, error) {
	if strings.TrimSpace(nodeID) == "" {
		return nil, fmt.Errorf("node id required")
	}
	if strings.TrimSpace(mediaID) == "" {
		return nil, fmt.Errorf("media id required")
	}

	session := &PlaybackSession{
		NodeID:            nodeID,
		MediaID:           mediaID,
		Mode:              ModeDirect,
		BitrateKbps:       DefaultPlaybackBitrateKbps,
		PreferredDelivery: ModeDirect,
	}

	if !directAvailable {
		session.Mode = ModeRelay
		session.Relay = true
		session.PreferredDelivery = ModeRelay
	}

	return session, nil
}

func NewPlaybackSessionFromCatalogItem(nodeID string, item protocol.CatalogItem, directAvailable bool) (*PlaybackSession, error) {
	if !item.Playable {
		return nil, fmt.Errorf("media %s is not playable", item.MediaID)
	}

	session, err := NewPlaybackSession(nodeID, item.MediaID, directAvailable)
	if err != nil {
		return nil, err
	}

	if item.PlaybackProfile.EstimatedBitrateKbps > 0 {
		session.BitrateKbps = item.PlaybackProfile.EstimatedBitrateKbps
	}
	session.RequiresTranscode = item.PlaybackProfile.RequiresTranscode

	if preferred := strings.TrimSpace(item.PlaybackProfile.PreferredDelivery); preferred != "" {
		session.PreferredDelivery = preferred
		if !directAvailable && preferred == ModeDirect {
			session.PreferredDelivery = ModeRelay
		}
	}

	return session, nil
}
