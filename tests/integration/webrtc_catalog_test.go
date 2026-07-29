package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	desktopapp "github.com/zth/p2peer/apps/desktop/app"
	hometestsupport "github.com/zth/p2peer/apps/homenode/testsupport"
	"github.com/zth/p2peer/apps/shared/protocol"
)

const testNodeID = "node-dev-001"

type WebRTCTestEnv struct {
	t *testing.T

	mu          sync.Mutex
	sessionID   string
	hello       bool
	pendingICE  map[string][]string
	signalConn  *websocket.Conn
	writeMu     sync.Mutex
	server      *httptest.Server
	manager     *hometestsupport.WebRTCManager
	client      *desktopapp.WebRTCClient
	mediaRoot   string
	serverError error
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

func NewWebRTCTestEnv(t *testing.T, managerOptions ...hometestsupport.Option) *WebRTCTestEnv {
	t.Helper()

	mediaRoot := t.TempDir()
	mediaFile := filepath.Join(mediaRoot, "movie.mp4")
	if err := os.WriteFile(mediaFile, []byte("demo-media"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	managerOptions = append(managerOptions, hometestsupport.WithCatalogRoot(mediaRoot))
	manager, err := hometestsupport.NewWebRTCManager(testNodeID, managerOptions...)
	if err != nil {
		t.Fatalf("NewWebRTCManager() error = %v", err)
	}

	env := &WebRTCTestEnv{
		t:          t,
		manager:    manager,
		pendingICE: make(map[string][]string),
		mediaRoot:  mediaRoot,
	}

	manager.SetLocalICECandidateSink(func(sessionID string, candidateJSON string) {
		if err := env.writeSignal(signalMessage{
			Type:      "webrtc.ice_candidate",
			SessionID: sessionID,
			NodeID:    testNodeID,
			Body:      candidateJSON,
		}); err != nil {
			env.setServerError(err)
		}
	})

	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
	}
	env.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/signal" {
			http.NotFound(w, r)
			return
		}

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			env.setServerError(fmt.Errorf("upgrade websocket: %w", err))
			return
		}
		defer conn.Close()

		env.setSignalConn(conn)
		defer env.setSignalConn(nil)

		for {
			var msg signalMessage
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if err := env.handleSignalMessage(msg); err != nil {
				env.setServerError(err)
				_ = env.writeSignal(signalMessage{
					Type:      "webrtc.error",
					SessionID: msg.SessionID,
					NodeID:    testNodeID,
					PeerID:    msg.PeerID,
					Body:      err.Error(),
				})
				return
			}
		}
	}))

	t.Cleanup(func() {
		env.Close()
	})

	controlPlaneClient := desktopapp.NewHTTPControlPlaneClient(env.server.URL)
	env.client = desktopapp.NewWebRTCClient("desktop-app", controlPlaneClient)
	return env
}

func (e *WebRTCTestEnv) Close() {
	e.mu.Lock()
	server := e.server
	e.server = nil
	conn := e.signalConn
	e.signalConn = nil
	e.mu.Unlock()

	if conn != nil {
		_ = conn.Close()
	}
	if server != nil {
		server.Close()
	}
}

func (e *WebRTCTestEnv) ConnectPeers() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := e.client.StartSession(ctx, "", testNodeID); err != nil {
		return fmt.Errorf("start session: %w", err)
	}
	if err := e.client.WaitForControlHello(ctx); err != nil {
		return fmt.Errorf("wait for desktop control hello: %w (state=%s server_error=%v session_id=%s)", err, e.client.State(), e.currentServerError(), e.currentSessionID())
	}

	sessionID := e.currentSessionID()
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("session id not captured")
	}
	if err := e.manager.WaitForControlHello(ctx, sessionID); err != nil {
		return fmt.Errorf("wait for node control hello: %w", err)
	}
	if err := e.currentServerError(); err != nil {
		return err
	}

	e.mu.Lock()
	e.hello = true
	e.mu.Unlock()
	return nil
}

func (e *WebRTCTestEnv) ControlHelloExchanged() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.hello
}

func (e *WebRTCTestEnv) MediaRoot() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mediaRoot
}

func (e *WebRTCTestEnv) Client() *desktopapp.WebRTCClient {
	return e.client
}

func TestControlChannelHelloHandshake(t *testing.T) {
	env := NewWebRTCTestEnv(t)
	if err := env.ConnectPeers(); err != nil {
		t.Fatalf("ConnectPeers() error = %v", err)
	}
	if !env.ControlHelloExchanged() {
		t.Fatal("expected control.hello handshake to succeed")
	}
}

func TestCatalogListReturnsPlayableItems(t *testing.T) {
	env := NewWebRTCTestEnv(t)
	if err := env.ConnectPeers(); err != nil {
		t.Fatalf("ConnectPeers() error = %v", err)
	}

	items, err := env.RequestCatalog("/")
	if err != nil {
		t.Fatalf("RequestCatalog() error = %v", err)
	}
	if len(items) == 0 {
		t.Fatal("expected catalog items")
	}
	if !items[0].Playable {
		t.Fatal("expected playable item")
	}
	if items[0].Name != "movie.mp4" {
		t.Fatalf("name = %s", items[0].Name)
	}
}

func (e *WebRTCTestEnv) handleSignalMessage(msg signalMessage) error {
	switch msg.Type {
	case "webrtc.offer":
		var body sessionDescriptionBody
		if err := decodeSignalBody(msg.Body, &body); err != nil {
			return err
		}

		answer, err := e.manager.HandleOffer(msg.SessionID, body.SDP)
		if err != nil {
			return err
		}

		e.mu.Lock()
		e.sessionID = msg.SessionID
		e.mu.Unlock()
		if err := e.flushPendingICE(msg.SessionID); err != nil {
			return err
		}

		return e.writeSignal(signalMessage{
			Type:      "webrtc.answer",
			SessionID: msg.SessionID,
			NodeID:    testNodeID,
			PeerID:    msg.PeerID,
			Body: mustMarshal(sessionDescriptionBody{
				Type: "answer",
				SDP:  answer,
			}),
		})
	case "webrtc.ice_candidate":
		err := e.manager.AddICECandidate(msg.SessionID, msg.Body)
		if err == nil {
			return nil
		}
		if strings.Contains(err.Error(), "not found") {
			e.enqueuePendingICE(msg.SessionID, msg.Body)
			return nil
		}
		return err
	default:
		return nil
	}
}

func (e *WebRTCTestEnv) writeSignal(msg signalMessage) error {
	e.mu.Lock()
	conn := e.signalConn
	e.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("signal connection is not ready")
	}

	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	return conn.WriteJSON(msg)
}

func (e *WebRTCTestEnv) setSignalConn(conn *websocket.Conn) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.signalConn = conn
}

func (e *WebRTCTestEnv) setServerError(err error) {
	if err == nil {
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.serverError == nil {
		e.serverError = err
	}
}

func (e *WebRTCTestEnv) currentServerError() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.serverError
}

func (e *WebRTCTestEnv) currentSessionID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sessionID
}

func (e *WebRTCTestEnv) enqueuePendingICE(sessionID string, candidateJSON string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pendingICE[sessionID] = append(e.pendingICE[sessionID], candidateJSON)
}

func (e *WebRTCTestEnv) flushPendingICE(sessionID string) error {
	e.mu.Lock()
	candidates := append([]string(nil), e.pendingICE[sessionID]...)
	delete(e.pendingICE, sessionID)
	e.mu.Unlock()

	for _, candidateJSON := range candidates {
		if err := e.manager.AddICECandidate(sessionID, candidateJSON); err != nil {
			return err
		}
	}

	return nil
}

func decodeSignalBody(raw string, target any) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("signal body is empty")
	}
	if err := json.Unmarshal([]byte(raw), target); err != nil {
		return fmt.Errorf("decode signal body: %w", err)
	}
	return nil
}

func mustMarshal(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func (e *WebRTCTestEnv) RequestCatalog(path string) ([]protocol.CatalogItem, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	items, err := e.client.RequestCatalog(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := e.currentServerError(); err != nil {
		return nil, err
	}
	return items, nil
}
