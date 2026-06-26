package webrtc

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	pion "github.com/pion/webrtc/v4"
)

type Manager struct {
	nodeID string

	mu       sync.Mutex
	sessions map[string]*session
	iceSink  func(sessionID string, candidateJSON string)
}

type session struct {
	pc *pion.PeerConnection
}

func NewManager(nodeID string) (*Manager, error) {
	if strings.TrimSpace(nodeID) == "" {
		return nil, fmt.Errorf("node id is required")
	}

	return &Manager{
		nodeID:   nodeID,
		sessions: make(map[string]*session),
	}, nil
}

func (m *Manager) SetLocalICECandidateSink(sink func(sessionID string, candidateJSON string)) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.iceSink = sink
}

func (m *Manager) HandleOffer(sessionID string, offerSDP string) (string, error) {
	if strings.TrimSpace(sessionID) == "" {
		return "", fmt.Errorf("session id is required")
	}
	if strings.TrimSpace(offerSDP) == "" {
		return "", fmt.Errorf("offer sdp required")
	}

	sess, err := m.ensureSession(sessionID)
	if err != nil {
		return "", err
	}

	offer := pion.SessionDescription{
		Type: pion.SDPTypeOffer,
		SDP:  offerSDP,
	}
	if err := sess.pc.SetRemoteDescription(offer); err != nil {
		return "", fmt.Errorf("set remote description: %w", err)
	}

	answer, err := sess.pc.CreateAnswer(nil)
	if err != nil {
		return "", fmt.Errorf("create answer: %w", err)
	}
	if err := sess.pc.SetLocalDescription(answer); err != nil {
		return "", fmt.Errorf("set local description: %w", err)
	}

	<-pion.GatheringCompletePromise(sess.pc)

	local := sess.pc.LocalDescription()
	if local == nil || strings.TrimSpace(local.SDP) == "" {
		return "", fmt.Errorf("local answer not ready")
	}

	return local.SDP, nil
}

func (m *Manager) AddICECandidate(sessionID string, candidateJSON string) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("session id is required")
	}
	if strings.TrimSpace(candidateJSON) == "" {
		return fmt.Errorf("ice candidate is required")
	}

	m.mu.Lock()
	sess := m.sessions[sessionID]
	m.mu.Unlock()
	if sess == nil {
		return fmt.Errorf("session %s not found", sessionID)
	}

	var candidate pion.ICECandidateInit
	if err := json.Unmarshal([]byte(candidateJSON), &candidate); err != nil {
		return fmt.Errorf("decode ice candidate: %w", err)
	}
	if strings.TrimSpace(candidate.Candidate) == "" {
		return fmt.Errorf("ice candidate is required")
	}

	if err := sess.pc.AddICECandidate(candidate); err != nil {
		return fmt.Errorf("add ice candidate: %w", err)
	}

	return nil
}

func (m *Manager) ensureSession(sessionID string) (*session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if existing := m.sessions[sessionID]; existing != nil {
		return existing, nil
	}

	pc, err := pion.NewPeerConnection(pion.Configuration{})
	if err != nil {
		return nil, fmt.Errorf("create peer connection: %w", err)
	}

	sess := &session{pc: pc}
	m.sessions[sessionID] = sess

	pc.OnICECandidate(func(candidate *pion.ICECandidate) {
		if candidate == nil {
			return
		}

		raw, err := json.Marshal(candidate.ToJSON())
		if err != nil {
			return
		}

		m.mu.Lock()
		sink := m.iceSink
		m.mu.Unlock()
		if sink != nil {
			sink(sessionID, string(raw))
		}
	})

	pc.OnConnectionStateChange(func(state pion.PeerConnectionState) {
		switch state {
		case pion.PeerConnectionStateFailed, pion.PeerConnectionStateClosed:
			_ = m.closeSession(sessionID)
		}
	})

	return sess, nil
}

func (m *Manager) closeSession(sessionID string) error {
	m.mu.Lock()
	sess := m.sessions[sessionID]
	delete(m.sessions, sessionID)
	m.mu.Unlock()

	if sess == nil {
		return nil
	}
	return sess.pc.Close()
}
