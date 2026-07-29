package session

import "testing"

func TestBroker_MintAndParse(t *testing.T) {
	broker := NewBroker("dev-secret")

	token, err := broker.Mint("node-1", "alice")
	if err != nil {
		t.Fatalf("Mint() error = %v", err)
	}
	if token == "" {
		t.Fatal("expected non-empty token")
	}

	claims, err := broker.Parse(token)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if claims.NodeID != "node-1" {
		t.Fatalf("node id = %s", claims.NodeID)
	}
	if claims.Username != "alice" {
		t.Fatalf("username = %s", claims.Username)
	}
	if claims.ExpiresAt == nil {
		t.Fatal("expected expiration to be set")
	}
}
