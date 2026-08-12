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

func TestHub_ForwardsLegacyNodeICEUsingOfferSessionRoute(t *testing.T) {
	hub := NewHub()
	nodeCh := make(chan Message, 1)
	peerCh := make(chan Message, 1)
	hub.RegisterNode("node-1", nodeCh)
	hub.RegisterPeer("peer-1", peerCh)

	if err := hub.ForwardToNode(Message{
		Type:      MessageTypeOffer,
		SessionID: "sess-1",
		NodeID:    "node-1",
		PeerID:    "peer-1",
	}); err != nil {
		t.Fatalf("ForwardToNode() error = %v", err)
	}
	<-nodeCh

	if err := hub.ForwardToPeer(Message{
		Type:      MessageTypeICECandidate,
		SessionID: "sess-1",
		NodeID:    "node-1",
		Body:      `{"candidate":"candidate:1 1 udp 1 127.0.0.1 3478 typ host"}`,
	}); err != nil {
		t.Fatalf("ForwardToPeer() error = %v", err)
	}

	if got := <-peerCh; got.PeerID != "peer-1" {
		t.Fatalf("peer_id = %q, want peer-1", got.PeerID)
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

func TestHub_StaleNodeUnregisterKeepsReplacementRegistration(t *testing.T) {
	hub := NewHub()
	oldChannel := make(chan Message, 1)
	newChannel := make(chan Message, 1)
	hub.RegisterNode("node-1", oldChannel)
	hub.RegisterNode("node-1", newChannel)

	hub.UnregisterNode("node-1", oldChannel)
	if err := hub.ForwardToNode(Message{Type: MessageTypeOffer, NodeID: "node-1"}); err != nil {
		t.Fatalf("ForwardToNode() after stale unregister error = %v", err)
	}
	if got := <-newChannel; got.NodeID != "node-1" {
		t.Fatalf("forwarded node id = %q", got.NodeID)
	}
}

func TestHub_StalePeerUnregisterKeepsReplacementRegistration(t *testing.T) {
	hub := NewHub()
	oldChannel := make(chan Message, 1)
	newChannel := make(chan Message, 1)
	hub.RegisterPeer("peer-1", oldChannel)
	hub.RegisterPeer("peer-1", newChannel)

	hub.UnregisterPeer("peer-1", oldChannel)
	if err := hub.ForwardToPeer(Message{Type: MessageTypeAnswer, PeerID: "peer-1"}); err != nil {
		t.Fatalf("ForwardToPeer() after stale unregister error = %v", err)
	}
	if got := <-newChannel; got.PeerID != "peer-1" {
		t.Fatalf("forwarded peer id = %q", got.PeerID)
	}
}

func TestHub_UnregisterRemovesCompatibilitySessionRoutes(t *testing.T) {
	hub := NewHub()
	nodeCh := make(chan Message, 1)
	peerCh := make(chan Message, 1)
	hub.RegisterNode("node-1", nodeCh)
	hub.RegisterPeer("peer-1", peerCh)
	if err := hub.ForwardToNode(Message{
		Type: MessageTypeOffer, SessionID: "sess-1", NodeID: "node-1", PeerID: "peer-1",
	}); err != nil {
		t.Fatal(err)
	}
	<-nodeCh

	hub.UnregisterPeer("peer-1", peerCh)
	if _, exists := hub.sessionPeers["sess-1"]; exists {
		t.Fatal("peer unregister left a stale compatibility route")
	}
}
