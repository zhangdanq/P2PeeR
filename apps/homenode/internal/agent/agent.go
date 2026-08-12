package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/zth/p2peer/apps/homenode/internal/catalog"
	"github.com/zth/p2peer/apps/homenode/internal/control"
)

const (
	defaultHeartbeatInterval     = 30 * time.Second
	defaultControlReconnectDelay = time.Second
	maxControlReconnectDelay     = 30 * time.Second
	controlPongWait              = 60 * time.Second
	controlPingInterval          = 25 * time.Second
	controlWriteWait             = 10 * time.Second
	signalPeerRouteTTL           = 10 * time.Minute
)

// ControlClient is the node's narrow dependency on the public control plane.
// The agent does not know HTTP or WebSocket details, making reconnect behavior
// testable with an in-memory fake.
type ControlClient interface {
	Heartbeat(ctx context.Context, req control.HeartbeatRequest) error
	OpenControlChannel(ctx context.Context, nodeID string) (control.SignalConn, error)
}

type Logger interface {
	Printf(format string, v ...any)
}

// WebRTCManager owns peer connections. Agent only translates signaling frames
// to manager calls and never manipulates SDP or ICE candidates itself.
type WebRTCManager interface {
	HandleOffer(sessionID string, offerSDP string) (string, error)
	AddICECandidate(sessionID string, candidateJSON string) error
	SetLocalICECandidateSink(sink func(sessionID string, candidateJSON string))
}

type Snapshot struct {
	NodeID  string
	Name    string
	Runtime string
	Catalog []catalog.MediaItem
}

// Agent is the long-running home-node coordinator. It periodically announces
// the node, maintains a separate signaling WebSocket, and delegates actual P2P
// sessions to WebRTCManager.
type Agent struct {
	nodeID            string
	name              string
	runtime           string
	mediaRoot         string
	controlClient     ControlClient
	webrtcManager     WebRTCManager
	scan              func(root string) ([]catalog.MediaItem, error)
	heartbeatInterval time.Duration
	reconnectDelay    time.Duration
	maxReconnectDelay time.Duration
	logger            Logger

	// signalPeers keeps the peer that initiated each WebRTC session. ICE
	// candidates are gathered asynchronously after the answer is returned, so
	// the candidate callback must retain this routing information.
	signalPeersMu sync.RWMutex
	signalPeers   map[string]signalPeerRoute
}

type signalPeerRoute struct {
	peerID    string
	expiresAt time.Time
}

type synchronizedSignalConn struct {
	control.SignalConn
	writeMu sync.Mutex
}

type websocketSignalConn interface {
	control.SignalConn
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
	SetPongHandler(func(string) error)
	WriteControl(messageType int, data []byte, deadline time.Time) error
}

func (c *synchronizedSignalConn) WriteJSON(v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.SignalConn.WriteJSON(v)
}

func (c *synchronizedSignalConn) configureKeepalive() (bool, error) {
	ws, ok := c.SignalConn.(websocketSignalConn)
	if !ok {
		return false, nil
	}
	if err := ws.SetReadDeadline(time.Now().Add(controlPongWait)); err != nil {
		return true, err
	}
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(controlPongWait))
	})
	return true, nil
}

func (c *synchronizedSignalConn) writePing() error {
	ws, ok := c.SignalConn.(websocketSignalConn)
	if !ok {
		return nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	deadline := time.Now().Add(controlWriteWait)
	if err := ws.SetWriteDeadline(deadline); err != nil {
		return err
	}
	return ws.WriteControl(websocket.PingMessage, nil, deadline)
}

type Option func(*Agent)

// New builds an Agent with safe reconnect defaults. It does not start network
// work; Run performs the first heartbeat and starts the signaling loop.
func New(nodeID, name, runtime, mediaRoot string, client ControlClient, opts ...Option) *Agent {
	a := &Agent{
		nodeID:            nodeID,
		name:              name,
		runtime:           runtime,
		mediaRoot:         mediaRoot,
		controlClient:     client,
		scan:              catalog.Scan,
		heartbeatInterval: defaultHeartbeatInterval,
		reconnectDelay:    defaultControlReconnectDelay,
		maxReconnectDelay: maxControlReconnectDelay,
		logger:            log.Default(),
		signalPeers:       make(map[string]signalPeerRoute),
	}

	for _, opt := range opts {
		opt(a)
	}

	return a
}

func WithScanner(scan func(root string) ([]catalog.MediaItem, error)) Option {
	return func(a *Agent) {
		if scan != nil {
			a.scan = scan
		}
	}
}

func WithHeartbeatInterval(interval time.Duration) Option {
	return func(a *Agent) {
		if interval > 0 {
			a.heartbeatInterval = interval
		}
	}
}

// WithControlReconnectDelays configures the backoff used to restore the
// long-lived signaling connection after a network interruption.
func WithControlReconnectDelays(initial, maximum time.Duration) Option {
	return func(a *Agent) {
		if initial > 0 {
			a.reconnectDelay = initial
		}
		if maximum > 0 {
			a.maxReconnectDelay = maximum
		}
		if a.maxReconnectDelay < a.reconnectDelay {
			a.maxReconnectDelay = a.reconnectDelay
		}
	}
}

func WithLogger(logger Logger) Option {
	return func(a *Agent) {
		if logger != nil {
			a.logger = logger
		}
	}
}

func WithWebRTCManager(manager WebRTCManager) Option {
	return func(a *Agent) {
		a.webrtcManager = manager
	}
}

// Snapshot scans the configured shared root and produces the payload used by
// Heartbeat. The catalog itself is not uploaded to the public control plane.
func (a *Agent) Snapshot() (Snapshot, error) {
	mediaItems, err := a.scan(a.mediaRoot)
	if err != nil {
		return Snapshot{}, err
	}

	return Snapshot{
		NodeID:  a.nodeID,
		Name:    a.name,
		Runtime: a.runtime,
		Catalog: mediaItems,
	}, nil
}

func (a *Agent) Heartbeat(ctx context.Context) (Snapshot, error) {
	snapshot, err := a.Snapshot()
	if err != nil {
		return Snapshot{}, err
	}

	err = a.controlClient.Heartbeat(ctx, control.HeartbeatRequest{
		ID:      snapshot.NodeID,
		Name:    snapshot.Name,
		Runtime: snapshot.Runtime,
	})
	if err != nil {
		return Snapshot{}, err
	}

	if a.logger != nil {
		a.logger.Printf("home node %s heartbeat sent with %d catalog item(s)", snapshot.NodeID, len(snapshot.Catalog))
	}

	return snapshot, nil
}

// Run keeps heartbeats alive until ctx is cancelled. Signaling runs in its own
// reconnecting goroutine so a transient WebSocket failure does not stop node
// discovery or require a service restart. Heartbeat failures are handled the
// same way: they are logged and retried with bounded backoff instead of
// terminating the process and destroying otherwise healthy P2P sessions.
func (a *Agent) Run(ctx context.Context) error {
	if a.controlClient == nil {
		return errors.New("control client is required")
	}

	go a.runControlLoop(ctx)

	retryDelay := a.reconnectDelay
	for ctx.Err() == nil {
		if _, err := a.Heartbeat(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			a.logControlError("heartbeat failed", err)
			if !waitForRetry(ctx, retryDelay) {
				return nil
			}
			retryDelay = nextReconnectDelay(retryDelay, a.maxReconnectDelay)
			continue
		}

		// A successful heartbeat returns the loop to the normal interval and
		// resets the next failure to the shortest retry delay.
		retryDelay = a.reconnectDelay
		if !waitForRetry(ctx, a.heartbeatInterval) {
			return nil
		}
	}
	return nil
}

// runControlLoop reconnects with bounded exponential backoff. Each successful
// socket gets a serialized writer because Pion callbacks can emit candidates
// concurrently with an answer being written by the read loop.
func (a *Agent) runControlLoop(ctx context.Context) {
	delay := a.reconnectDelay
	for ctx.Err() == nil {
		conn, err := a.controlClient.OpenControlChannel(ctx, a.nodeID)
		if err != nil {
			a.logControlError("open control channel failed", err)
			if !waitForRetry(ctx, delay) {
				return
			}
			delay = nextReconnectDelay(delay, a.maxReconnectDelay)
			continue
		}

		delay = a.reconnectDelay
		synchronized := &synchronizedSignalConn{SignalConn: conn}
		keepaliveEnabled, keepaliveErr := synchronized.configureKeepalive()
		if keepaliveErr != nil {
			a.logControlError("configure control keepalive failed", keepaliveErr)
			_ = synchronized.Close()
			if !waitForRetry(ctx, delay) {
				return
			}
			delay = nextReconnectDelay(delay, a.maxReconnectDelay)
			continue
		}
		if a.webrtcManager != nil {
			a.webrtcManager.SetLocalICECandidateSink(func(sessionID string, candidateJSON string) {
				peerID := a.signalPeer(sessionID)
				if peerID == "" {
					a.logControlError("drop local ice candidate without peer route", errors.New("peer id is not known"))
					return
				}
				if err := a.writeSignalMessage(synchronized, control.MessageTypeICECandidate, sessionID, peerID, json.RawMessage(candidateJSON)); err != nil {
					a.logControlError("send local ice candidate failed", err)
				}
			})
		}

		readDone := make(chan error, 1)
		go func() { readDone <- a.readControlLoop(ctx, synchronized) }()
		keepaliveCtx, stopKeepalive := context.WithCancel(ctx)
		if keepaliveEnabled {
			go a.runControlKeepalive(keepaliveCtx, synchronized)
		}

		select {
		case <-ctx.Done():
			stopKeepalive()
			_ = synchronized.Close()
			<-readDone
			return
		case err := <-readDone:
			stopKeepalive()
			if a.webrtcManager != nil {
				a.webrtcManager.SetLocalICECandidateSink(nil)
			}
			_ = synchronized.Close()
			if ctx.Err() != nil {
				return
			}
			if err != nil && !errors.Is(err, io.EOF) {
				a.logControlError("control channel closed", err)
			}
			if !waitForRetry(ctx, delay) {
				return
			}
			delay = nextReconnectDelay(delay, a.maxReconnectDelay)
		}
	}
}

func (a *Agent) runControlKeepalive(ctx context.Context, conn *synchronizedSignalConn) {
	ticker := time.NewTicker(controlPingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := conn.writePing(); err != nil {
				a.logControlError("control keepalive ping failed", err)
				_ = conn.Close()
				return
			}
		}
	}
}

func (a *Agent) readControlLoop(ctx context.Context, conn control.SignalConn) error {
	for {
		var msg control.SignalMessage
		err := conn.ReadJSON(&msg)
		if err != nil {
			return err
		}

		if err := a.handleSignalMessage(conn, msg); err != nil && a.logger != nil {
			a.logger.Printf("handle control signal %s failed: %v", msg.Type, err)
		}
	}
}

func (a *Agent) logControlError(prefix string, err error) {
	if err != nil && a.logger != nil {
		a.logger.Printf("%s: %v", prefix, err)
	}
}

func waitForRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func nextReconnectDelay(current, maximum time.Duration) time.Duration {
	if current <= 0 || current >= maximum {
		return maximum
	}
	if current > maximum/2 {
		return maximum
	}
	return current * 2
}

func (a *Agent) handleSignalMessage(conn control.SignalConn, msg control.SignalMessage) error {
	switch msg.Type {
	case control.MessageTypeOffer:
		if a.webrtcManager == nil {
			return errors.New("webrtc manager is not configured")
		}

		var offer control.SessionDescriptionBody
		if err := msg.DecodeBody(&offer); err != nil {
			return a.writeSignalError(conn, msg, err)
		}
		if strings.TrimSpace(offer.SDP) == "" {
			return a.writeSignalError(conn, msg, errors.New("offer sdp is required"))
		}
		a.rememberSignalPeer(msg.SessionID, msg.PeerID)

		answerSDP, err := a.webrtcManager.HandleOffer(msg.SessionID, offer.SDP)
		if err != nil {
			return a.writeSignalError(conn, msg, err)
		}
		return a.writeSignalMessage(conn, control.MessageTypeAnswer, msg.SessionID, msg.PeerID, control.SessionDescriptionBody{
			Type: "answer",
			SDP:  answerSDP,
		})
	case control.MessageTypeICECandidate:
		if a.webrtcManager == nil {
			return errors.New("webrtc manager is not configured")
		}
		if strings.TrimSpace(msg.Body) == "" {
			return a.writeSignalError(conn, msg, errors.New("ice candidate is required"))
		}
		if err := a.webrtcManager.AddICECandidate(msg.SessionID, msg.Body); err != nil {
			return a.writeSignalError(conn, msg, err)
		}
		return nil
	default:
		return nil
	}
}

func (a *Agent) rememberSignalPeer(sessionID, peerID string) {
	sessionID = strings.TrimSpace(sessionID)
	peerID = strings.TrimSpace(peerID)
	if sessionID == "" || peerID == "" {
		return
	}
	a.signalPeersMu.Lock()
	now := time.Now()
	for existingSessionID, route := range a.signalPeers {
		if !route.expiresAt.After(now) {
			delete(a.signalPeers, existingSessionID)
		}
	}
	a.signalPeers[sessionID] = signalPeerRoute{peerID: peerID, expiresAt: now.Add(signalPeerRouteTTL)}
	a.signalPeersMu.Unlock()
}

func (a *Agent) signalPeer(sessionID string) string {
	a.signalPeersMu.Lock()
	defer a.signalPeersMu.Unlock()
	route := a.signalPeers[sessionID]
	if route.peerID == "" || !route.expiresAt.After(time.Now()) {
		delete(a.signalPeers, sessionID)
		return ""
	}
	return route.peerID
}

func (a *Agent) writeSignalError(conn control.SignalConn, msg control.SignalMessage, signalErr error) error {
	if conn == nil {
		return signalErr
	}

	writeErr := a.writeSignalMessage(conn, control.MessageTypeError, msg.SessionID, msg.PeerID, map[string]string{
		"message": signalErr.Error(),
	})
	if writeErr != nil {
		return errors.Join(signalErr, writeErr)
	}
	return signalErr
}

func (a *Agent) writeSignalMessage(conn control.SignalConn, messageType, sessionID, peerID string, body any) error {
	msg, err := control.NewSignalMessage(messageType, sessionID, a.nodeID, peerID, body)
	if err != nil {
		return err
	}
	return conn.WriteJSON(msg)
}
