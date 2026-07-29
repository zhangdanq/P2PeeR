package webrtc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	pion "github.com/pion/webrtc/v4"
	"github.com/zth/p2peer/apps/homenode/internal/catalog"
	"github.com/zth/p2peer/apps/shared/protocol"
	"github.com/zth/p2peer/apps/shared/webrtcconfig"
)

const (
	controlDataChannelLabel  = "control"
	catalogDataChannelLabel  = "catalog"
	transferDataChannelLabel = "transfer"
	sshDataChannelLabel      = "ssh"
)

type ManagerOption func(*Manager)

type catalogLister func(path string, limit int) ([]protocol.CatalogItem, error)

type incomingTransferDataChannel interface {
	transferDataChannel
	Ordered() bool
	MaxRetransmits() *uint16
	MaxPacketLifeTime() *uint16
	OnMessage(func(pion.DataChannelMessage))
	Close() error
}

type incomingSSHDataChannel interface {
	sshDataChannel
	Ordered() bool
	MaxRetransmits() *uint16
	MaxPacketLifeTime() *uint16
	OnMessage(func(pion.DataChannelMessage))
	OnClose(func())
	OnError(func(error))
	Close() error
}

type Manager struct {
	nodeID string

	mu          sync.Mutex
	sessions    map[string]*session
	iceSink     func(sessionID string, candidateJSON string)
	catalogList catalogLister
	mediaRoot   string
	sshTarget   string
	iceConfig   webrtcconfig.ICEConfig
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

	transferMu      sync.Mutex
	transferHandler *nodeTransferHandler
	transferClosed  bool

	sshMu      sync.Mutex
	sshHandler *nodeSSHHandler
	sshClosed  bool
}

func NewManager(nodeID string, opts ...ManagerOption) (*Manager, error) {
	if strings.TrimSpace(nodeID) == "" {
		return nil, fmt.Errorf("node id is required")
	}

	manager := &Manager{
		nodeID:    nodeID,
		sessions:  make(map[string]*session),
		sshTarget: defaultSSHTarget,
		catalogList: func(string, int) ([]protocol.CatalogItem, error) {
			return nil, fmt.Errorf("catalog source is not configured")
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(manager)
		}
	}
	if err := validateSSHTarget(manager.sshTarget); err != nil {
		return nil, err
	}

	return manager, nil
}

func WithSSHTarget(address string) ManagerOption {
	return func(m *Manager) {
		if strings.TrimSpace(address) != "" {
			m.sshTarget = strings.TrimSpace(address)
		}
	}
}

func WithCatalogRoot(root string) ManagerOption {
	root = strings.TrimSpace(root)
	return func(m *Manager) {
		if root == "" {
			return
		}
		m.mediaRoot = root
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

// WithSharedRoot exposes one bounded directory for catalog listing and file
// transfer. WithCatalogRoot is kept for existing callers.
func WithSharedRoot(root string) ManagerOption {
	return WithCatalogRoot(root)
}

func WithICEServers(urls []string) ManagerOption {
	return func(m *Manager) {
		m.iceConfig = webrtcconfig.ICEConfig{ICEServers: urls}
	}
}

func WithICEConfig(config webrtcconfig.ICEConfig) ManagerOption {
	return func(m *Manager) {
		m.iceConfig = config
	}
}

func (m *Manager) SetLocalICECandidateSink(sink func(sessionID string, candidateJSON string)) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.iceSink = sink
}

// WaitForControlHello exposes protocol readiness for tests and callers that
// need to distinguish an ICE connection from a fully compatible P2PeeR peer.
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

// HandleOffer is the node's answerer half of negotiation. It returns an answer
// as soon as SetLocalDescription succeeds; remaining candidates are emitted by
// ensureSession's OnICECandidate callback as trickle ICE. Do not wait for ICE
// gathering here, otherwise restrictive networks can delay the answer enough
// for the desktop signaling timeout to expire.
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

	local := sess.pc.LocalDescription()
	if local == nil || strings.TrimSpace(local.SDP) == "" {
		return "", fmt.Errorf("local answer not ready")
	}

	return local.SDP, nil
}

// AddICECandidate accepts one JSON ICECandidateInit from the desktop. It is
// safe before HandleOffer completes because session.addRemoteICECandidate
// queues candidates until the remote description is installed.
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

// ensureSession returns the one peer connection for sessionID or creates it.
// All DataChannel callbacks are registered before SDP is applied so an early
// channel open cannot be missed during a fast LAN negotiation.
func (m *Manager) ensureSession(sessionID string) (*session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if existing := m.sessions[sessionID]; existing != nil {
		return existing, nil
	}

	pc, err := webrtcconfig.NewPeerConnection(m.iceConfig)
	if err != nil {
		return nil, fmt.Errorf("create peer connection: %w", err)
	}

	sess := &session{
		pc:               pc,
		controlHelloDone: make(chan struct{}),
		transferHandler:  newNodeTransferHandler(m.mediaRoot),
	}
	m.sessions[sessionID] = sess

	pc.OnICECandidate(func(candidate *pion.ICECandidate) {
		if candidate == nil {
			return
		}
		log.Printf("webrtc session %s local ICE candidate: %s", sessionID, candidate)

		raw, err := json.Marshal(candidate.ToJSON())
		if err != nil {
			return
		}

		m.mu.Lock()
		sink := m.iceSink
		m.mu.Unlock()
		if sink != nil {
			// raw is already JSON. The Agent wraps it in json.RawMessage before
			// writing the signal frame; re-marshalling it as a string would make
			// the desktop fail to decode ICECandidateInit.
			sink(sessionID, string(raw))
		}
	})
	pc.OnICEConnectionStateChange(func(state pion.ICEConnectionState) {
		log.Printf("webrtc session %s ICE state: %s", sessionID, state)
		if state == pion.ICEConnectionStateConnected || state == pion.ICEConnectionStateCompleted {
			transport := pc.SCTP().Transport().ICETransport()
			if pair, pairErr := transport.GetSelectedCandidatePair(); pairErr == nil && pair != nil {
				log.Printf("webrtc session %s selected ICE pair: %s", sessionID, pair)
			}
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
		case transferDataChannelLabel:
			_ = m.bindTransferDataChannel(sess, dc)
		case sshDataChannelLabel:
			_ = m.bindSSHDataChannel(sess, dc)
		}
	})

	return sess, nil
}

// closeSession removes the session from the lookup map before closing resources
// so callbacks triggered by pc.Close cannot find and close it a second time.
func (m *Manager) closeSession(sessionID string) error {
	m.mu.Lock()
	sess := m.sessions[sessionID]
	delete(m.sessions, sessionID)
	m.mu.Unlock()

	if sess == nil {
		return nil
	}

	closeErr := errors.Join(sess.closeTransfer(), sess.closeSSH())
	if sess.pc != nil {
		closeErr = errors.Join(closeErr, sess.pc.Close())
	}
	return closeErr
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

func (m *Manager) handleTransferDataChannelMessage(sess *session, dc transferDataChannel, msg pion.DataChannelMessage) error {
	if sess == nil {
		return fmt.Errorf("transfer session is required")
	}
	sess.transferMu.Lock()

	if sess.transferClosed {
		sess.transferMu.Unlock()
		return errors.New("transfer session is closed")
	}
	if sess.transferHandler == nil {
		sess.transferHandler = newNodeTransferHandler(m.mediaRoot)
	}
	handler := sess.transferHandler
	sess.transferMu.Unlock()

	return handler.Enqueue(dc, msg.IsString, msg.Data)
}

func (s *session) closeTransfer() error {
	if s == nil {
		return nil
	}

	s.transferMu.Lock()
	if s.transferClosed {
		s.transferMu.Unlock()
		return nil
	}
	s.transferClosed = true
	handler := s.transferHandler
	s.transferHandler = nil
	s.transferMu.Unlock()

	if handler == nil {
		return nil
	}
	return handler.Close()
}

func (m *Manager) bindTransferDataChannel(sess *session, dc incomingTransferDataChannel) error {
	var configErr error
	switch {
	case !dc.Ordered():
		configErr = errors.New("transfer data channel must be ordered")
	case dc.MaxRetransmits() != nil:
		configErr = errors.New("transfer data channel must not limit retransmits")
	case dc.MaxPacketLifeTime() != nil:
		configErr = errors.New("transfer data channel must not limit packet lifetime")
	}
	if configErr != nil {
		return errors.Join(configErr, dc.Close())
	}

	dc.OnMessage(func(msg pion.DataChannelMessage) {
		_ = m.handleTransferDataChannelMessage(sess, dc, msg)
	})
	return nil
}

func (m *Manager) handleSSHDataChannelMessage(sess *session, dc sshDataChannel, msg pion.DataChannelMessage) error {
	if sess == nil {
		return fmt.Errorf("SSH session is required")
	}
	sess.sshMu.Lock()
	if sess.sshClosed {
		sess.sshMu.Unlock()
		return errors.New("SSH session is closed")
	}
	if sess.sshHandler == nil {
		sess.sshHandler = newNodeSSHHandler(m.sshTarget, nil)
	}
	handler := sess.sshHandler
	sess.sshMu.Unlock()
	return handler.Enqueue(dc, msg.IsString, msg.Data)
}

func (m *Manager) bindSSHDataChannel(sess *session, dc incomingSSHDataChannel) error {
	var configErr error
	switch {
	case !dc.Ordered():
		configErr = errors.New("SSH data channel must be ordered")
	case dc.MaxRetransmits() != nil:
		configErr = errors.New("SSH data channel must not limit retransmits")
	case dc.MaxPacketLifeTime() != nil:
		configErr = errors.New("SSH data channel must not limit packet lifetime")
	}
	if configErr != nil {
		return errors.Join(configErr, dc.Close())
	}

	sess.sshMu.Lock()
	if sess.sshClosed {
		sess.sshMu.Unlock()
		return errors.Join(errors.New("SSH session is closed"), dc.Close())
	}
	if sess.sshHandler == nil {
		sess.sshHandler = newNodeSSHHandler(m.sshTarget, nil)
	}
	handler := sess.sshHandler
	sess.sshMu.Unlock()
	handler.Bind(dc)
	dc.OnClose(func() {
		handler.CloseChannel(dc)
	})
	dc.OnError(func(error) {
		handler.CloseChannel(dc)
	})
	dc.OnMessage(func(msg pion.DataChannelMessage) {
		if err := m.handleSSHDataChannelMessage(sess, dc, msg); err != nil {
			handler.CloseChannel(dc)
			_ = dc.Close()
		}
	})
	return nil
}

func (s *session) closeSSH() error {
	if s == nil {
		return nil
	}
	s.sshMu.Lock()
	if s.sshClosed {
		s.sshMu.Unlock()
		return nil
	}
	s.sshClosed = true
	handler := s.sshHandler
	s.sshHandler = nil
	s.sshMu.Unlock()
	if handler == nil {
		return nil
	}
	return handler.Close()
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

func validateSSHTarget(address string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil {
		return fmt.Errorf("invalid SSH target: %w", err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("SSH target must use a loopback IP address")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil {
		return fmt.Errorf("SSH target port must be numeric: %w", err)
	}
	if portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("SSH target port must be between 1 and 65535")
	}
	return nil
}
