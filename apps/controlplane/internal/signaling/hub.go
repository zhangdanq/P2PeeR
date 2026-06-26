package signaling

import (
	"fmt"
	"sync"
)

const (
	MessageTypeOffer        = "webrtc.offer"
	MessageTypeAnswer       = "webrtc.answer"
	MessageTypeICECandidate = "webrtc.ice_candidate"
	MessageTypeError        = "webrtc.error"
)

type Message struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	NodeID    string `json:"node_id"`
	PeerID    string `json:"peer_id"`
	Body      string `json:"body"`
}

type Hub struct {
	mu    sync.RWMutex
	nodes map[string]chan Message
	peers map[string]chan Message
}

func NewHub() *Hub {
	return &Hub{
		nodes: map[string]chan Message{},
		peers: map[string]chan Message{},
	}
}

func (h *Hub) RegisterNode(nodeID string, ch chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.nodes[nodeID] = ch
}

func (h *Hub) RegisterPeer(peerID string, ch chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.peers[peerID] = ch
}

func (h *Hub) UnregisterNode(nodeID string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.nodes, nodeID)
}

func (h *Hub) UnregisterPeer(peerID string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.peers, peerID)
}

func (h *Hub) ForwardToNode(msg Message) error {
	return h.forward(msg.NodeID, msg, h.nodes, "node")
}

func (h *Hub) ForwardToPeer(msg Message) error {
	return h.forward(msg.PeerID, msg, h.peers, "peer")
}

func (h *Hub) forward(targetID string, msg Message, registry map[string]chan Message, targetKind string) error {
	if targetID == "" {
		return fmt.Errorf("%s_id is required", targetKind)
	}

	h.mu.RLock()
	ch, ok := registry[targetID]
	h.mu.RUnlock()
	if !ok {
		return fmt.Errorf("%s %s not connected", targetKind, targetID)
	}

	select {
	case ch <- msg:
		return nil
	default:
		return fmt.Errorf("%s %s outbound channel is full", targetKind, targetID)
	}
}
