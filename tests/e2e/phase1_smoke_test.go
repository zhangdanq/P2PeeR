package e2e

import "testing"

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

	if nodes[0].ID != "node-dev-001" {
		t.Fatalf("node id = %s", nodes[0].ID)
	}

	if nodes[0].Status != "online" {
		t.Fatalf("node status = %s", nodes[0].Status)
	}
}
