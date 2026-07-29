package signaling

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestHandler_RoutesOfferAnswerAndICEBetweenPeerAndNode(t *testing.T) {
	server := newSignalTestServer(Handler{Hub: NewHub()})
	defer server.Close()

	nodeConn := dialSignalWS(t, server, "/v1/signal?node_id=node-1")
	defer nodeConn.Close()

	peerConn := dialSignalWS(t, server, "/v1/signal?peer_id=peer-1")
	defer peerConn.Close()

	offer := Message{
		Type:      MessageTypeOffer,
		SessionID: "sess-1",
		NodeID:    "node-1",
		PeerID:    "peer-1",
		Body:      `{"sdp":"fake-offer"}`,
	}
	if err := peerConn.WriteJSON(offer); err != nil {
		t.Fatalf("write offer: %v", err)
	}

	if got := readSignalMessage(t, nodeConn); got != offer {
		t.Fatalf("offer = %#v, want %#v", got, offer)
	}

	answer := Message{
		Type:      MessageTypeAnswer,
		SessionID: "sess-1",
		NodeID:    "node-1",
		PeerID:    "peer-1",
		Body:      `{"sdp":"fake-answer"}`,
	}
	if err := nodeConn.WriteJSON(answer); err != nil {
		t.Fatalf("write answer: %v", err)
	}

	if got := readSignalMessage(t, peerConn); got != answer {
		t.Fatalf("answer = %#v, want %#v", got, answer)
	}

	peerICE := Message{
		Type:      MessageTypeICECandidate,
		SessionID: "sess-1",
		NodeID:    "node-1",
		PeerID:    "peer-1",
		Body:      `{"candidate":"peer-candidate"}`,
	}
	if err := peerConn.WriteJSON(peerICE); err != nil {
		t.Fatalf("write peer ice: %v", err)
	}

	if got := readSignalMessage(t, nodeConn); got != peerICE {
		t.Fatalf("peer ice = %#v, want %#v", got, peerICE)
	}

	nodeICE := Message{
		Type:      MessageTypeICECandidate,
		SessionID: "sess-1",
		NodeID:    "node-1",
		PeerID:    "peer-1",
		Body:      `{"candidate":"node-candidate"}`,
	}
	if err := nodeConn.WriteJSON(nodeICE); err != nil {
		t.Fatalf("write node ice: %v", err)
	}

	if got := readSignalMessage(t, peerConn); got != nodeICE {
		t.Fatalf("node ice = %#v, want %#v", got, nodeICE)
	}
}

func TestHandler_ReturnsWebRTCErrorForUnknownNode(t *testing.T) {
	server := newSignalTestServer(Handler{Hub: NewHub()})
	defer server.Close()

	peerConn := dialSignalWS(t, server, "/v1/signal?peer_id=peer-1")
	defer peerConn.Close()

	if err := peerConn.WriteJSON(Message{
		Type:      MessageTypeOffer,
		SessionID: "sess-404",
		NodeID:    "missing-node",
		PeerID:    "peer-1",
		Body:      `{"sdp":"fake-offer"}`,
	}); err != nil {
		t.Fatalf("write offer: %v", err)
	}

	got := readSignalMessage(t, peerConn)
	if got.Type != MessageTypeError {
		t.Fatalf("type = %s", got.Type)
	}
	if got.SessionID != "sess-404" {
		t.Fatalf("session_id = %s", got.SessionID)
	}
	if !strings.Contains(got.Body, "not connected") {
		t.Fatalf("body = %s", got.Body)
	}
}

func TestHandler_ReturnsWebRTCErrorForUnsupportedDirection(t *testing.T) {
	server := newSignalTestServer(Handler{Hub: NewHub()})
	defer server.Close()

	nodeConn := dialSignalWS(t, server, "/v1/signal?node_id=node-1")
	defer nodeConn.Close()

	if err := nodeConn.WriteJSON(Message{
		Type:      MessageTypeOffer,
		SessionID: "sess-1",
		NodeID:    "node-1",
		PeerID:    "peer-1",
		Body:      `{"sdp":"invalid-offer"}`,
	}); err != nil {
		t.Fatalf("write invalid offer: %v", err)
	}

	got := readSignalMessage(t, nodeConn)
	if got.Type != MessageTypeError {
		t.Fatalf("type = %s", got.Type)
	}
	if !strings.Contains(got.Body, "cannot be sent by node connection") {
		t.Fatalf("body = %s", got.Body)
	}
}

func newSignalTestServer(handler Handler) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/signal", handler.ServeWS)
	return httptest.NewServer(mux)
}

func dialSignalWS(t *testing.T, server *httptest.Server, path string) *websocket.Conn {
	t.Helper()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + path
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", wsURL, err)
	}

	return conn
}

func readSignalMessage(t *testing.T, conn *websocket.Conn) Message {
	t.Helper()

	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline() error = %v", err)
	}

	var msg Message
	if err := conn.ReadJSON(&msg); err != nil {
		t.Fatalf("ReadJSON() error = %v", err)
	}

	return msg
}
