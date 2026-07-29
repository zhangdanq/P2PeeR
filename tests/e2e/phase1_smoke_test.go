package e2e

import "testing"

const (
	expectedNodeID      = "node-dev-001"
	expectedNodeName    = "home-node-dev"
	expectedNodeRuntime = "wsl"
	expectedNodeStatus  = "online"
)

func TestPhase1Smoke(t *testing.T) {
	h := NewHarness(t)

	if err := h.Healthz(); err != nil {
		t.Fatalf("healthz error = %v", err)
	}

	if err := h.NodeHeartbeat(); err != nil {
		t.Fatalf("heartbeat error = %v", err)
	}

	nodes, err := h.Nodes()
	if err != nil {
		t.Fatalf("list nodes error = %v", err)
	}

	if len(nodes) != 1 {
		t.Fatalf("len(nodes) = %d", len(nodes))
	}

	if nodes[0].ID != expectedNodeID {
		t.Fatalf("node id = %s", nodes[0].ID)
	}

	if nodes[0].Name != expectedNodeName {
		t.Fatalf("node name = %s", nodes[0].Name)
	}

	if nodes[0].Runtime != expectedNodeRuntime {
		t.Fatalf("node runtime = %s", nodes[0].Runtime)
	}

	if nodes[0].Status != expectedNodeStatus {
		t.Fatalf("node status = %s", nodes[0].Status)
	}
}
