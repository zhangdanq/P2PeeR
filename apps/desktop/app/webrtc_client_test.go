package app

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
)

type fakeSignalOpener struct {
	conn  signalConn
	err   error
	token string
}

func (f *fakeSignalOpener) OpenSignalChannel(_ context.Context, token string) (signalConn, error) {
	f.token = token
	return f.conn, f.err
}

type fakeSignalConn struct {
	mu     sync.Mutex
	writes []signalMessage
	closed bool
}

func (f *fakeSignalConn) ReadJSON(v any) error {
	_ = v
	return io.EOF
}

func (f *fakeSignalConn) WriteJSON(v any) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}

	var msg signalMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return err
	}
	f.writes = append(f.writes, msg)
	return nil
}

func (f *fakeSignalConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeSignalConn) Writes() []signalMessage {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]signalMessage, len(f.writes))
	copy(out, f.writes)
	return out
}

func TestWebRTCClient_StartSessionCreatesOfferAndMovesToAwaitingAnswer(t *testing.T) {
	conn := &fakeSignalConn{}
	opener := &fakeSignalOpener{conn: conn}
	client := NewWebRTCClient(
		"desktop-1",
		opener,
		WithSessionIDGenerator(func(nodeID string) string {
			if nodeID != "node-dev-001" {
				t.Fatalf("nodeID = %s", nodeID)
			}
			return "sess-1"
		}),
	)

	result, err := client.StartSession(context.Background(), "token-1", "node-dev-001")
	if err != nil {
		t.Fatalf("StartSession() error = %v", err)
	}

	if result.Status != connectionStateAwaitingAnswer {
		t.Fatalf("status = %s", result.Status)
	}
	if client.State() != connectionStateAwaitingAnswer {
		t.Fatalf("client state = %s", client.State())
	}
	if opener.token != "token-1" {
		t.Fatalf("token = %s", opener.token)
	}
	if client.session == nil || client.session.pc == nil {
		t.Fatal("expected active peer connection session")
	}
	if client.session.controlDC == nil || client.session.controlDC.Label() != controlDataChannelLabel {
		t.Fatal("expected control data channel")
	}
	if client.session.catalogDC == nil || client.session.catalogDC.Label() != catalogDataChannelLabel {
		t.Fatal("expected catalog data channel")
	}

	writes := conn.Writes()
	if len(writes) == 0 {
		t.Fatal("expected at least one signaling message")
	}

	offer, ok := findSignalMessage(writes, "webrtc.offer")
	if !ok {
		t.Fatalf("expected offer in signaling writes, got %#v", writes)
	}
	if offer.Type != "webrtc.offer" {
		t.Fatalf("type = %s", offer.Type)
	}
	if offer.SessionID != "sess-1" {
		t.Fatalf("session_id = %s", offer.SessionID)
	}
	if offer.NodeID != "node-dev-001" {
		t.Fatalf("node_id = %s", offer.NodeID)
	}
	if offer.PeerID != "desktop-1" {
		t.Fatalf("peer_id = %s", offer.PeerID)
	}

	var body sessionDescriptionBody
	if err := decodeSignalBody(offer.Body, &body); err != nil {
		t.Fatalf("decodeSignalBody() error = %v", err)
	}
	if body.Type != "offer" {
		t.Fatalf("body type = %s", body.Type)
	}
	if body.SDP == "" {
		t.Fatal("expected non-empty sdp")
	}
}

func TestWebRTCClient_StartSessionRequiresNodeID(t *testing.T) {
	client := NewWebRTCClient("desktop-1", &fakeSignalOpener{conn: &fakeSignalConn{}})

	if _, err := client.StartSession(context.Background(), "token-1", ""); err == nil {
		t.Fatal("expected StartSession() to reject empty node id")
	}
}

func findSignalMessage(messages []signalMessage, messageType string) (signalMessage, bool) {
	for _, msg := range messages {
		if msg.Type == messageType {
			return msg, true
		}
	}
	return signalMessage{}, false
}
