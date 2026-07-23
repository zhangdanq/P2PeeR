package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	pion "github.com/pion/webrtc/v4"
	"github.com/zth/p2peer/apps/shared/protocol"
	"github.com/zth/p2peer/apps/shared/webrtcconfig"
)

const (
	connectionStateIdle           = "idle"
	connectionStateSignaling      = "signaling"
	connectionStateOffering       = "offering"
	connectionStateAwaitingAnswer = "awaiting_answer"
	connectionStateConnecting     = "connecting"
	connectionStateConnected      = "connected"
	connectionStateCatalogLoading = "catalog_loading"
	connectionStateCatalogReady   = "catalog_ready"
	connectionStateFailed         = "failed"

	controlDataChannelLabel = "control"
	catalogDataChannelLabel = "catalog"
)

type signalConn interface {
	ReadJSON(v any) error
	WriteJSON(v any) error
	Close() error
}

type signalChannelOpener interface {
	OpenSignalChannel(ctx context.Context, token string) (signalConn, error)
}

type peerConnectionFactory func() (*pion.PeerConnection, error)
type sessionIDGenerator func(nodeID string) string

type WebRTCSessionStarter interface {
	StartSession(ctx context.Context, token, nodeID string) (*ConnectResult, error)
	RequestCatalog(ctx context.Context, path string) ([]protocol.CatalogItem, error)
	State() string
}

type WebRTCClientOption func(*WebRTCClient)

type WebRTCClient struct {
	peerID string

	signalOpener      signalChannelOpener
	newPeerConnection peerConnectionFactory
	newSessionID      sessionIDGenerator

	mu      sync.RWMutex
	state   string
	session *webrtcSession
}

type webrtcSession struct {
	nodeID    string
	sessionID string
	conn      signalConn
	pc        *pion.PeerConnection
	controlDC *pion.DataChannel
	catalogDC *pion.DataChannel

	helloMu              sync.Mutex
	controlHelloSent     bool
	controlHelloReceived bool
	controlHelloOnce     sync.Once
	controlHelloDone     chan struct{}

	catalogOpenOnce sync.Once
	catalogOpenDone chan struct{}
	requestMu       sync.Mutex
	requestSeq      int
	requests        map[string]chan catalogResult

	iceMu                 sync.Mutex
	remoteDescriptionSet  bool
	pendingRemoteICEQueue []pion.ICECandidateInit
}

type catalogResult struct {
	items []protocol.CatalogItem
	err   error
}

type signalMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	NodeID    string `json:"node_id"`
	PeerID    string `json:"peer_id"`
	Body      string `json:"body"`
}

type sessionDescriptionBody struct {
	Type string `json:"type,omitempty"`
	SDP  string `json:"sdp"`
}

func NewWebRTCClient(peerID string, signalOpener signalChannelOpener, opts ...WebRTCClientOption) *WebRTCClient {
	if strings.TrimSpace(peerID) == "" {
		peerID = defaultPeerID
	}

	client := &WebRTCClient{
		peerID:       peerID,
		signalOpener: signalOpener,
		state:        connectionStateIdle,
		newPeerConnection: func() (*pion.PeerConnection, error) {
			return pion.NewPeerConnection(pion.Configuration{})
		},
		newSessionID: defaultSessionID,
	}

	for _, opt := range opts {
		opt(client)
	}

	return client
}

func WithPeerConnectionFactory(factory peerConnectionFactory) WebRTCClientOption {
	return func(c *WebRTCClient) {
		if factory != nil {
			c.newPeerConnection = factory
		}
	}
}

func WithICEServers(urls []string) WebRTCClientOption {
	return WithICEConfig(webrtcconfig.ICEConfig{ICEServers: urls})
}

func WithICEConfig(config webrtcconfig.ICEConfig) WebRTCClientOption {
	configuration := webrtcconfig.ConfigurationFromICEConfig(config)
	return func(c *WebRTCClient) {
		c.newPeerConnection = func() (*pion.PeerConnection, error) {
			return pion.NewPeerConnection(configuration)
		}
	}
}

func WithSessionIDGenerator(generator sessionIDGenerator) WebRTCClientOption {
	return func(c *WebRTCClient) {
		if generator != nil {
			c.newSessionID = generator
		}
	}
}

func (c *WebRTCClient) StartSession(ctx context.Context, token, nodeID string) (*ConnectResult, error) {
	if strings.TrimSpace(nodeID) == "" {
		return nil, errors.New("node id is required")
	}
	if c.signalOpener == nil {
		return nil, errors.New("signal opener is not configured")
	}

	conn, err := c.signalOpener.OpenSignalChannel(ctx, token)
	if err != nil {
		c.setState(connectionStateFailed)
		return nil, fmt.Errorf("open signal channel: %w", err)
	}

	pc, err := c.newPeerConnection()
	if err != nil {
		_ = conn.Close()
		c.setState(connectionStateFailed)
		return nil, fmt.Errorf("create peer connection: %w", err)
	}

	session := &webrtcSession{
		nodeID:           nodeID,
		sessionID:        c.newSessionID(nodeID),
		conn:             conn,
		pc:               pc,
		controlHelloDone: make(chan struct{}),
		catalogOpenDone:  make(chan struct{}),
	}

	c.setState(connectionStateSignaling)
	c.bindPeerConnectionCallbacks(session)

	controlDC, err := pc.CreateDataChannel(controlDataChannelLabel, nil)
	if err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("create control data channel: %w", err)
	}
	session.controlDC = controlDC
	c.bindControlDataChannel(session, controlDC)

	catalogDC, err := pc.CreateDataChannel(catalogDataChannelLabel, nil)
	if err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("create catalog data channel: %w", err)
	}
	session.catalogDC = catalogDC
	c.bindCatalogDataChannel(session, catalogDC)

	c.setState(connectionStateOffering)
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("create offer: %w", err)
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("set local description: %w", err)
	}

	<-pion.GatheringCompletePromise(pc)

	local := pc.LocalDescription()
	if local == nil || strings.TrimSpace(local.SDP) == "" {
		c.failSession(session)
		return nil, errors.New("local offer is not ready")
	}

	if err := c.writeSignal(session, signalMessage{
		Type:      "webrtc.offer",
		SessionID: session.sessionID,
		NodeID:    nodeID,
		PeerID:    c.peerID,
		Body: mustMarshalSignalBody(sessionDescriptionBody{
			Type: "offer",
			SDP:  local.SDP,
		}),
	}); err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("send webrtc offer: %w", err)
	}

	c.swapSession(session)
	c.setState(connectionStateAwaitingAnswer)
	go c.readSignalLoop(session)

	return &ConnectResult{
		NodeID:  nodeID,
		Status:  c.State(),
		Message: "real webrtc offer sent; awaiting answer",
	}, nil
}

func (c *WebRTCClient) State() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

func (c *WebRTCClient) WaitForControlHello(ctx context.Context) error {
	session := c.currentSession()
	if session == nil {
		return errors.New("webrtc session is not ready")
	}
	if session.controlHelloCompleted() {
		return nil
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-session.controlHelloDone:
		return nil
	}
}

func (c *WebRTCClient) RequestCatalog(ctx context.Context, path string) ([]protocol.CatalogItem, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	session := c.currentSession()
	if session == nil {
		return nil, errors.New("webrtc session is not ready")
	}
	if err := c.WaitForControlHello(ctx); err != nil {
		return nil, fmt.Errorf("wait for control hello: %w", err)
	}
	if err := session.waitForCatalogOpen(ctx); err != nil {
		return nil, fmt.Errorf("wait for catalog data channel: %w", err)
	}

	if strings.TrimSpace(path) == "" {
		path = "/"
	}

	requestID, responseCh := session.registerCatalogRequest()
	defer session.unregisterCatalogRequest(requestID)

	raw, err := protocol.Encode(protocol.NewEnvelope(protocol.CatalogListRequestType, requestID, protocol.CatalogListRequestPayload{
		Path:  path,
		Limit: protocol.CatalogListDefaultLimit,
	}))
	if err != nil {
		return nil, fmt.Errorf("encode catalog request: %w", err)
	}

	c.setState(connectionStateCatalogLoading)
	if err := session.catalogDC.Send(raw); err != nil {
		c.setState(connectionStateFailed)
		return nil, fmt.Errorf("send catalog request: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-responseCh:
		if result.err != nil {
			c.setState(connectionStateConnected)
			return nil, result.err
		}
		c.setState(connectionStateCatalogReady)
		return result.items, nil
	}
}

func (c *WebRTCClient) bindPeerConnectionCallbacks(session *webrtcSession) {
	session.pc.OnConnectionStateChange(func(state pion.PeerConnectionState) {
		switch state {
		case pion.PeerConnectionStateConnecting:
			c.setState(connectionStateConnecting)
		case pion.PeerConnectionStateConnected:
			c.setState(connectionStateConnected)
		case pion.PeerConnectionStateDisconnected, pion.PeerConnectionStateFailed:
			c.setState(connectionStateFailed)
		case pion.PeerConnectionStateClosed:
			c.clearSession(session)
		}
	})

	session.pc.OnICECandidate(func(candidate *pion.ICECandidate) {
		if candidate == nil {
			return
		}

		raw, err := json.Marshal(candidate.ToJSON())
		if err != nil {
			return
		}
		_ = c.writeSignal(session, signalMessage{
			Type:      "webrtc.ice_candidate",
			SessionID: session.sessionID,
			NodeID:    session.nodeID,
			PeerID:    c.peerID,
			Body:      string(raw),
		})
	})
}

func (c *WebRTCClient) readSignalLoop(session *webrtcSession) {
	for {
		var msg signalMessage
		if err := session.conn.ReadJSON(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			c.setState(connectionStateFailed)
			return
		}

		if err := c.handleSignalMessage(session, msg); err != nil {
			c.setState(connectionStateFailed)
			return
		}
	}
}

func (c *WebRTCClient) handleSignalMessage(session *webrtcSession, msg signalMessage) error {
	switch msg.Type {
	case "webrtc.answer":
		var answer sessionDescriptionBody
		if err := decodeSignalBody(msg.Body, &answer); err != nil {
			return err
		}
		if strings.TrimSpace(answer.SDP) == "" {
			return errors.New("answer sdp is required")
		}
		if err := session.pc.SetRemoteDescription(pion.SessionDescription{
			Type: pion.SDPTypeAnswer,
			SDP:  answer.SDP,
		}); err != nil {
			return fmt.Errorf("set remote description: %w", err)
		}
		if err := session.markRemoteDescriptionReady(); err != nil {
			return err
		}
		c.setState(connectionStateConnecting)
		return nil
	case "webrtc.ice_candidate":
		var candidate pion.ICECandidateInit
		if err := decodeSignalBody(msg.Body, &candidate); err != nil {
			return err
		}
		if strings.TrimSpace(candidate.Candidate) == "" {
			return errors.New("ice candidate is required")
		}
		if err := session.addRemoteICECandidate(candidate); err != nil {
			return err
		}
		return nil
	case "webrtc.error":
		if strings.TrimSpace(msg.Body) == "" {
			return errors.New("remote webrtc error")
		}
		return errors.New(msg.Body)
	default:
		return nil
	}
}

func (c *WebRTCClient) bindControlDataChannel(session *webrtcSession, dc *pion.DataChannel) {
	dc.OnOpen(func() {
		if err := c.sendControlHello(session, dc); err != nil {
			c.failSession(session)
		}
	})

	dc.OnMessage(func(msg pion.DataChannelMessage) {
		if err := c.handleControlMessage(session, msg.Data); err != nil {
			c.failSession(session)
		}
	})
}

func (c *WebRTCClient) bindCatalogDataChannel(session *webrtcSession, dc *pion.DataChannel) {
	dc.OnOpen(func() {
		session.markCatalogOpen()
	})

	dc.OnMessage(func(msg pion.DataChannelMessage) {
		if err := c.handleCatalogMessage(session, msg.Data); err != nil {
			c.failSession(session)
		}
	})
}

func (c *WebRTCClient) sendControlHello(session *webrtcSession, dc *pion.DataChannel) error {
	raw, err := protocol.Encode(protocol.NewEnvelope(protocol.ControlHelloType, "", protocol.ControlHelloPayload{
		Role:            protocol.ControlRoleDesktop,
		ProtocolVersion: protocol.ProtocolVersion,
		PeerID:          c.peerID,
	}))
	if err != nil {
		return fmt.Errorf("encode control hello: %w", err)
	}
	if err := dc.Send(raw); err != nil {
		return fmt.Errorf("send control hello: %w", err)
	}

	session.markControlHelloSent()
	return nil
}

func (c *WebRTCClient) handleControlMessage(session *webrtcSession, raw []byte) error {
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
		session.markControlHelloReceived()
		return nil
	default:
		return nil
	}
}

func (c *WebRTCClient) handleCatalogMessage(session *webrtcSession, raw []byte) error {
	msg, err := protocol.Decode(raw)
	if err != nil {
		return fmt.Errorf("decode catalog message: %w", err)
	}

	switch msg.Type {
	case protocol.CatalogListResponseType:
		var payload protocol.CatalogListResponsePayload
		if err := msg.DecodePayload(&payload); err != nil {
			return fmt.Errorf("decode catalog response payload: %w", err)
		}
		session.completeCatalogRequest(msg.RequestID, catalogResult{items: payload.Items})
		return nil
	case protocol.CatalogErrorType:
		if msg.Error != nil && strings.TrimSpace(msg.Error.Message) != "" {
			session.completeCatalogRequest(msg.RequestID, catalogResult{err: errors.New(msg.Error.Message)})
			return nil
		}
		session.completeCatalogRequest(msg.RequestID, catalogResult{err: errors.New("remote catalog error")})
		return nil
	default:
		return nil
	}
}

func (c *WebRTCClient) writeSignal(session *webrtcSession, msg signalMessage) error {
	if session == nil || session.conn == nil {
		return errors.New("signal connection is not ready")
	}
	return session.conn.WriteJSON(msg)
}

func (c *WebRTCClient) setState(state string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state = state
}

func (c *WebRTCClient) swapSession(next *webrtcSession) {
	c.mu.Lock()
	prev := c.session
	c.session = next
	c.mu.Unlock()

	if prev != nil && prev != next {
		closeSession(prev)
	}
}

func (c *WebRTCClient) currentSession() *webrtcSession {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session
}

func (c *WebRTCClient) clearSession(target *webrtcSession) {
	c.mu.Lock()
	if c.session == target {
		c.session = nil
	}
	c.mu.Unlock()
	if target != nil {
		target.abortCatalogRequests(errors.New("webrtc session closed"))
	}
}

func (c *WebRTCClient) failSession(session *webrtcSession) {
	c.setState(connectionStateFailed)
	if session != nil {
		session.abortCatalogRequests(errors.New("webrtc session failed"))
	}
	closeSession(session)
}

func closeSession(session *webrtcSession) {
	if session == nil {
		return
	}
	if session.conn != nil {
		_ = session.conn.Close()
	}
	if session.pc != nil {
		_ = session.pc.Close()
	}
}

func decodeSignalBody(raw string, target any) error {
	if target == nil {
		return errors.New("target is required")
	}
	if strings.TrimSpace(raw) == "" {
		return errors.New("signal body is empty")
	}
	if err := json.Unmarshal([]byte(raw), target); err != nil {
		return fmt.Errorf("decode signal body: %w", err)
	}
	return nil
}

func mustMarshalSignalBody(body any) string {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func defaultSessionID(nodeID string) string {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		nodeID = "node"
	}
	return fmt.Sprintf("%s-%d", nodeID, time.Now().UnixNano())
}

func (s *webrtcSession) markControlHelloSent() {
	s.helloMu.Lock()
	defer s.helloMu.Unlock()

	s.controlHelloSent = true
	s.finishControlHelloLocked()
}

func (s *webrtcSession) markControlHelloReceived() {
	s.helloMu.Lock()
	defer s.helloMu.Unlock()

	s.controlHelloReceived = true
	s.finishControlHelloLocked()
}

func (s *webrtcSession) finishControlHelloLocked() {
	if !s.controlHelloSent || !s.controlHelloReceived {
		return
	}
	s.controlHelloOnce.Do(func() {
		close(s.controlHelloDone)
	})
}

func (s *webrtcSession) controlHelloCompleted() bool {
	s.helloMu.Lock()
	defer s.helloMu.Unlock()
	return s.controlHelloSent && s.controlHelloReceived
}

func (s *webrtcSession) markCatalogOpen() {
	s.catalogOpenOnce.Do(func() {
		close(s.catalogOpenDone)
	})
}

func (s *webrtcSession) waitForCatalogOpen(ctx context.Context) error {
	select {
	case <-s.catalogOpenDone:
		return nil
	default:
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.catalogOpenDone:
		return nil
	}
}

func (s *webrtcSession) registerCatalogRequest() (string, chan catalogResult) {
	s.requestMu.Lock()
	defer s.requestMu.Unlock()

	s.requestSeq++
	requestID := fmt.Sprintf("catalog-%d", s.requestSeq)
	if s.requests == nil {
		s.requests = make(map[string]chan catalogResult)
	}
	responseCh := make(chan catalogResult, 1)
	s.requests[requestID] = responseCh
	return requestID, responseCh
}

func (s *webrtcSession) unregisterCatalogRequest(requestID string) {
	s.requestMu.Lock()
	responseCh := s.requests[requestID]
	delete(s.requests, requestID)
	s.requestMu.Unlock()

	if responseCh != nil {
		close(responseCh)
	}
}

func (s *webrtcSession) completeCatalogRequest(requestID string, result catalogResult) {
	s.requestMu.Lock()
	responseCh := s.requests[requestID]
	if responseCh != nil {
		delete(s.requests, requestID)
	}
	s.requestMu.Unlock()

	if responseCh == nil {
		return
	}
	responseCh <- result
	close(responseCh)
}

func (s *webrtcSession) abortCatalogRequests(err error) {
	s.requestMu.Lock()
	requests := make([]chan catalogResult, 0, len(s.requests))
	for requestID, responseCh := range s.requests {
		requests = append(requests, responseCh)
		delete(s.requests, requestID)
	}
	s.requestMu.Unlock()

	for _, responseCh := range requests {
		responseCh <- catalogResult{err: err}
		close(responseCh)
	}
}

func (s *webrtcSession) addRemoteICECandidate(candidate pion.ICECandidateInit) error {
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

func (s *webrtcSession) markRemoteDescriptionReady() error {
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

func (c *HTTPControlPlaneClient) OpenSignalChannel(ctx context.Context, token string) (signalConn, error) {
	wsURL, err := websocketURL(c.baseURL, c.peerID)
	if err != nil {
		return nil, err
	}

	headers := http.Header{}
	if token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}

	conn, _, err := c.dialer.DialContext(ctx, wsURL, headers)
	if err != nil {
		return nil, err
	}
	return conn, nil
}
