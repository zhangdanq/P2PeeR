package signaling

import "sync"

type Message struct {
	NodeID string `json:"node_id"`
	Type   string `json:"type"`
	Body   string `json:"body"`
}

type Hub struct {
	mu      sync.RWMutex
	clients map[string]chan Message
}

func NewHub() *Hub {
	return &Hub{
		clients: map[string]chan Message{},
	}
}

func (h *Hub) Register(nodeID string, ch chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.clients[nodeID] = ch
}

func (h *Hub) Unregister(nodeID string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.clients, nodeID)
}

func (h *Hub) Forward(msg Message) bool {
	if msg.NodeID == "" {
		return false
	}

	h.mu.RLock()
	ch, ok := h.clients[msg.NodeID]
	h.mu.RUnlock()
	if !ok {
		return false
	}

	select {
	case ch <- msg:
		return true
	default:
		return false
	}
}
