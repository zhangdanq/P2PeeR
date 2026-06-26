package agent

import (
	"context"
	"errors"
	"io"
	"log"
	"strings"
	"time"

	"github.com/zth/p2peer/apps/homenode/internal/catalog"
	"github.com/zth/p2peer/apps/homenode/internal/control"
)

const defaultHeartbeatInterval = 30 * time.Second

type ControlClient interface {
	Heartbeat(ctx context.Context, req control.HeartbeatRequest) error
	OpenControlChannel(ctx context.Context, nodeID string) (control.SignalConn, error)
}

type Logger interface {
	Printf(format string, v ...any)
}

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

type Agent struct {
	nodeID            string
	name              string
	runtime           string
	mediaRoot         string
	controlClient     ControlClient
	webrtcManager     WebRTCManager
	scan              func(root string) ([]catalog.MediaItem, error)
	heartbeatInterval time.Duration
	logger            Logger
}

type Option func(*Agent)

func New(nodeID, name, runtime, mediaRoot string, client ControlClient, opts ...Option) *Agent {
	a := &Agent{
		nodeID:            nodeID,
		name:              name,
		runtime:           runtime,
		mediaRoot:         mediaRoot,
		controlClient:     client,
		scan:              catalog.Scan,
		heartbeatInterval: defaultHeartbeatInterval,
		logger:            log.Default(),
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

func (a *Agent) Run(ctx context.Context) error {
	if a.controlClient == nil {
		return errors.New("control client is required")
	}

	conn, err := a.controlClient.OpenControlChannel(ctx, a.nodeID)
	if err != nil && a.logger != nil {
		a.logger.Printf("open control channel failed: %v", err)
	}

	if conn != nil {
		defer conn.Close()
		if a.webrtcManager != nil {
			a.webrtcManager.SetLocalICECandidateSink(func(sessionID string, candidateJSON string) {
				if err := a.writeSignalMessage(conn, control.MessageTypeICECandidate, sessionID, "", candidateJSON); err != nil && a.logger != nil {
					a.logger.Printf("send local ice candidate failed: %v", err)
				}
			})
		}
		go a.readControlLoop(ctx, conn)
	}

	if _, err := a.Heartbeat(ctx); err != nil {
		return err
	}

	ticker := time.NewTicker(a.heartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := a.Heartbeat(ctx); err != nil {
				return err
			}
		}
	}
}

func (a *Agent) readControlLoop(ctx context.Context, conn control.SignalConn) {
	for {
		var msg control.SignalMessage
		err := conn.ReadJSON(&msg)
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, io.EOF) && a.logger != nil {
				a.logger.Printf("control channel closed: %v", err)
			}
			return
		}

		if err := a.handleSignalMessage(conn, msg); err != nil && a.logger != nil {
			a.logger.Printf("handle control signal %s failed: %v", msg.Type, err)
		}
	}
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
