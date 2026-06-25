package auth

import "testing"

func TestService_RegisterAndLogin(t *testing.T) {
	svc := NewService("dev-secret")

	if err := svc.Register("alice", "passw0rd"); err != nil {
		t.Fatalf("register error = %v", err)
	}

	token, err := svc.Login("alice", "passw0rd")
	if err != nil {
		t.Fatalf("login error = %v", err)
	}

	if token == "" {
		t.Fatal("expected non-empty token")
	}
}
