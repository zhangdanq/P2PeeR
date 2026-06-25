package agent

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/zth/p2peer/apps/homenode/internal/catalog"
	"github.com/zth/p2peer/apps/homenode/internal/control"
)

type fakeControlClient struct {
	mu            sync.Mutex
	requests      []control.HeartbeatRequest
	signalConn    control.SignalConn
	signalErr     error
	heartbeatErr  error
	notifyRequest chan struct{}
}

func (f *fakeControlClient) Heartbeat(ctx context.Context, req control.HeartbeatRequest) error {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.mu.Unlock()

	if f.notifyRequest != nil {
		select {
		case f.notifyRequest <- struct{}{}:
		default:
		}
	}

	return f.heartbeatErr
}

func (f *fakeControlClient) OpenControlChannel(ctx context.Context, nodeID string) (control.SignalConn, error) {
	return f.signalConn, f.signalErr
}

func (f *fakeControlClient) Requests() []control.HeartbeatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]control.HeartbeatRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

type fakeSignalConn struct {
	closed chan struct{}
	once   sync.Once
}

func newFakeSignalConn() *fakeSignalConn {
	return &fakeSignalConn{closed: make(chan struct{})}
}

func (f *fakeSignalConn) ReadJSON(v any) error {
	<-f.closed
	return io.EOF
}

func (f *fakeSignalConn) Close() error {
	f.once.Do(func() {
		close(f.closed)
	})
	return nil
}

type discardLogger struct{}

func (discardLogger) Printf(string, ...any) {}

func TestAgentHeartbeatScansCatalogAndSendsNodeInfo(t *testing.T) {
	client := &fakeControlClient{
		signalConn: newFakeSignalConn(),
	}

	scanCalls := 0
	agent := New(
		"node-1",
		"home-node",
		"wsl",
		"/tmp/media",
		client,
		WithLogger(discardLogger{}),
		WithScanner(func(root string) ([]catalog.MediaItem, error) {
			scanCalls++
			if root != "/tmp/media" {
				t.Fatalf("root = %s", root)
			}
			return []catalog.MediaItem{{ID: "item-1", Name: "movie.mp4"}}, nil
		}),
	)

	snapshot, err := agent.Heartbeat(context.Background())
	if err != nil {
		t.Fatalf("Heartbeat() error = %v", err)
	}
	if scanCalls != 1 {
		t.Fatalf("scan calls = %d", scanCalls)
	}
	if len(snapshot.Catalog) != 1 {
		t.Fatalf("len(snapshot.Catalog) = %d", len(snapshot.Catalog))
	}

	requests := client.Requests()
	if len(requests) != 1 {
		t.Fatalf("len(requests) = %d", len(requests))
	}
	if requests[0].ID != "node-1" || requests[0].Name != "home-node" || requests[0].Runtime != "wsl" {
		t.Fatalf("unexpected heartbeat request: %+v", requests[0])
	}
}

func TestAgentRunSendsImmediateAndPeriodicHeartbeats(t *testing.T) {
	client := &fakeControlClient{
		signalConn:    newFakeSignalConn(),
		notifyRequest: make(chan struct{}, 4),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	agent := New(
		"node-1",
		"home-node",
		"wsl",
		"/tmp/media",
		client,
		WithLogger(discardLogger{}),
		WithHeartbeatInterval(10*time.Millisecond),
		WithScanner(func(string) ([]catalog.MediaItem, error) {
			return []catalog.MediaItem{{ID: "item-1", Name: "movie.mp4"}}, nil
		}),
	)

	errCh := make(chan error, 1)
	go func() {
		errCh <- agent.Run(ctx)
	}()

	for i := 0; i < 2; i++ {
		select {
		case <-client.notifyRequest:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for heartbeat %d", i+1)
		}
	}

	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not exit after cancellation")
	}

	if len(client.Requests()) < 2 {
		t.Fatalf("expected at least 2 heartbeats, got %d", len(client.Requests()))
	}
}

func TestAgentRunReturnsHeartbeatError(t *testing.T) {
	client := &fakeControlClient{
		signalConn:   newFakeSignalConn(),
		heartbeatErr: errors.New("boom"),
	}

	agent := New(
		"node-1",
		"home-node",
		"wsl",
		"/tmp/media",
		client,
		WithLogger(discardLogger{}),
		WithScanner(func(string) ([]catalog.MediaItem, error) {
			return nil, nil
		}),
	)

	if err := agent.Run(context.Background()); err == nil {
		t.Fatal("expected heartbeat error")
	}
}
