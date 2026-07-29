package testsupport

import (
	"context"

	homewebrtc "github.com/zth/p2peer/apps/homenode/internal/webrtc"
)

type WebRTCManager struct {
	inner *homewebrtc.Manager
}

type Option func(*options)

type options struct {
	catalogRoot string
	sshTarget   string
}

func WithSSHTarget(address string) Option {
	return func(opts *options) {
		opts.sshTarget = address
	}
}

func WithCatalogRoot(root string) Option {
	return func(opts *options) {
		opts.catalogRoot = root
	}
}

func NewWebRTCManager(nodeID string, opts ...Option) (*WebRTCManager, error) {
	var cfg options
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	managerOpts := make([]homewebrtc.ManagerOption, 0, 1)
	if cfg.catalogRoot != "" {
		managerOpts = append(managerOpts, homewebrtc.WithCatalogRoot(cfg.catalogRoot))
	}
	if cfg.sshTarget != "" {
		managerOpts = append(managerOpts, homewebrtc.WithSSHTarget(cfg.sshTarget))
	}

	manager, err := homewebrtc.NewManager(nodeID, managerOpts...)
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
