package agent

import (
	"context"
	"errors"
	"io"
	"log"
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
		var msg map[string]any
		err := conn.ReadJSON(&msg)
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, io.EOF) && a.logger != nil {
				a.logger.Printf("control channel closed: %v", err)
			}
			return
		}
	}
}
