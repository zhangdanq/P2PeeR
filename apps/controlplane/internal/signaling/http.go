package signaling

import (
	"net/http"

	"github.com/gorilla/websocket"

	"github.com/zth/p2peer/apps/controlplane/internal/session"
)

type Handler struct {
	Hub      *Hub
	Broker   *session.Broker
	Upgrader websocket.Upgrader
}

func (h Handler) ServeWS(w http.ResponseWriter, r *http.Request) {
	if h.Hub == nil {
		http.Error(w, "signaling hub not configured", http.StatusInternalServerError)
		return
	}

	peerID := r.URL.Query().Get("peer_id")
	if peerID == "" {
		peerID = r.URL.Query().Get("node_id")
	}

	if token := r.URL.Query().Get("session_token"); token != "" && h.Broker != nil {
		claims, err := h.Broker.Parse(token)
		if err != nil {
			http.Error(w, "invalid session token", http.StatusUnauthorized)
			return
		}
		if peerID == "" {
			peerID = claims.NodeID
		}
	}

	if peerID == "" {
		http.Error(w, "peer_id or node_id is required", http.StatusBadRequest)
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

	outbound := make(chan Message, 16)
	h.Hub.Register(peerID, outbound)
	defer h.Hub.Unregister(peerID)

	done := make(chan struct{})
	defer close(done)

	go func() {
		for {
			select {
			case <-done:
				return
			case msg := <-outbound:
				if err := conn.WriteJSON(msg); err != nil {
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
		_ = h.Hub.Forward(msg)
	}
}
