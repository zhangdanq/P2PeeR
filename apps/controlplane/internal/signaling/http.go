package signaling

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"github.com/zth/p2peer/apps/controlplane/internal/session"
)

const (
	defaultSignalPongWait     = 60 * time.Second
	defaultSignalPingInterval = 25 * time.Second
	defaultSignalWriteWait    = 10 * time.Second
)

type clientRole string

const (
	roleNode clientRole = "node"
	rolePeer clientRole = "peer"
)

// Handler upgrades /v1/signal HTTP requests into long-lived WebSockets and
// routes only role-appropriate signaling messages through Hub.
type Handler struct {
	Hub      *Hub
	Broker   *session.Broker
	Upgrader websocket.Upgrader
}

// ServeWS owns one socket and its outbound channel for its entire lifetime.
// A separate writer goroutine is required because a peer can receive messages
// while this goroutine is blocked reading its next inbound message.
func (h Handler) ServeWS(w http.ResponseWriter, r *http.Request) {
	if h.Hub == nil {
		http.Error(w, "signaling hub not configured", http.StatusInternalServerError)
		return
	}

	role, connectionID, status, err := h.resolveConnection(r)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}

	upgrader := h.Upgrader
	if upgrader.CheckOrigin == nil {
		upgrader.CheckOrigin = func(*http.Request) bool { return true }
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(defaultSignalPongWait)); err != nil {
		return
	}
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(defaultSignalPongWait))
	})

	outbound := make(chan Message, 16)
	switch role {
	case roleNode:
		h.Hub.RegisterNode(connectionID, outbound)
		defer h.Hub.UnregisterNode(connectionID, outbound)
	case rolePeer:
		h.Hub.RegisterPeer(connectionID, outbound)
		defer h.Hub.UnregisterPeer(connectionID, outbound)
	default:
		http.Error(w, "unsupported signaling role", http.StatusInternalServerError)
		return
	}

	done := make(chan struct{})
	defer close(done)

	go func() {
		ticker := time.NewTicker(defaultSignalPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case msg := <-outbound:
				if err := conn.SetWriteDeadline(time.Now().Add(defaultSignalWriteWait)); err != nil {
					_ = conn.Close()
					return
				}
				if err := conn.WriteJSON(msg); err != nil {
					_ = conn.Close()
					return
				}
			case <-ticker.C:
				deadline := time.Now().Add(defaultSignalWriteWait)
				if err := conn.SetWriteDeadline(deadline); err != nil {
					_ = conn.Close()
					return
				}
				if err := conn.WriteControl(websocket.PingMessage, nil, deadline); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	for {
		var msg Message
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		if err := h.routeMessage(role, msg); err != nil {
			select {
			case outbound <- errorMessage(msg, err):
			default:
			}
		}
	}
}

// resolveConnection derives exactly one role. Nodes identify with node_id;
// desktops identify with peer_id. A session token may supply a node ID for
// deployments that use brokered node sessions.
func (h Handler) resolveConnection(r *http.Request) (clientRole, string, int, error) {
	peerID := r.URL.Query().Get("peer_id")
	nodeID := r.URL.Query().Get("node_id")

	if token := r.URL.Query().Get("session_token"); token != "" && h.Broker != nil {
		claims, err := h.Broker.Parse(token)
		if err != nil {
			return "", "", http.StatusUnauthorized, fmt.Errorf("invalid session token")
		}
		if nodeID == "" {
			nodeID = claims.NodeID
		}
	}

	if peerID != "" && nodeID != "" {
		return "", "", http.StatusBadRequest, fmt.Errorf("peer_id and node_id cannot both be set")
	}
	if nodeID != "" {
		return roleNode, nodeID, http.StatusOK, nil
	}
	if peerID != "" {
		return rolePeer, peerID, http.StatusOK, nil
	}

	return "", "", http.StatusBadRequest, fmt.Errorf("peer_id or node_id is required")
}

func (h Handler) routeMessage(role clientRole, msg Message) error {
	switch role {
	case rolePeer:
		switch msg.Type {
		case MessageTypeOffer, MessageTypeICECandidate:
			return h.Hub.ForwardToNode(msg)
		case MessageTypeAnswer, MessageTypeError:
			return fmt.Errorf("%s cannot be sent by peer connection", msg.Type)
		default:
			return fmt.Errorf("unsupported signaling message type %q", msg.Type)
		}
	case roleNode:
		switch msg.Type {
		case MessageTypeAnswer, MessageTypeICECandidate, MessageTypeError:
			return h.Hub.ForwardToPeer(msg)
		case MessageTypeOffer:
			return fmt.Errorf("%s cannot be sent by node connection", msg.Type)
		default:
			return fmt.Errorf("unsupported signaling message type %q", msg.Type)
		}
	default:
		return fmt.Errorf("unsupported signaling role %q", role)
	}
}

func errorMessage(msg Message, err error) Message {
	return Message{
		Type:      MessageTypeError,
		SessionID: msg.SessionID,
		NodeID:    msg.NodeID,
		PeerID:    msg.PeerID,
		Body:      err.Error(),
	}
}
