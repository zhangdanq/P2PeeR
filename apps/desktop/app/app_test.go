package app

import (
	"context"
	"testing"

	"github.com/zth/p2peer/apps/shared/protocol"
)

type fakeControlPlane struct {
	nodes             []Node
	lastConnectNodeID string
	loginCalls        int
	nodesCalls        int
	connectNodeCalls  int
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

type fakeWebRTCSession struct {
	startResult  *ConnectResult
	catalogItems []protocol.CatalogItem
	state        string
	startNodeID  string
	requestPath  string
}

func (f *fakeWebRTCSession) StartSession(_ context.Context, _ string, nodeID string) (*ConnectResult, error) {
	f.startNodeID = nodeID
	return f.startResult, nil
}

func (f *fakeWebRTCSession) RequestCatalog(_ context.Context, path string) ([]protocol.CatalogItem, error) {
	f.requestPath = path
	return f.catalogItems, nil
}

func (f *fakeWebRTCSession) State() string {
	return f.state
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

func TestApp_ConnectNodeLoadsRealCatalogAfterSessionStarts(t *testing.T) {
	client := &fakeControlPlane{}
	session := &fakeWebRTCSession{
		startResult: &ConnectResult{
			NodeID:  "node-dev-001",
			Status:  connectionStateAwaitingAnswer,
			Message: "real webrtc offer sent; awaiting answer",
		},
		catalogItems: []protocol.CatalogItem{
			{
				MediaID:   "movie-001",
				Name:      "movie.mp4",
				Path:      "/movie.mp4",
				Kind:      "video",
				Container: "mp4",
				Playable:  true,
			},
		},
		state: connectionStateCatalogReady,
	}
	a := New(
		client,
		WithWebRTCFactory(func() WebRTCSessionStarter {
			return session
		}),
	)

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
	if result.Status != connectionStateCatalogReady {
		t.Fatalf("status = %s", result.Status)
	}
	if session.startNodeID != "node-dev-001" {
		t.Fatalf("start node id = %s", session.startNodeID)
	}
	if session.requestPath != "/" {
		t.Fatalf("request path = %s", session.requestPath)
	}
	if len(result.CatalogItems) != 1 {
		t.Fatalf("len(result.CatalogItems) = %d", len(result.CatalogItems))
	}
	if result.CatalogItems[0].MediaID != "movie-001" {
		t.Fatalf("media id = %s", result.CatalogItems[0].MediaID)
	}
	if client.lastConnectNodeID != "" {
		t.Fatalf("expected legacy control-plane ConnectNode to stay unused, got %s", client.lastConnectNodeID)
	}
	if client.connectNodeCalls != 0 {
		t.Fatalf("connect calls = %d", client.connectNodeCalls)
	}
	if result.Message == "" {
		t.Fatal("expected catalog ready message")
	}
}

func TestApp_NodesRequiresLogin(t *testing.T) {
	a := New(&fakeControlPlane{})

	if _, err := a.Nodes(); err == nil {
		t.Fatal("expected Nodes() to require login")
	}
}
