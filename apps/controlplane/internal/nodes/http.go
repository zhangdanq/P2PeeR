package nodes

import (
	"encoding/json"
	"net/http"
)

type Handler struct {
	Service *Service
}

type heartbeatRequest struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Runtime string `json:"runtime"`
}

func (h Handler) Heartbeat(w http.ResponseWriter, r *http.Request) {
	var req heartbeatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	h.Service.Heartbeat(req.ID, req.Name, req.Runtime)
	w.WriteHeader(http.StatusAccepted)
}

func (h Handler) List(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h.Service.List())
}
