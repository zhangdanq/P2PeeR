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
	signalResults []signalResult
	openCalls     int
	heartbeatErr  error
	heartbeatErrs []error
	notifyRequest chan struct{}
	notifyOpen    chan struct{}
}

type signalResult struct {
	conn control.SignalConn
	err  error
}

func (f *fakeControlClient) Heartbeat(ctx context.Context, req control.HeartbeatRequest) error {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	call := len(f.requests) - 1
	heartbeatErr := f.heartbeatErr
	if len(f.heartbeatErrs) > 0 {
		if call >= len(f.heartbeatErrs) {
			call = len(f.heartbeatErrs) - 1
		}
		heartbeatErr = f.heartbeatErrs[call]
	}
	f.mu.Unlock()

	if f.notifyRequest != nil {
		select {
		case f.notifyRequest <- struct{}{}:
		default:
		}
	}

	return heartbeatErr
}

func (f *fakeControlClient) OpenControlChannel(ctx context.Context, nodeID string) (control.SignalConn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.openCalls++
	if f.notifyOpen != nil {
		select {
		case f.notifyOpen <- struct{}{}:
		default:
		}
	}
	if len(f.signalResults) > 0 {
		index := f.openCalls - 1
		if index >= len(f.signalResults) {
			index = len(f.signalResults) - 1
		}
		result := f.signalResults[index]
		return result.conn, result.err
	}
	return f.signalConn, f.signalErr
}

func (f *fakeControlClient) Requests() []control.HeartbeatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]control.HeartbeatRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

func (f *fakeControlClient) OpenCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.openCalls
}

type fakeSignalConn struct {
	mu      sync.Mutex
	reads   []control.SignalMessage
	writes  []control.SignalMessage
	closed  bool
	closeMu sync.Once
}

type waitingSignalConn struct {
	*fakeSignalConn
	done      chan struct{}
	closeOnce sync.Once
}

func newWaitingSignalConn() *waitingSignalConn {
	return &waitingSignalConn{
		fakeSignalConn: newFakeSignalConn(),
		done:           make(chan struct{}),
	}
}

func (f *waitingSignalConn) ReadJSON(any) error {
	<-f.done
	return io.EOF
}

func (f *waitingSignalConn) Close() error {
	f.closeOnce.Do(func() { close(f.done) })
	return f.fakeSignalConn.Close()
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

func TestAgentRunRetriesHeartbeatErrorWithoutStoppingNode(t *testing.T) {
	signalConn := newWaitingSignalConn()
	client := &fakeControlClient{
		signalConn:    signalConn,
		heartbeatErrs: []error{errors.New("boom"), nil},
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
		WithControlReconnectDelays(time.Millisecond, 2*time.Millisecond),
		WithHeartbeatInterval(time.Hour),
		WithScanner(func(string) ([]catalog.MediaItem, error) {
			return nil, nil
		}),
	)

	errCh := make(chan error, 1)
	go func() { errCh <- agent.Run(ctx) }()
	for i := 0; i < 2; i++ {
		select {
		case <-client.notifyRequest:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for heartbeat attempt %d", i+1)
		}
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after cancellation")
	}
}

func TestAgentRunReconnectsControlChannelAfterFailure(t *testing.T) {
	client := &fakeControlClient{
		signalResults: []signalResult{
			{err: errors.New("network unavailable")},
			{conn: newFakeSignalConn()},
		},
		notifyOpen: make(chan struct{}, 4),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent := New(
		"node-1",
		"home-node",
		"linux",
		"/tmp/media",
		client,
		WithLogger(discardLogger{}),
		WithControlReconnectDelays(time.Millisecond, time.Millisecond),
		WithHeartbeatInterval(time.Hour),
		WithScanner(func(string) ([]catalog.MediaItem, error) { return nil, nil }),
	)

	errCh := make(chan error, 1)
	go func() { errCh <- agent.Run(ctx) }()

	for i := 0; i < 2; i++ {
		select {
		case <-client.notifyOpen:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for control channel attempt %d", i+1)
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

	if client.OpenCalls() < 2 {
		t.Fatalf("control channel attempts = %d, want at least 2", client.OpenCalls())
	}
}

func TestNextReconnectDelayCapsAtMaximum(t *testing.T) {
	if got := nextReconnectDelay(time.Second, 30*time.Second); got != 2*time.Second {
		t.Fatalf("nextReconnectDelay() = %s, want 2s", got)
	}
	if got := nextReconnectDelay(20*time.Second, 30*time.Second); got != 30*time.Second {
		t.Fatalf("nextReconnectDelay() = %s, want 30s", got)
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
	conn := newWaitingSignalConn()
	manager := &fakeWebRTCManager{}
	client := &fakeControlClient{
		signalConn:    conn,
		notifyRequest: make(chan struct{}, 1),
		notifyOpen:    make(chan struct{}, 1),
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
	select {
	case <-client.notifyOpen:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for control channel")
	}

	agent.rememberSignalPeer("sess-ice", "desktop-app")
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
	if writes[0].PeerID != "desktop-app" {
		t.Fatalf("peer_id = %s", writes[0].PeerID)
	}
	if writes[0].Body != `{"candidate":"candidate:1 1 udp 1 127.0.0.1 3478 typ host"}` {
		t.Fatalf("candidate body was encoded again: %s", writes[0].Body)
	}
}
