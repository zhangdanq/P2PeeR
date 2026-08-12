package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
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
	connectionStateReconnecting   = "reconnecting"
	connectionStateConnected      = "connected"
	connectionStateCatalogLoading = "catalog_loading"
	connectionStateCatalogReady   = "catalog_ready"
	connectionStateFailed         = "failed"

	controlDataChannelLabel  = "control"
	catalogDataChannelLabel  = "catalog"
	transferDataChannelLabel = "transfer"
	sshDataChannelLabel      = "ssh"

	defaultDisconnectGrace  = 10 * time.Second
	defaultReconnectDelay   = time.Second
	maxReconnectDelay       = 30 * time.Second
	reconnectAttemptTimeout = 20 * time.Second
	signalPongWait          = 60 * time.Second
	signalPingInterval      = 25 * time.Second
	signalWriteWait         = 10 * time.Second
)

type signalConn interface {
	ReadJSON(v any) error
	WriteJSON(v any) error
	Close() error
}

type websocketSignalConn interface {
	signalConn
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
	SetPongHandler(func(string) error)
	WriteControl(messageType int, data []byte, deadline time.Time) error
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

// WebRTCClient owns one desktop-to-node WebRTC session at a time. It creates
// the four named DataChannels before the offer so the node can attach matching
// handlers while processing that offer. The control-plane WebSocket is used
// only until WebRTC has exchanged its SDP and trickle ICE candidates.
type WebRTCClient struct {
	peerID string

	signalOpener      signalChannelOpener
	newPeerConnection peerConnectionFactory
	newSessionID      sessionIDGenerator

	mu      sync.RWMutex
	state   string
	session *webrtcSession

	disconnectGrace time.Duration

	reconnectMu             sync.Mutex
	reconnectGeneration     uint64
	reconnectRun            uint64
	reconnectToken          string
	reconnectNodeID         string
	reconnectCancel         context.CancelFunc
	reconnectInitialDelay   time.Duration
	reconnectMaximumDelay   time.Duration
	reconnectAttemptTimeout time.Duration
	closed                  bool
}

// webrtcSession groups all resources that must share one session ID. The
// per-feature "open" channels avoid racing a file/SSH/catalog request ahead of
// its corresponding DataChannel.OnOpen callback.
type webrtcSession struct {
	generation     uint64
	nodeID         string
	sessionID      string
	conn           signalConn
	signalWriteMu  sync.Mutex
	signalStop     chan struct{}
	signalStopOnce sync.Once
	pc             *pion.PeerConnection
	controlDC      *pion.DataChannel
	catalogDC      *pion.DataChannel
	transferDC     *pion.DataChannel
	transfer       *transferClient
	sshDC          *pion.DataChannel
	ssh            *sshTunnelClient

	helloMu              sync.Mutex
	controlHelloSent     bool
	controlHelloReceived bool
	controlHelloOnce     sync.Once
	controlHelloDone     chan struct{}

	catalogOpenOnce  sync.Once
	catalogOpenDone  chan struct{}
	transferOpenOnce sync.Once
	transferOpenDone chan struct{}
	sshOpenOnce      sync.Once
	sshOpenDone      chan struct{}
	doneOnce         sync.Once
	doneCh           chan struct{}
	doneErr          error
	teardownOnce     sync.Once
	teardownCh       chan sessionTeardownRequest
	teardownStop     chan struct{}
	teardownStopOnce sync.Once
	teardownDone     chan struct{}
	requestMu        sync.Mutex
	requestSeq       int
	requests         map[string]chan catalogResult

	iceMu                 sync.Mutex
	remoteDescriptionSet  bool
	pendingRemoteICEQueue []pion.ICECandidateInit

	disconnectMu    sync.Mutex
	disconnectTimer *time.Timer
	disconnectEpoch uint64
}

type sessionTeardownRequest struct {
	err       error
	failed    bool
	reconnect bool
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

// NewWebRTCClient prepares a client but does not open a socket. StartSession
// is intentionally separate so a new node selection always starts with a new
// PeerConnection and never reuses stale ICE state.
func NewWebRTCClient(peerID string, signalOpener signalChannelOpener, opts ...WebRTCClientOption) *WebRTCClient {
	if strings.TrimSpace(peerID) == "" {
		peerID = newDesktopPeerID()
	}

	client := &WebRTCClient{
		peerID:                  peerID,
		signalOpener:            signalOpener,
		state:                   connectionStateIdle,
		disconnectGrace:         defaultDisconnectGrace,
		reconnectInitialDelay:   defaultReconnectDelay,
		reconnectMaximumDelay:   maxReconnectDelay,
		reconnectAttemptTimeout: reconnectAttemptTimeout,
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

// Close releases the signaling socket, PeerConnection and every feature
// channel owned by the current session. App calls it before replacing a node
// connection and during shutdown so old sessions cannot keep goroutines or a
// duplicate signaling registration alive in the background.
func (c *WebRTCClient) Close() error {
	c.reconnectMu.Lock()
	c.closed = true
	c.reconnectGeneration++
	if c.reconnectCancel != nil {
		c.reconnectCancel()
		c.reconnectCancel = nil
	}
	c.reconnectMu.Unlock()

	c.mu.Lock()
	session := c.session
	c.session = nil
	c.state = connectionStateIdle
	c.mu.Unlock()
	if session == nil {
		return nil
	}

	err := errors.New("webrtc client closed")
	session.finish(err)
	session.abortCatalogRequests(err)
	session.closeTransfer(err)
	session.closeSSH(err)
	closeSession(session)
	return nil
}

// WithDisconnectGrace controls how long a transient ICE disconnection may
// recover before the session is treated as failed. Pion can reconnect on the
// same candidate pair after a short Wi-Fi or router interruption, so tearing
// down immediately would turn recoverable packet loss into a permanent outage.
func WithDisconnectGrace(grace time.Duration) WebRTCClientOption {
	return func(c *WebRTCClient) {
		if grace >= 0 {
			c.disconnectGrace = grace
		}
	}
}

// WithReconnectPolicy is primarily useful for tests and constrained
// deployments. Production defaults retry forever with 1-30 second backoff and
// give each complete signaling/ICE/control-handshake attempt 20 seconds.
func WithReconnectPolicy(initial, maximum, attemptTimeout time.Duration) WebRTCClientOption {
	return func(c *WebRTCClient) {
		if initial > 0 {
			c.reconnectInitialDelay = initial
		}
		if maximum > 0 {
			c.reconnectMaximumDelay = maximum
		}
		if c.reconnectMaximumDelay < c.reconnectInitialDelay {
			c.reconnectMaximumDelay = c.reconnectInitialDelay
		}
		if attemptTimeout > 0 {
			c.reconnectAttemptTimeout = attemptTimeout
		}
	}
}

func WithPeerConnectionFactory(factory peerConnectionFactory) WebRTCClientOption {
	return func(c *WebRTCClient) {
		if factory != nil {
			c.newPeerConnection = factory
		}
	}
}

func WithICEServers(urls []string) WebRTCClientOption {
	config := webrtcconfig.ICEConfig{ICEServers: urls}
	return func(c *WebRTCClient) {
		c.newPeerConnection = func() (*pion.PeerConnection, error) {
			return webrtcconfig.NewPeerConnection(config)
		}
	}
}

// WithICEConfig injects the shared STUN/TURN configuration. Keeping this as an
// option lets tests supply an isolated PeerConnection factory and keeps secrets
// outside the WebRTC session implementation.
func WithICEConfig(config webrtcconfig.ICEConfig) WebRTCClientOption {
	return func(c *WebRTCClient) {
		c.newPeerConnection = func() (*pion.PeerConnection, error) {
			return webrtcconfig.NewPeerConnection(config)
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

// StartSession performs the offerer half of WebRTC negotiation. It gathers the
// desktop's initial candidates into the offer, sends it through the signaling
// WebSocket, then continues receiving the node answer and trickle candidates
// asynchronously in readSignalLoop.
func (c *WebRTCClient) StartSession(ctx context.Context, token, nodeID string) (*ConnectResult, error) {
	generation, err := c.setReconnectTarget(token, nodeID)
	if err != nil {
		return nil, err
	}
	return c.startSession(ctx, token, nodeID, generation)
}

func (c *WebRTCClient) startSession(ctx context.Context, token, nodeID string, generation uint64) (*ConnectResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(nodeID) == "" {
		return nil, errors.New("node id is required")
	}
	if c.signalOpener == nil {
		return nil, errors.New("signal opener is not configured")
	}

	conn, err := c.signalOpener.OpenSignalChannel(ctx, token)
	if err != nil {
		c.setStateForGeneration(generation, connectionStateFailed)
		return nil, fmt.Errorf("open signal channel: %w", err)
	}
	if err := configureSignalKeepalive(conn); err != nil {
		_ = conn.Close()
		c.setStateForGeneration(generation, connectionStateFailed)
		return nil, fmt.Errorf("configure signal keepalive: %w", err)
	}

	pc, err := c.newPeerConnection()
	if err != nil {
		_ = conn.Close()
		c.setStateForGeneration(generation, connectionStateFailed)
		return nil, fmt.Errorf("create peer connection: %w", err)
	}

	session := &webrtcSession{
		generation:       generation,
		nodeID:           nodeID,
		sessionID:        c.newSessionID(nodeID),
		conn:             conn,
		signalStop:       make(chan struct{}),
		pc:               pc,
		controlHelloDone: make(chan struct{}),
		catalogOpenDone:  make(chan struct{}),
		transferOpenDone: make(chan struct{}),
		sshOpenDone:      make(chan struct{}),
		doneCh:           make(chan struct{}),
		teardownCh:       make(chan sessionTeardownRequest, 1),
		teardownStop:     make(chan struct{}),
		teardownDone:     make(chan struct{}),
	}
	c.startSignalKeepalive(session)
	c.startSessionTeardownWorker(session)

	c.setStateForGeneration(generation, connectionStateSignaling)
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

	transferDC, err := pc.CreateDataChannel(transferDataChannelLabel, nil)
	if err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("create transfer data channel: %w", err)
	}
	session.transferDC = transferDC
	session.transfer = newTransferClient(transferDC)
	c.bindTransferDataChannel(session, transferDC)

	sshDC, err := pc.CreateDataChannel(sshDataChannelLabel, nil)
	if err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("create SSH data channel: %w", err)
	}
	session.sshDC = sshDC
	session.ssh = newSSHTunnelClient(sshDC)
	c.bindSSHDataChannel(session, sshDC)

	c.setStateForGeneration(generation, connectionStateOffering)
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("create offer: %w", err)
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		c.failSession(session)
		return nil, fmt.Errorf("set local description: %w", err)
	}

	// The offerer waits for its initial gather so older nodes receive enough
	// candidates in SDP. The answerer deliberately does not wait; it sends its
	// answer promptly and forwards later candidates through trickle ICE.
	select {
	case <-ctx.Done():
		c.failSessionWithError(session, ctx.Err())
		return nil, fmt.Errorf("gather local ICE candidates: %w", ctx.Err())
	case <-pion.GatheringCompletePromise(pc):
	}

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
	if err := ctx.Err(); err != nil {
		c.failSessionWithError(session, err)
		return nil, err
	}
	if !c.isReconnectGenerationCurrent(generation) {
		c.failSessionWithError(session, errors.New("webrtc connection attempt was superseded"))
		return nil, errors.New("webrtc connection attempt was superseded")
	}

	c.swapSession(session)
	c.setStateForGeneration(generation, connectionStateAwaitingAnswer)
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

// WaitForControlHello is the protocol-level readiness gate. A PeerConnection
// can be connected while a mismatched/old node has not completed the P2PeeR
// control handshake, so higher-level operations must wait for this separately.
func (c *WebRTCClient) WaitForControlHello(ctx context.Context) error {
	session := c.currentSession()
	if session == nil {
		return errors.New("webrtc session is not ready")
	}
	return session.waitForControlHello(ctx)
}

func (c *WebRTCClient) UploadFile(ctx context.Context, localPath, remoteName string, progress TransferProgress) (*TransferUpdate, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	session := c.currentSession()
	if session == nil || session.transfer == nil {
		return nil, errors.New("webrtc session is not ready")
	}
	if err := c.WaitForControlHello(ctx); err != nil {
		return nil, fmt.Errorf("wait for control hello: %w", err)
	}
	if err := session.waitForTransferOpen(ctx); err != nil {
		return nil, fmt.Errorf("wait for transfer data channel: %w", err)
	}
	return session.transfer.upload(ctx, localPath, remoteName, progress)
}

func (c *WebRTCClient) DownloadFile(ctx context.Context, remotePath, destination string, progress TransferProgress) (*TransferUpdate, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	session := c.currentSession()
	if session == nil || session.transfer == nil {
		return nil, errors.New("webrtc session is not ready")
	}
	if err := c.WaitForControlHello(ctx); err != nil {
		return nil, fmt.Errorf("wait for control hello: %w", err)
	}
	if err := session.waitForTransferOpen(ctx); err != nil {
		return nil, fmt.Errorf("wait for transfer data channel: %w", err)
	}
	return session.transfer.download(ctx, remotePath, destination, progress)
}

func (c *WebRTCClient) CancelTransfer(transferID string) error {
	session := c.currentSession()
	if session == nil || session.transfer == nil {
		return errors.New("webrtc session is not ready")
	}
	return session.transfer.cancel(transferID, "user_cancelled")
}

func (c *WebRTCClient) StartSSHTunnel(ctx context.Context, username string, progress SSHProgress) (*SSHTunnelInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	session := c.currentSession()
	if session == nil || session.ssh == nil {
		return nil, errors.New("webrtc session is not ready")
	}
	if err := c.WaitForControlHello(ctx); err != nil {
		return nil, fmt.Errorf("wait for control hello: %w", err)
	}
	if err := session.waitForSSHOpen(ctx); err != nil {
		return nil, fmt.Errorf("wait for SSH data channel: %w", err)
	}
	return session.ssh.Start(ctx, session.nodeID, username, progress)
}

func (c *WebRTCClient) StopSSHTunnel() error {
	session := c.currentSession()
	if session == nil || session.ssh == nil {
		return errors.New("webrtc session is not ready")
	}
	return session.ssh.Stop()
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

// bindPeerConnectionCallbacks forwards locally gathered candidates to the
// node and turns Pion state changes into the smaller UI-facing state machine.
// Candidate JSON is kept as an object in signalMessage.Body, not encoded twice.
func (c *WebRTCClient) bindPeerConnectionCallbacks(session *webrtcSession) {
	session.pc.OnConnectionStateChange(func(state pion.PeerConnectionState) {
		c.handlePeerConnectionState(session, state)
	})

	session.pc.OnICECandidate(func(candidate *pion.ICECandidate) {
		if candidate == nil {
			return
		}
		log.Printf("webrtc session %s local ICE candidate: %s", session.sessionID, candidate)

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

func (c *WebRTCClient) handlePeerConnectionState(session *webrtcSession, state pion.PeerConnectionState) {
	log.Printf("webrtc session %s peer connection state: %s", session.sessionID, state)
	// Callbacks from a replaced session can arrive after the new session has
	// already become current. They must never overwrite the new UI state or tear
	// down its resources.
	if !c.isCurrentSession(session) {
		return
	}
	switch state {
	case pion.PeerConnectionStateConnecting:
		c.setState(connectionStateConnecting)
	case pion.PeerConnectionStateConnected:
		session.cancelDisconnectGrace()
		c.setState(connectionStateConnected)
		if session.pc != nil && session.pc.SCTP() != nil {
			transport := session.pc.SCTP().Transport().ICETransport()
			if pair, err := transport.GetSelectedCandidatePair(); err == nil && pair != nil {
				log.Printf("webrtc session %s selected ICE pair: %s", session.sessionID, pair)
			}
		}
	case pion.PeerConnectionStateDisconnected:
		c.setState(connectionStateReconnecting)
		session.startDisconnectGrace(c.disconnectGrace, func() {
			if !c.isCurrentSession(session) {
				return
			}
			c.requestSessionTeardown(session, sessionTeardownRequest{
				err:       errors.New("webrtc session did not recover before disconnect grace expired"),
				failed:    true,
				reconnect: true,
			})
		})
	case pion.PeerConnectionStateFailed:
		session.cancelDisconnectGrace()
		c.requestSessionTeardown(session, sessionTeardownRequest{
			err:       errors.New("webrtc session failed"),
			failed:    true,
			reconnect: true,
		})
	case pion.PeerConnectionStateClosed:
		session.cancelDisconnectGrace()
		c.requestSessionTeardown(session, sessionTeardownRequest{
			err:       errors.New("webrtc session closed"),
			failed:    true,
			reconnect: true,
		})
	}
}

func (c *WebRTCClient) startSessionTeardownWorker(session *webrtcSession) {
	go func() {
		defer close(session.teardownDone)
		var request sessionTeardownRequest
		select {
		case <-session.teardownStop:
			return
		case request = <-session.teardownCh:
		}
		if request.failed {
			wasCurrent := c.terminateSession(session, request.err, !request.reconnect)
			if request.reconnect && wasCurrent {
				c.setState(connectionStateReconnecting)
				c.startReconnect(session.generation)
			}
			return
		}
		c.clearSession(session)
		closeSession(session)
	}()
}

func (c *WebRTCClient) requestSessionTeardown(session *webrtcSession, request sessionTeardownRequest) {
	if session == nil {
		return
	}
	session.teardownOnce.Do(func() {
		select {
		case session.teardownCh <- request:
		default:
		}
	})
}

// readSignalLoop is the sole reader for a session WebSocket. Any parse or
// socket failure tears down the paired PeerConnection so callers cannot keep
// using a half-negotiated tunnel.
func (c *WebRTCClient) readSignalLoop(session *webrtcSession) {
	for {
		var msg signalMessage
		if err := session.conn.ReadJSON(&msg); err != nil {
			log.Printf("webrtc session %s signal channel closed: %v", session.sessionID, err)
			session.stopSignalKeepalive()
			// Once both control hellos have completed, WebRTC DataChannels are the
			// live transport and signaling is no longer on the data path. A control
			// plane restart must not destroy a healthy direct or TURN-relayed P2P
			// session.
			if session.controlHelloCompleted() {
				return
			}
			c.requestSessionTeardown(session, sessionTeardownRequest{
				err:       fmt.Errorf("signal channel closed before control handshake: %w", err),
				failed:    true,
				reconnect: true,
			})
			return
		}

		if err := c.handleSignalMessage(session, msg); err != nil {
			log.Printf("webrtc session %s handle signal %s failed: %v", session.sessionID, msg.Type, err)
			c.failSession(session)
			return
		}
	}
}

// handleSignalMessage applies SDP before queued remote candidates. ICE servers
// can deliver a candidate before answer SDP on a slow network, so addRemoteICE
// queues it until markRemoteDescriptionReady has completed.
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

func (c *WebRTCClient) bindTransferDataChannel(session *webrtcSession, dc *pion.DataChannel) {
	dc.OnOpen(func() {
		session.markTransferOpen()
	})

	dc.OnMessage(func(msg pion.DataChannelMessage) {
		if session != nil && session.transfer != nil {
			session.transfer.enqueueInbound(msg.Data, msg.IsString)
		}
	})
}

func (c *WebRTCClient) bindSSHDataChannel(session *webrtcSession, dc *pion.DataChannel) {
	dc.OnOpen(func() {
		session.markSSHOpen()
	})
	dc.OnClose(func() {
		if session != nil && session.ssh != nil {
			_ = session.ssh.closeWithError(errors.New("SSH data channel closed"))
		}
	})
	dc.OnError(func(err error) {
		if session != nil && session.ssh != nil {
			_ = session.ssh.closeWithError(fmt.Errorf("SSH data channel failed: %w", err))
		}
	})
	dc.OnMessage(func(msg pion.DataChannelMessage) {
		if session != nil && session.ssh != nil && !session.ssh.enqueueInbound(msg.Data, msg.IsString) {
			_ = session.ssh.closeWithError(errors.New("SSH inbound queue overflow"))
			_ = dc.Close()
		}
	})
}

func (c *WebRTCClient) handleTransferDataChannelMessage(session *webrtcSession, msg pion.DataChannelMessage) error {
	if session == nil || session.transfer == nil {
		return errors.New("transfer client is not ready")
	}
	if !session.transfer.enqueueInbound(msg.Data, msg.IsString) {
		return errTransferInboundOverflow
	}
	return nil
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
	session.signalWriteMu.Lock()
	defer session.signalWriteMu.Unlock()
	if conn, ok := session.conn.(websocketSignalConn); ok {
		if err := conn.SetWriteDeadline(time.Now().Add(signalWriteWait)); err != nil {
			return err
		}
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
		prev.finish(errors.New("webrtc session replaced"))
		prev.abortCatalogRequests(errors.New("webrtc session replaced"))
		prev.closeTransfer(errors.New("webrtc session replaced"))
		prev.closeSSH(errors.New("webrtc session replaced"))
		closeSession(prev)
	}
}

func (c *WebRTCClient) currentSession() *webrtcSession {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session
}

func (c *WebRTCClient) isCurrentSession(target *webrtcSession) bool {
	if target == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session == target
}

func (c *WebRTCClient) clearSession(target *webrtcSession) {
	c.mu.Lock()
	if c.session == target {
		c.session = nil
	}
	c.mu.Unlock()
	if target != nil {
		err := errors.New("webrtc session closed")
		target.finish(err)
		target.abortCatalogRequests(err)
		target.closeTransfer(err)
		target.closeSSH(err)
	}
}

func (c *WebRTCClient) failSession(session *webrtcSession) {
	c.failSessionWithError(session, errors.New("webrtc session failed"))
}

func (c *WebRTCClient) failSessionWithError(session *webrtcSession, sessionErr error) {
	c.terminateSession(session, sessionErr, true)
}

func (c *WebRTCClient) terminateSession(session *webrtcSession, sessionErr error, markFailed bool) bool {
	if sessionErr == nil {
		sessionErr = errors.New("webrtc session failed")
	}
	c.mu.Lock()
	wasCurrent := c.session == session
	hasAnotherCurrent := c.session != nil && !wasCurrent
	if wasCurrent {
		c.session = nil
	}
	c.mu.Unlock()
	if markFailed && !hasAnotherCurrent && (session == nil || c.isReconnectGenerationCurrent(session.generation)) {
		c.setState(connectionStateFailed)
	}
	if session != nil {
		session.finish(sessionErr)
		session.abortCatalogRequests(sessionErr)
		session.closeTransfer(sessionErr)
		session.closeSSH(sessionErr)
	}
	closeSession(session)
	return wasCurrent
}

func (c *WebRTCClient) setReconnectTarget(token, nodeID string) (uint64, error) {
	if strings.TrimSpace(nodeID) == "" {
		return 0, errors.New("node id is required")
	}
	c.reconnectMu.Lock()
	defer c.reconnectMu.Unlock()
	if c.closed {
		return 0, errors.New("webrtc client is closed")
	}
	if c.reconnectCancel != nil {
		c.reconnectCancel()
		c.reconnectCancel = nil
	}
	c.reconnectGeneration++
	c.reconnectToken = token
	c.reconnectNodeID = nodeID
	return c.reconnectGeneration, nil
}

func (c *WebRTCClient) isReconnectGenerationCurrent(generation uint64) bool {
	c.reconnectMu.Lock()
	defer c.reconnectMu.Unlock()
	return !c.closed && c.reconnectGeneration == generation
}

func (c *WebRTCClient) setStateForGeneration(generation uint64, state string) bool {
	if !c.isReconnectGenerationCurrent(generation) {
		return false
	}
	c.setState(state)
	return true
}

func (c *WebRTCClient) startReconnect(generation uint64) {
	c.reconnectMu.Lock()
	if c.closed || c.reconnectGeneration != generation || c.reconnectCancel != nil {
		c.reconnectMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.reconnectCancel = cancel
	c.reconnectRun++
	run := c.reconnectRun
	token := c.reconnectToken
	nodeID := c.reconnectNodeID
	initial := c.reconnectInitialDelay
	maximum := c.reconnectMaximumDelay
	attemptTimeout := c.reconnectAttemptTimeout
	c.reconnectMu.Unlock()

	go c.runReconnectLoop(ctx, generation, run, token, nodeID, initial, maximum, attemptTimeout)
}

func (c *WebRTCClient) runReconnectLoop(
	ctx context.Context,
	generation, run uint64,
	token, nodeID string,
	initial, maximum, attemptTimeout time.Duration,
) {
	defer c.finishReconnectRun(generation, run)
	delay := initial
	for {
		if !waitForContext(ctx, delay) {
			return
		}

		attemptCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		_, err := c.startSession(attemptCtx, token, nodeID, generation)
		if err == nil {
			session := c.currentSession()
			if session == nil || session.generation != generation {
				err = errors.New("reconnected session was superseded")
			} else {
				err = session.waitForControlHello(attemptCtx)
				if err != nil {
					c.terminateSession(session, err, false)
				}
			}
		}
		cancel()
		if err == nil {
			c.setState(connectionStateConnected)
			return
		}
		if !c.isReconnectGenerationCurrent(generation) {
			return
		}
		log.Printf("webrtc reconnect to node %s failed: %v; retrying in %s", nodeID, err, nextDuration(delay, maximum))
		c.setState(connectionStateReconnecting)
		delay = nextDuration(delay, maximum)
	}
}

func (c *WebRTCClient) finishReconnectRun(generation, run uint64) {
	c.reconnectMu.Lock()
	defer c.reconnectMu.Unlock()
	if c.reconnectGeneration == generation && c.reconnectRun == run {
		c.reconnectCancel = nil
	}
}

func waitForContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func nextDuration(current, maximum time.Duration) time.Duration {
	if current <= 0 || current >= maximum || current > maximum/2 {
		return maximum
	}
	return current * 2
}

func closeSession(session *webrtcSession) {
	if session == nil {
		return
	}
	session.cancelDisconnectGrace()
	session.stopSignalKeepalive()
	session.stopTeardownWorker()
	if session.conn != nil {
		_ = session.conn.Close()
	}
	if session.pc != nil {
		_ = session.pc.Close()
	}
}

func configureSignalKeepalive(conn signalConn) error {
	ws, ok := conn.(websocketSignalConn)
	if !ok {
		return nil
	}
	if err := ws.SetReadDeadline(time.Now().Add(signalPongWait)); err != nil {
		return err
	}
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(signalPongWait))
	})
	return nil
}

func (c *WebRTCClient) startSignalKeepalive(session *webrtcSession) {
	ws, ok := session.conn.(websocketSignalConn)
	if !ok {
		return
	}
	go func() {
		ticker := time.NewTicker(signalPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-session.signalStop:
				return
			case <-ticker.C:
				session.signalWriteMu.Lock()
				err := ws.SetWriteDeadline(time.Now().Add(signalWriteWait))
				if err == nil {
					err = ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(signalWriteWait))
				}
				session.signalWriteMu.Unlock()
				if err != nil {
					_ = session.conn.Close()
					return
				}
			}
		}
	}()
}

func (s *webrtcSession) stopSignalKeepalive() {
	if s == nil || s.signalStop == nil {
		return
	}
	s.signalStopOnce.Do(func() {
		close(s.signalStop)
	})
}

func (s *webrtcSession) stopTeardownWorker() {
	if s == nil || s.teardownStop == nil {
		return
	}
	s.teardownStopOnce.Do(func() {
		close(s.teardownStop)
	})
}

func (s *webrtcSession) startDisconnectGrace(grace time.Duration, expired func()) {
	if expired == nil {
		return
	}
	s.disconnectMu.Lock()
	s.disconnectEpoch++
	epoch := s.disconnectEpoch
	if s.disconnectTimer != nil {
		s.disconnectTimer.Stop()
	}
	if grace <= 0 {
		s.disconnectTimer = nil
		s.disconnectMu.Unlock()
		expired()
		return
	}
	s.disconnectTimer = time.AfterFunc(grace, func() {
		s.disconnectMu.Lock()
		if epoch != s.disconnectEpoch {
			s.disconnectMu.Unlock()
			return
		}
		s.disconnectTimer = nil
		s.disconnectMu.Unlock()
		expired()
	})
	s.disconnectMu.Unlock()
}

func (s *webrtcSession) cancelDisconnectGrace() {
	if s == nil {
		return
	}
	s.disconnectMu.Lock()
	s.disconnectEpoch++
	if s.disconnectTimer != nil {
		s.disconnectTimer.Stop()
		s.disconnectTimer = nil
	}
	s.disconnectMu.Unlock()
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

func newDesktopPeerID() string {
	// A random per-process ID prevents two desktop instances, or a newly
	// restarted instance whose old WebSocket is still draining, from replacing
	// each other's route in the control-plane peer registry.
	random := make([]byte, 12)
	if _, err := rand.Read(random); err == nil {
		return fmt.Sprintf("desktop-%x", random)
	}
	return fmt.Sprintf("desktop-%d", time.Now().UnixNano())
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

func (s *webrtcSession) waitForControlHello(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err, done := s.finishedResult(); done {
		return err
	}
	if s.controlHelloCompleted() {
		return nil
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.doneCh:
		return s.finishedError()
	case <-s.controlHelloDone:
		if err, done := s.finishedResult(); done {
			return err
		}
		return nil
	}
}

func (s *webrtcSession) markCatalogOpen() {
	s.catalogOpenOnce.Do(func() {
		close(s.catalogOpenDone)
	})
}

func (s *webrtcSession) waitForCatalogOpen(ctx context.Context) error {
	if err, done := s.finishedResult(); done {
		return err
	}
	select {
	case <-s.catalogOpenDone:
		return nil
	default:
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.doneCh:
		return s.finishedError()
	case <-s.catalogOpenDone:
		return nil
	}
}

func (s *webrtcSession) markTransferOpen() {
	s.transferOpenOnce.Do(func() {
		close(s.transferOpenDone)
	})
}

func (s *webrtcSession) waitForTransferOpen(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err, done := s.finishedResult(); done {
		return err
	}
	select {
	case <-s.transferOpenDone:
		return nil
	default:
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.doneCh:
		return s.finishedError()
	case <-s.transferOpenDone:
		if err, done := s.finishedResult(); done {
			return err
		}
		return nil
	}
}

func (s *webrtcSession) markSSHOpen() {
	s.sshOpenOnce.Do(func() {
		close(s.sshOpenDone)
	})
}

func (s *webrtcSession) waitForSSHOpen(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err, done := s.finishedResult(); done {
		return err
	}
	select {
	case <-s.sshOpenDone:
		return nil
	default:
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.doneCh:
		return s.finishedError()
	case <-s.sshOpenDone:
		if err, done := s.finishedResult(); done {
			return err
		}
		return nil
	}
}

func (s *webrtcSession) finish(err error) {
	if err == nil {
		err = errors.New("webrtc session closed")
	}
	s.doneOnce.Do(func() {
		s.doneErr = err
		close(s.doneCh)
	})
}

func (s *webrtcSession) finishedResult() (error, bool) {
	select {
	case <-s.doneCh:
		return s.finishedError(), true
	default:
		return nil, false
	}
}

func (s *webrtcSession) finishedError() error {
	if s.doneErr != nil {
		return s.doneErr
	}
	return errors.New("webrtc session closed")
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

func (s *webrtcSession) closeTransfer(err error) {
	if s.transfer != nil {
		s.transfer.closeWithError(err)
	}
}

func (s *webrtcSession) closeSSH(err error) {
	if s.ssh != nil {
		_ = s.ssh.closeWithError(err)
	}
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
