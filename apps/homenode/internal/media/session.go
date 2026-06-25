package media

import "fmt"

const (
	ModeDirect = "direct"
	ModeRelay  = "relay"

	DefaultPlaybackBitrateKbps = 768
)

type PlaybackSession struct {
	NodeID      string `json:"node_id"`
	MediaID     string `json:"media_id"`
	Mode        string `json:"mode"`
	BitrateKbps int    `json:"bitrate_kbps"`
	Relay       bool   `json:"relay"`
}

func NewPlaybackSession(nodeID, mediaID string, directAvailable bool) (*PlaybackSession, error) {
	if nodeID == "" {
		return nil, fmt.Errorf("node id required")
	}
	if mediaID == "" {
		return nil, fmt.Errorf("media id required")
	}

	session := &PlaybackSession{
		NodeID:      nodeID,
		MediaID:     mediaID,
		Mode:        ModeDirect,
		BitrateKbps: DefaultPlaybackBitrateKbps,
	}

	if !directAvailable {
		session.Mode = ModeRelay
		session.Relay = true
	}

	return session, nil
}
