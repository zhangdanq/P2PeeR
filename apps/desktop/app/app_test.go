package app

import (
	"context"
	"testing"
)

type fakeControlPlane struct {
	nodes                []Node
	lastConnectNodeID    string
	loginCalls           int
	nodesCalls           int
	connectNodeCalls     int
}

func (f *fakeControlPlane) Login(_ context.Context, username, password string) (string, error) {
	f.loginCalls++
	if username == "" || password == "" {
		return "", errUnauthenticated
	}
	return "token-1", nil
}

func (f *fakeControlPlane) Nodes(_ context.Context, token string) ([]Node, error) {
	f.nodesCalls++
	if token == "" {
		return nil, errUnauthenticated
	}
	return f.nodes, nil
}

func (f *fakeControlPlane) ConnectNode(_ context.Context, token, nodeID string) (*ConnectResult, error) {
	f.connectNodeCalls++
	if token == "" {
		return nil, errUnauthenticated
	}
	f.lastConnectNodeID = nodeID
	return &ConnectResult{
		NodeID:  nodeID,
		Status:  "pending",
		Message: "placeholder signaling offer sent",
	}, nil
}

func TestApp_LoginThenLoadNodes(t *testing.T) {
	client := &fakeControlPlane{
		nodes: []Node{{ID: "node-dev-001", Name: "home-node-dev", Status: "online"}},
	}
	a := New(client)

	loginResult, err := a.Login("alice", "passw0rd")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if loginResult.Token == "" {
		t.Fatal("expected non-empty token")
	}

	nodes, err := a.Nodes()
	if err != nil {
		t.Fatalf("Nodes() error = %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("len(nodes) = %d", len(nodes))
	}
	if nodes[0].ID != "node-dev-001" {
		t.Fatalf("node id = %s", nodes[0].ID)
	}
	if client.loginCalls != 1 {
		t.Fatalf("login calls = %d", client.loginCalls)
	}
	if client.nodesCalls != 1 {
		t.Fatalf("nodes calls = %d", client.nodesCalls)
	}
}

func TestApp_ConnectNodeTriggersPlaceholderCall(t *testing.T) {
	client := &fakeControlPlane{}
	a := New(client)

	if _, err := a.Login("alice", "passw0rd"); err != nil {
		t.Fatalf("Login() error = %v", err)
	}

	result, err := a.ConnectNode("node-dev-001")
	if err != nil {
		t.Fatalf("ConnectNode() error = %v", err)
	}
	if result.NodeID != "node-dev-001" {
		t.Fatalf("node id = %s", result.NodeID)
	}
	if result.Status != "pending" {
		t.Fatalf("status = %s", result.Status)
	}
	if client.lastConnectNodeID != "node-dev-001" {
		t.Fatalf("last connected node = %s", client.lastConnectNodeID)
	}
	if client.connectNodeCalls != 1 {
		t.Fatalf("connect calls = %d", client.connectNodeCalls)
	}
}

func TestApp_NodesRequiresLogin(t *testing.T) {
	a := New(&fakeControlPlane{})

	if _, err := a.Nodes(); err == nil {
		t.Fatal("expected Nodes() to require login")
	}
}
