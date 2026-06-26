package signaling

import "testing"

func TestHub_ForwardsOfferBySessionAndNode(t *testing.T) {
	hub := NewHub()
	nodeCh := make(chan Message, 1)
	hub.RegisterNode("node-1", nodeCh)

	err := hub.ForwardToNode(Message{
		Type:      MessageTypeOffer,
		SessionID: "sess-1",
		NodeID:    "node-1",
		PeerID:    "peer-1",
		Body:      `{"sdp":"fake-offer"}`,
	})
	if err != nil {
		t.Fatalf("ForwardToNode() error = %v", err)
	}

	msg := <-nodeCh
	if msg.Type != MessageTypeOffer {
		t.Fatalf("type = %s", msg.Type)
	}
	if msg.SessionID != "sess-1" {
		t.Fatalf("session_id = %s", msg.SessionID)
	}
	if msg.PeerID != "peer-1" {
		t.Fatalf("peer_id = %s", msg.PeerID)
	}
	if msg.Body != `{"sdp":"fake-offer"}` {
		t.Fatalf("body = %s", msg.Body)
	}
}

func TestHub_ForwardsAnswerToPeer(t *testing.T) {
	hub := NewHub()
	peerCh := make(chan Message, 1)
	hub.RegisterPeer("peer-1", peerCh)

	err := hub.ForwardToPeer(Message{
		Type:      MessageTypeAnswer,
		SessionID: "sess-1",
		NodeID:    "node-1",
		PeerID:    "peer-1",
		Body:      `{"sdp":"fake-answer"}`,
	})
	if err != nil {
		t.Fatalf("ForwardToPeer() error = %v", err)
	}

	msg := <-peerCh
	if msg.Type != MessageTypeAnswer {
		t.Fatalf("type = %s", msg.Type)
	}
	if msg.SessionID != "sess-1" {
		t.Fatalf("session_id = %s", msg.SessionID)
	}
	if msg.NodeID != "node-1" {
		t.Fatalf("node_id = %s", msg.NodeID)
	}
}

func TestHub_UnregisterStopsForwarding(t *testing.T) {
	hub := NewHub()
	nodeCh := make(chan Message, 1)
	hub.RegisterNode("node-1", nodeCh)
	hub.UnregisterNode("node-1")

	err := hub.ForwardToNode(Message{
		Type:   MessageTypeOffer,
		NodeID: "node-1",
	})
	if err == nil {
		t.Fatal("expected forwarding to fail after unregister")
	}
}
