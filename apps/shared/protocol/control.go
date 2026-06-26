package protocol

const (
	ControlHelloType = "control.hello"
	ControlReadyType = "control.ready"
	ControlErrorType = "control.error"
	ControlPingType  = "control.ping"
)

type ControlHelloPayload struct {
	Role            string `json:"role"`
	ProtocolVersion int    `json:"protocol_version"`
	NodeID          string `json:"node_id,omitempty"`
	PeerID          string `json:"peer_id,omitempty"`
}

type ControlReadyPayload struct {
	State string `json:"state"`
}

type ControlPingPayload struct {
	SentAt string `json:"sent_at,omitempty"`
}
