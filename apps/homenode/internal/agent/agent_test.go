package agent

import (
	"context"
	"encoding/json"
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
	mu      sync.Mutex
	reads   []control.SignalMessage
	writes  []control.SignalMessage
	closed  bool
	closeMu sync.Once
}

func newFakeSignalConn(messages ...control.SignalMessage) *fakeSignalConn {
	return &fakeSignalConn{reads: messages}
}

func (f *fakeSignalConn) ReadJSON(v any) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.closed || len(f.reads) == 0 {
		return io.EOF
	}

	msg := f.reads[0]
	f.reads = f.reads[1:]

	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func (f *fakeSignalConn) WriteJSON(v any) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.closed {
		return io.EOF
	}

	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}

	var msg control.SignalMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return err
	}
	f.writes = append(f.writes, msg)
	return nil
}

func (f *fakeSignalConn) Close() error {
	f.closeMu.Do(func() {
		f.mu.Lock()
		f.closed = true
		f.mu.Unlock()
	})
	return nil
}

func (f *fakeSignalConn) Writes() []control.SignalMessage {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]control.SignalMessage, len(f.writes))
	copy(out, f.writes)
	return out
}

type fakeWebRTCManager struct {
	mu           sync.Mutex
	answerSDP    string
	offerErr     error
	iceErr       error
	offerSession string
	offerSDP     string
	iceSession   string
	iceCandidate string
	localICESink func(sessionID string, candidateJSON string)
}

func (f *fakeWebRTCManager) HandleOffer(sessionID string, offerSDP string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.offerSession = sessionID
	f.offerSDP = offerSDP
	return f.answerSDP, f.offerErr
}

func (f *fakeWebRTCManager) AddICECandidate(sessionID string, candidateJSON string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.iceSession = sessionID
	f.iceCandidate = candidateJSON
	return f.iceErr
}

func (f *fakeWebRTCManager) SetLocalICECandidateSink(sink func(sessionID string, candidateJSON string)) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.localICESink = sink
}

func (f *fakeWebRTCManager) EmitLocalICE(sessionID string, candidateJSON string) {
	f.mu.Lock()
	sink := f.localICESink
	f.mu.Unlock()

	if sink != nil {
		sink(sessionID, candidateJSON)
	}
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
			return []catalog.MediaItem{{MediaID: "item-1", Name: "movie.mp4", Playable: true}}, nil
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
			return []catalog.MediaItem{{MediaID: "item-1", Name: "movie.mp4", Playable: true}}, nil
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

func TestAgentReadControlLoopHandlesOfferAndWritesAnswer(t *testing.T) {
	offerMessage, err := control.NewSignalMessage(
		control.MessageTypeOffer,
		"sess-1",
		"node-1",
		"peer-1",
		control.SessionDescriptionBody{
			Type: "offer",
			SDP:  "fake-offer",
		},
	)
	if err != nil {
		t.Fatalf("NewSignalMessage() error = %v", err)
	}

	manager := &fakeWebRTCManager{answerSDP: "fake-answer"}
	conn := newFakeSignalConn(offerMessage)
	agent := New(
		"node-1",
		"home-node",
		"wsl",
		"/tmp/media",
		&fakeControlClient{},
		WithLogger(discardLogger{}),
		WithWebRTCManager(manager),
	)

	agent.readControlLoop(context.Background(), conn)

	if manager.offerSession != "sess-1" {
		t.Fatalf("offer session = %s", manager.offerSession)
	}
	if manager.offerSDP != "fake-offer" {
		t.Fatalf("offer sdp = %s", manager.offerSDP)
	}

	writes := conn.Writes()
	if len(writes) != 1 {
		t.Fatalf("len(writes) = %d", len(writes))
	}
	if writes[0].Type != control.MessageTypeAnswer {
		t.Fatalf("type = %s", writes[0].Type)
	}
	if writes[0].PeerID != "peer-1" {
		t.Fatalf("peer_id = %s", writes[0].PeerID)
	}

	var answer control.SessionDescriptionBody
	if err := writes[0].DecodeBody(&answer); err != nil {
		t.Fatalf("DecodeBody() error = %v", err)
	}
	if answer.SDP != "fake-answer" {
		t.Fatalf("answer sdp = %s", answer.SDP)
	}
}

func TestAgentReadControlLoopForwardsICECandidate(t *testing.T) {
	iceMessage, err := control.NewSignalMessage(
		control.MessageTypeICECandidate,
		"sess-1",
		"node-1",
		"peer-1",
		control.ICECandidateBody{
			Candidate: "candidate:1 1 udp 1 127.0.0.1 3478 typ host",
		},
	)
	if err != nil {
		t.Fatalf("NewSignalMessage() error = %v", err)
	}

	manager := &fakeWebRTCManager{}
	conn := newFakeSignalConn(iceMessage)
	agent := New(
		"node-1",
		"home-node",
		"wsl",
		"/tmp/media",
		&fakeControlClient{},
		WithLogger(discardLogger{}),
		WithWebRTCManager(manager),
	)

	agent.readControlLoop(context.Background(), conn)

	if manager.iceSession != "sess-1" {
		t.Fatalf("ice session = %s", manager.iceSession)
	}
	if manager.iceCandidate == "" {
		t.Fatal("expected forwarded ice candidate")
	}
}

func TestAgentRunWiresLocalICECandidatesToControlChannel(t *testing.T) {
	conn := newFakeSignalConn()
	manager := &fakeWebRTCManager{}
	client := &fakeControlClient{
		signalConn:    conn,
		notifyRequest: make(chan struct{}, 1),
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
		WithWebRTCManager(manager),
		WithHeartbeatInterval(time.Hour),
		WithScanner(func(string) ([]catalog.MediaItem, error) {
			return []catalog.MediaItem{{MediaID: "item-1", Name: "movie.mp4", Playable: true}}, nil
		}),
	)

	errCh := make(chan error, 1)
	go func() {
		errCh <- agent.Run(ctx)
	}()

	select {
	case <-client.notifyRequest:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for initial heartbeat")
	}

	manager.EmitLocalICE("sess-ice", `{"candidate":"candidate:1 1 udp 1 127.0.0.1 3478 typ host"}`)

	deadline := time.Now().Add(time.Second)
	for len(conn.Writes()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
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

	writes := conn.Writes()
	if len(writes) != 1 {
		t.Fatalf("len(writes) = %d", len(writes))
	}
	if writes[0].Type != control.MessageTypeICECandidate {
		t.Fatalf("type = %s", writes[0].Type)
	}
	if writes[0].SessionID != "sess-ice" {
		t.Fatalf("session_id = %s", writes[0].SessionID)
	}
}
