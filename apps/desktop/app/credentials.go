package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

const keychainService = "com.p2peer.desktop.credentials"
const keychainAccount = "login"

var errCredentialsNotFound = errors.New("saved credentials not found")

// SavedCredentials is deliberately returned only to the local desktop UI.
// On macOS its password is stored in the user's Keychain, not in a file.
type SavedCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

type credentialStore interface {
	Load(ctx context.Context) (SavedCredentials, error)
	Save(ctx context.Context, credentials SavedCredentials) error
	Delete(ctx context.Context) error
}

type KeychainCredentialStore struct {
	service string
}

func NewKeychainCredentialStore() *KeychainCredentialStore {
	return &KeychainCredentialStore{service: keychainService}
}

func (s *KeychainCredentialStore) Load(ctx context.Context) (SavedCredentials, error) {
	if s == nil || s.service == "" {
		return SavedCredentials{}, errCredentialsNotFound
	}
	command := exec.CommandContext(ctx, "security", "find-generic-password", "-s", s.service, "-a", keychainAccount, "-w")
	raw, err := command.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return SavedCredentials{}, errCredentialsNotFound
		}
		return SavedCredentials{}, fmt.Errorf("read macOS Keychain: %w", err)
	}

	var credentials SavedCredentials
	if err := json.Unmarshal(raw, &credentials); err != nil {
		return SavedCredentials{}, fmt.Errorf("decode saved credentials: %w", err)
	}
	credentials.Username = strings.TrimSpace(credentials.Username)
	credentials.Remember = credentials.Username != "" && credentials.Password != ""
	if !credentials.Remember {
		return SavedCredentials{}, errCredentialsNotFound
	}
	return credentials, nil
}

func (s *KeychainCredentialStore) Save(ctx context.Context, credentials SavedCredentials) error {
	if s == nil || s.service == "" {
		return errors.New("macOS Keychain is not configured")
	}
	credentials.Username = strings.TrimSpace(credentials.Username)
	credentials.Remember = true
	if credentials.Username == "" || credentials.Password == "" {
		return errors.New("username and password are required")
	}
	raw, err := json.Marshal(credentials)
	if err != nil {
		return fmt.Errorf("encode saved credentials: %w", err)
	}
	command := exec.CommandContext(ctx, "security", "add-generic-password", "-U", "-s", s.service, "-a", keychainAccount, "-w", string(raw))
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("save to macOS Keychain: %s", strings.TrimSpace(string(output)))
	}
	return nil
}

func (s *KeychainCredentialStore) Delete(ctx context.Context) error {
	if s == nil || s.service == "" {
		return nil
	}
	command := exec.CommandContext(ctx, "security", "delete-generic-password", "-s", s.service, "-a", keychainAccount)
	if output, err := command.CombinedOutput(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil
		}
		return fmt.Errorf("delete from macOS Keychain: %s", strings.TrimSpace(string(output)))
	}
	return nil
}
