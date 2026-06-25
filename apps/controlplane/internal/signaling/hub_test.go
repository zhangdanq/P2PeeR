package signaling

import "testing"

func TestHub_ForwardsOfferToRegisteredNode(t *testing.T) {
	hub := NewHub()
	nodeCh := make(chan Message, 1)
	hub.Register("node-1", nodeCh)

	ok := hub.Forward(Message{
		NodeID: "node-1",
		Type:   "offer",
		Body:   `{"sdp":"fake"}`,
	})
	if !ok {
		t.Fatal("expected message to be forwarded")
	}

	msg := <-nodeCh
	if msg.Type != "offer" {
		t.Fatalf("type = %s", msg.Type)
	}
	if msg.Body != `{"sdp":"fake"}` {
		t.Fatalf("body = %s", msg.Body)
	}
}

func TestHub_UnregisterStopsForwarding(t *testing.T) {
	hub := NewHub()
	nodeCh := make(chan Message, 1)
	hub.Register("node-1", nodeCh)
	hub.Unregister("node-1")

	ok := hub.Forward(Message{
		NodeID: "node-1",
		Type:   "offer",
	})
	if ok {
		t.Fatal("expected forwarding to fail after unregister")
	}
}
