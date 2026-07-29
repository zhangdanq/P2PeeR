package auth

import (
	"path/filepath"
	"testing"
)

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

func TestPersistentServiceRetainsRegisteredUser(t *testing.T) {
	usersFile := filepath.Join(t.TempDir(), "users.json")
	service, err := NewPersistentService("dev-secret", usersFile)
	if err != nil {
		t.Fatalf("NewPersistentService() error = %v", err)
	}
	if err := service.Register("alice", "passw0rd"); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	restarted, err := NewPersistentService("dev-secret", usersFile)
	if err != nil {
		t.Fatalf("NewPersistentService() after restart error = %v", err)
	}
	if _, err := restarted.Login("alice", "passw0rd"); err != nil {
		t.Fatalf("Login() after restart error = %v", err)
	}
}
