package webrtc

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	pion "github.com/pion/webrtc/v4"
	"github.com/zth/p2peer/apps/homenode/internal/catalog"
	"github.com/zth/p2peer/apps/shared/protocol"
	"github.com/zth/p2peer/apps/shared/webrtcconfig"
)

const (
	controlDataChannelLabel = "control"
	catalogDataChannelLabel = "catalog"
)

type ManagerOption func(*Manager)

type catalogLister func(path string, limit int) ([]protocol.CatalogItem, error)

type Manager struct {
	nodeID string

	mu          sync.Mutex
	sessions    map[string]*session
	iceSink     func(sessionID string, candidateJSON string)
	catalogList catalogLister
	configuration pion.Configuration
}

type session struct {
	pc *pion.PeerConnection

	helloMu              sync.Mutex
	controlHelloSent     bool
	controlHelloReceived bool
	controlHelloOnce     sync.Once
	controlHelloDone     chan struct{}

	iceMu                 sync.Mutex
	remoteDescriptionSet  bool
	pendingRemoteICEQueue []pion.ICECandidateInit
}

func NewManager(nodeID string, opts ...ManagerOption) (*Manager, error) {
	if strings.TrimSpace(nodeID) == "" {
		return nil, fmt.Errorf("node id is required")
	}

	manager := &Manager{
		nodeID:   nodeID,
		sessions: make(map[string]*session),
		catalogList: func(string, int) ([]protocol.CatalogItem, error) {
			return nil, fmt.Errorf("catalog source is not configured")
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(manager)
		}
	}

	return manager, nil
}

func WithCatalogRoot(root string) ManagerOption {
	root = strings.TrimSpace(root)
	return func(m *Manager) {
		if root == "" {
			return
		}
		m.catalogList = func(requestPath string, limit int) ([]protocol.CatalogItem, error) {
			targetRoot, err := resolveCatalogPath(root, requestPath)
			if err != nil {
				return nil, err
			}

			items, err := catalog.Scan(targetRoot)
			if err != nil {
				return nil, err
			}
			if limit <= 0 {
				limit = protocol.CatalogListDefaultLimit
			}
			if limit < len(items) {
				items = items[:limit]
			}
			return items, nil
		}
	}
}

func WithICEServers(urls []string) ManagerOption {
	return func(m *Manager) {
		m.configuration = webrtcconfig.Configuration(urls)
	}
}

func (m *Manager) SetLocalICECandidateSink(sink func(sessionID string, candidateJSON string)) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.iceSink = sink
}

func (m *Manager) WaitForControlHello(ctx context.Context, sessionID string) error {
	m.mu.Lock()
	sess := m.sessions[sessionID]
	m.mu.Unlock()
	if sess == nil {
		return fmt.Errorf("session %s not found", sessionID)
	}
	if sess.controlHelloCompleted() {
		return nil
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-sess.controlHelloDone:
		return nil
	}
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
	if err := sess.markRemoteDescriptionReady(); err != nil {
		return "", err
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

	sess, err := m.ensureSession(sessionID)
	if err != nil {
		return err
	}

	var candidate pion.ICECandidateInit
	if err := json.Unmarshal([]byte(candidateJSON), &candidate); err != nil {
		return fmt.Errorf("decode ice candidate: %w", err)
	}
	if strings.TrimSpace(candidate.Candidate) == "" {
		return fmt.Errorf("ice candidate is required")
	}

	if err := sess.addRemoteICECandidate(candidate); err != nil {
		return err
	}

	return nil
}

func (m *Manager) ensureSession(sessionID string) (*session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if existing := m.sessions[sessionID]; existing != nil {
		return existing, nil
	}

	pc, err := pion.NewPeerConnection(m.configuration)
	if err != nil {
		return nil, fmt.Errorf("create peer connection: %w", err)
	}

	sess := &session{
		pc:               pc,
		controlHelloDone: make(chan struct{}),
	}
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

	pc.OnDataChannel(func(dc *pion.DataChannel) {
		switch dc.Label() {
		case controlDataChannelLabel:
			dc.OnOpen(func() {
				if err := m.sendControlHello(sess, dc); err != nil {
					_ = m.closeSession(sessionID)
				}
			})

			dc.OnMessage(func(msg pion.DataChannelMessage) {
				if err := m.handleControlMessage(sess, msg.Data); err != nil {
					_ = m.closeSession(sessionID)
				}
			})
		case catalogDataChannelLabel:
			dc.OnMessage(func(msg pion.DataChannelMessage) {
				if err := m.handleCatalogMessage(dc, msg.Data); err != nil {
					_ = m.closeSession(sessionID)
				}
			})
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

func (m *Manager) sendControlHello(sess *session, dc *pion.DataChannel) error {
	raw, err := protocol.Encode(protocol.NewEnvelope(protocol.ControlHelloType, "", protocol.ControlHelloPayload{
		Role:            protocol.ControlRoleNode,
		ProtocolVersion: protocol.ProtocolVersion,
		NodeID:          m.nodeID,
	}))
	if err != nil {
		return fmt.Errorf("encode control hello: %w", err)
	}
	if err := dc.Send(raw); err != nil {
		return fmt.Errorf("send control hello: %w", err)
	}

	sess.markControlHelloSent()
	return nil
}

func (m *Manager) handleControlMessage(sess *session, raw []byte) error {
	msg, err := protocol.Decode(raw)
	if err != nil {
		return fmt.Errorf("decode control message: %w", err)
	}

	switch msg.Type {
	case protocol.ControlHelloType:
		var payload protocol.ControlHelloPayload
		if err := msg.DecodePayload(&payload); err != nil {
			return fmt.Errorf("decode control hello payload: %w", err)
		}
		if payload.ProtocolVersion != protocol.ProtocolVersion {
			return fmt.Errorf("control protocol version mismatch: remote=%d local=%d", payload.ProtocolVersion, protocol.ProtocolVersion)
		}
		sess.markControlHelloReceived()
		return nil
	default:
		return nil
	}
}

func (m *Manager) handleCatalogMessage(dc *pion.DataChannel, raw []byte) error {
	msg, err := protocol.Decode(raw)
	if err != nil {
		return fmt.Errorf("decode catalog message: %w", err)
	}

	switch msg.Type {
	case protocol.CatalogListRequestType:
		var payload protocol.CatalogListRequestPayload
		if err := msg.DecodePayload(&payload); err != nil {
			return fmt.Errorf("decode catalog list payload: %w", err)
		}

		items, err := m.listCatalog(payload.Path, payload.Limit)
		if err != nil {
			return m.sendCatalogError(dc, msg.RequestID, "catalog_list_failed", err.Error())
		}

		response, err := protocol.Encode(protocol.NewEnvelope(protocol.CatalogListResponseType, msg.RequestID, protocol.CatalogListResponsePayload{
			Items: items,
		}))
		if err != nil {
			return fmt.Errorf("encode catalog list response: %w", err)
		}
		if err := dc.Send(response); err != nil {
			return fmt.Errorf("send catalog list response: %w", err)
		}
		return nil
	default:
		return nil
	}
}

func (m *Manager) listCatalog(path string, limit int) ([]protocol.CatalogItem, error) {
	m.mu.Lock()
	list := m.catalogList
	m.mu.Unlock()
	if list == nil {
		return nil, fmt.Errorf("catalog source is not configured")
	}
	if strings.TrimSpace(path) == "" {
		path = "/"
	}
	return list(path, limit)
}

func (m *Manager) sendCatalogError(dc *pion.DataChannel, requestID, code, message string) error {
	raw, err := protocol.Encode(protocol.Envelope{
		Type:      protocol.CatalogErrorType,
		RequestID: requestID,
		Error: &protocol.ErrorBody{
			Code:    code,
			Message: message,
		},
	})
	if err != nil {
		return fmt.Errorf("encode catalog error: %w", err)
	}
	if err := dc.Send(raw); err != nil {
		return fmt.Errorf("send catalog error: %w", err)
	}
	return nil
}

func (s *session) markControlHelloSent() {
	s.helloMu.Lock()
	defer s.helloMu.Unlock()

	s.controlHelloSent = true
	s.finishControlHelloLocked()
}

func (s *session) markControlHelloReceived() {
	s.helloMu.Lock()
	defer s.helloMu.Unlock()

	s.controlHelloReceived = true
	s.finishControlHelloLocked()
}

func (s *session) finishControlHelloLocked() {
	if !s.controlHelloSent || !s.controlHelloReceived {
		return
	}
	s.controlHelloOnce.Do(func() {
		close(s.controlHelloDone)
	})
}

func (s *session) controlHelloCompleted() bool {
	s.helloMu.Lock()
	defer s.helloMu.Unlock()
	return s.controlHelloSent && s.controlHelloReceived
}

func (s *session) addRemoteICECandidate(candidate pion.ICECandidateInit) error {
	s.iceMu.Lock()
	if !s.remoteDescriptionSet {
		s.pendingRemoteICEQueue = append(s.pendingRemoteICEQueue, candidate)
		s.iceMu.Unlock()
		return nil
	}
	s.iceMu.Unlock()

	if err := s.pc.AddICECandidate(candidate); err != nil {
		return fmt.Errorf("add ice candidate: %w", err)
	}
	return nil
}

func (s *session) markRemoteDescriptionReady() error {
	s.iceMu.Lock()
	s.remoteDescriptionSet = true
	pending := append([]pion.ICECandidateInit(nil), s.pendingRemoteICEQueue...)
	s.pendingRemoteICEQueue = nil
	s.iceMu.Unlock()

	for _, candidate := range pending {
		if err := s.pc.AddICECandidate(candidate); err != nil {
			return fmt.Errorf("add pending ice candidate: %w", err)
		}
	}

	return nil
}

func resolveCatalogPath(root, requestPath string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve catalog root: %w", err)
	}

	requestPath = strings.TrimSpace(requestPath)
	if requestPath == "" || requestPath == "/" {
		return absRoot, nil
	}

	cleanRequest := filepath.Clean("/" + requestPath)
	candidate := filepath.Join(absRoot, filepath.FromSlash(strings.TrimPrefix(cleanRequest, "/")))
	absCandidate, err := filepath.Abs(candidate)
	if err != nil {
		return "", fmt.Errorf("resolve catalog path: %w", err)
	}

	rel, err := filepath.Rel(absRoot, absCandidate)
	if err != nil {
		return "", fmt.Errorf("compare catalog path: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("catalog path %q escapes root", requestPath)
	}

	return absCandidate, nil
}
