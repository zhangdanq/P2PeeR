package testsupport

import (
	"context"

	homewebrtc "github.com/zth/p2peer/apps/homenode/internal/webrtc"
)

type WebRTCManager struct {
	inner *homewebrtc.Manager
}

func NewWebRTCManager(nodeID string) (*WebRTCManager, error) {
	manager, err := homewebrtc.NewManager(nodeID)
	if err != nil {
		return nil, err
	}

	return &WebRTCManager{inner: manager}, nil
}

func (m *WebRTCManager) HandleOffer(sessionID string, offerSDP string) (string, error) {
	return m.inner.HandleOffer(sessionID, offerSDP)
}

func (m *WebRTCManager) AddICECandidate(sessionID string, candidateJSON string) error {
	return m.inner.AddICECandidate(sessionID, candidateJSON)
}

func (m *WebRTCManager) SetLocalICECandidateSink(sink func(sessionID string, candidateJSON string)) {
	m.inner.SetLocalICECandidateSink(sink)
}

func (m *WebRTCManager) WaitForControlHello(ctx context.Context, sessionID string) error {
	return m.inner.WaitForControlHello(ctx, sessionID)
}
