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

// Hub is the in-memory switchboard for signaling WebSockets. It never carries
// file or SSH bytes: it only forwards small WebRTC negotiation messages between
// a named node and a named desktop peer.
//
// Channels are owned by Handler.ServeWS. The mutex protects registry changes;
// the channel send happens after releasing the lock so a slow socket cannot
// block registration or reconnection of other clients.
type Hub struct {
	mu           sync.RWMutex
	nodes        map[string]chan Message
	peers        map[string]chan Message
	sessionPeers map[string]sessionRoute
}

type sessionRoute struct {
	nodeID string
	peerID string
}

// NewHub creates empty registries. sessionPeers is a compatibility route for
// older nodes that emitted a trickle candidate without a peer_id.
func NewHub() *Hub {
	return &Hub{
		nodes:        map[string]chan Message{},
		peers:        map[string]chan Message{},
		sessionPeers: map[string]sessionRoute{},
	}
}

// RegisterNode makes a node reachable by node ID. Re-registering intentionally
// replaces an old WebSocket after a network reconnect.
func (h *Hub) RegisterNode(nodeID string, ch chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.nodes[nodeID] = ch
}

// RegisterPeer makes a desktop peer reachable by peer ID.
func (h *Hub) RegisterPeer(peerID string, ch chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.peers[peerID] = ch
}

// UnregisterNode removes a node only when the caller still owns its current
// registration. A reconnect can register a new channel before the old socket
// has finished shutting down; the old socket must not erase the new one.
func (h *Hub) UnregisterNode(nodeID string, expected ...chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if len(expected) > 0 && h.nodes[nodeID] != expected[0] {
		return
	}
	delete(h.nodes, nodeID)
	h.deleteSessionRoutesLocked(func(route sessionRoute) bool { return route.nodeID == nodeID })
}

// UnregisterPeer has the same ownership check as UnregisterNode.
func (h *Hub) UnregisterPeer(peerID string, expected ...chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if len(expected) > 0 && h.peers[peerID] != expected[0] {
		return
	}
	delete(h.peers, peerID)
	h.deleteSessionRoutesLocked(func(route sessionRoute) bool { return route.peerID == peerID })
}

// ForwardToNode records the initiating peer for an offer, then places the
// message in that node's outbound queue. The session route lets legacy node
// versions send later ICE candidates without losing their destination.
func (h *Hub) ForwardToNode(msg Message) error {
	if msg.Type == MessageTypeOffer && msg.SessionID != "" && msg.PeerID != "" {
		h.mu.Lock()
		h.sessionPeers[msg.SessionID] = sessionRoute{nodeID: msg.NodeID, peerID: msg.PeerID}
		h.mu.Unlock()
	}
	return h.forward(msg.NodeID, msg, h.nodes, "node")
}

// ForwardToPeer delivers node answers and candidates. New nodes include
// peer_id themselves; the fallback is used only while old nodes are upgraded.
func (h *Hub) ForwardToPeer(msg Message) error {
	// Older nodes sent trickle ICE candidates without PeerID. Keep the route
	// established by their offer so those candidates can still reach the peer.
	if msg.PeerID == "" && msg.SessionID != "" {
		h.mu.RLock()
		msg.PeerID = h.sessionPeers[msg.SessionID].peerID
		h.mu.RUnlock()
	}
	return h.forward(msg.PeerID, msg, h.peers, "peer")
}

func (h *Hub) deleteSessionRoutesLocked(matches func(sessionRoute) bool) {
	for sessionID, route := range h.sessionPeers {
		if matches(route) {
			delete(h.sessionPeers, sessionID)
		}
	}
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
