package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestClientHeartbeat(t *testing.T) {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s", r.Method)
		}
		if r.URL.Path != "/v1/nodes/heartbeat" {
			t.Fatalf("path = %s", r.URL.Path)
		}

		var req HeartbeatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if req.ID != "node-1" || req.Name != "home-node" || req.Runtime != "wsl" {
			t.Fatalf("unexpected heartbeat payload: %+v", req)
		}

		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	client := NewClient(server.URL, server.Client())
	err := client.Heartbeat(context.Background(), HeartbeatRequest{
		ID:      "node-1",
		Name:    "home-node",
		Runtime: "wsl",
	})
	if err != nil {
		t.Fatalf("Heartbeat() error = %v", err)
	}
}

func TestClientOpenControlChannel(t *testing.T) {
	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/signal" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("node_id"); got != "node-1" {
			t.Fatalf("node_id = %s", got)
		}

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Fatalf("upgrade websocket: %v", err)
		}
		defer conn.Close()

		if err := conn.WriteJSON(map[string]string{
			"node_id": "node-1",
			"type":    "hello",
			"body":    "world",
		}); err != nil {
			t.Fatalf("write websocket message: %v", err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, server.Client())
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	conn, err := client.OpenControlChannel(ctx, "node-1")
	if err != nil {
		t.Fatalf("OpenControlChannel() error = %v", err)
	}
	defer conn.Close()

	var msg map[string]string
	if err := conn.ReadJSON(&msg); err != nil {
		t.Fatalf("ReadJSON() error = %v", err)
	}
	if msg["type"] != "hello" {
		t.Fatalf("type = %s", msg["type"])
	}
}

func TestNewSignalMessageAndDecodeBody(t *testing.T) {
	msg, err := NewSignalMessage(
		MessageTypeOffer,
		"sess-1",
		"node-1",
		"peer-1",
		SessionDescriptionBody{
			Type: "offer",
			SDP:  "fake-offer",
		},
	)
	if err != nil {
		t.Fatalf("NewSignalMessage() error = %v", err)
	}

	if msg.Type != MessageTypeOffer {
		t.Fatalf("type = %s", msg.Type)
	}
	if msg.SessionID != "sess-1" {
		t.Fatalf("session_id = %s", msg.SessionID)
	}

	var body SessionDescriptionBody
	if err := msg.DecodeBody(&body); err != nil {
		t.Fatalf("DecodeBody() error = %v", err)
	}
	if body.SDP != "fake-offer" {
		t.Fatalf("sdp = %s", body.SDP)
	}
}
