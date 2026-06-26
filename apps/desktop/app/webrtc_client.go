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
)

const (
	connectionStateIdle           = "idle"
	connectionStateSignaling      = "signaling"
	connectionStateOffering       = "offering"
	connectionStateAwaitingAnswer = "awaiting_answer"
	connectionStateConnecting     = "connecting"
	connectionStateConnected      = "connected"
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
		nodeID:    nodeID,
		sessionID: c.newSessionID(nodeID),
		conn:      conn,
		pc:        pc,
	}

	c.setState(connectionStateSignaling)
	c.bindPeerConnectionCallbacks(session)

	controlDC, err := pc.CreateDataChannel(controlDataChannelLabel, nil)
	if err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("create control data channel: %w", err)
	}
	session.controlDC = controlDC

	catalogDC, err := pc.CreateDataChannel(catalogDataChannelLabel, nil)
	if err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("create catalog data channel: %w", err)
	}
	session.catalogDC = catalogDC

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
		if err := session.pc.AddICECandidate(candidate); err != nil {
			return fmt.Errorf("add ice candidate: %w", err)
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

func (c *WebRTCClient) clearSession(target *webrtcSession) {
	c.mu.Lock()
	if c.session == target {
		c.session = nil
	}
	c.mu.Unlock()
}

func (c *WebRTCClient) failSession(session *webrtcSession) {
	c.setState(connectionStateFailed)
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
