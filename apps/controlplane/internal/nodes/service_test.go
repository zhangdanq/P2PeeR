package nodes

import (
	"testing"
	"time"
)

func TestService_HeartbeatMarksNodeOnline(t *testing.T) {
	now := time.Date(2026, 6, 26, 10, 0, 0, 0, time.UTC)

	svc := NewService(2 * time.Minute)
	svc.now = func() time.Time { return now }
	svc.Heartbeat("node-1", "home-node", "wsl")

	node, ok := svc.Get("node-1")
	if !ok {
		t.Fatal("expected node to exist")
	}
	if node.Status != StatusOnline {
		t.Fatalf("status = %s", node.Status)
	}
	if !node.LastSeen.Equal(now) {
		t.Fatalf("last seen = %s", node.LastSeen)
	}
}

func TestService_ListMarksStaleNodeOffline(t *testing.T) {
	now := time.Date(2026, 6, 26, 10, 0, 0, 0, time.UTC)

	svc := NewService(2 * time.Minute)
	svc.now = func() time.Time { return now }
	svc.Heartbeat("node-1", "home-node", "wsl")

	svc.now = func() time.Time { return now.Add(3 * time.Minute) }

	nodes := svc.List()
	if len(nodes) != 1 {
		t.Fatalf("len(nodes) = %d", len(nodes))
	}
	if nodes[0].Status != StatusOffline {
		t.Fatalf("status = %s", nodes[0].Status)
	}
}
