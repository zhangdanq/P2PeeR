package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

var (
	errUserAlreadyExists = errors.New("user already exists")
	errUserNotFound      = errors.New("user not found")
)

// Service owns desktop login accounts and JWT issuing. users is deliberately
// protected by a RWMutex because HTTP handlers may register and login at the
// same time. Password values in this map are bcrypt hashes only.
type Service struct {
	mu        sync.RWMutex
	secret    string
	users     map[string]string
	usersFile string
}

// NewService creates an in-memory service. It is useful in tests, but callers
// that run a real control plane should use NewPersistentService so a restart
// does not erase registered accounts.
func NewService(secret string) *Service {
	return &Service{
		secret: secret,
		users:  map[string]string{},
	}
}

// NewPersistentService restores bcrypt password hashes from usersFile and
// writes future registrations atomically to the same file. A missing file is
// valid on first startup; it means no account has registered yet.
func NewPersistentService(secret, usersFile string) (*Service, error) {
	service := NewService(secret)
	service.usersFile = usersFile
	if usersFile == "" {
		return service, nil
	}

	raw, err := os.ReadFile(usersFile)
	if errors.Is(err, os.ErrNotExist) {
		return service, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read users file: %w", err)
	}
	if err := json.Unmarshal(raw, &service.users); err != nil {
		return nil, fmt.Errorf("decode users file: %w", err)
	}
	if service.users == nil {
		service.users = map[string]string{}
	}
	return service, nil
}

// Register hashes a new password before exposing the account to Login. The
// complete updated map is persisted before replacing s.users, so a disk error
// cannot leave the running process with an account absent from the next boot.
func (s *Service) Register(username, password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.users[username]; exists {
		return errUserAlreadyExists
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	updated := make(map[string]string, len(s.users)+1)
	for name, storedHash := range s.users {
		updated[name] = storedHash
	}
	updated[username] = string(hash)
	if err := s.persistUsers(updated); err != nil {
		return err
	}
	s.users = updated
	return nil
}

// persistUsers uses write-to-temp then rename. Rename is atomic on one
// filesystem, preventing a restart from reading a partially written JSON file.
func (s *Service) persistUsers(users map[string]string) error {
	if s.usersFile == "" {
		return nil
	}
	raw, err := json.Marshal(users)
	if err != nil {
		return fmt.Errorf("encode users file: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.usersFile), 0700); err != nil {
		return fmt.Errorf("create users directory: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(s.usersFile), ".p2peer-users-*")
	if err != nil {
		return fmt.Errorf("create users file: %w", err)
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(0600); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("set users file permissions: %w", err)
	}
	if _, err := temporary.Write(raw); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write users file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close users file: %w", err)
	}
	if err := os.Rename(temporaryName, s.usersFile); err != nil {
		return fmt.Errorf("replace users file: %w", err)
	}
	return nil
}

// Login verifies the bcrypt hash and returns a short-lived signed JWT. The JWT
// authenticates the desktop control-plane session; it is not a replacement for
// the operating-system account used inside the SSH tunnel.
func (s *Service) Login(username, password string) (string, error) {
	s.mu.RLock()
	hash, ok := s.users[username]
	s.mu.RUnlock()
	if !ok {
		return "", errUserNotFound
	}

	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return "", err
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": username,
		"exp": time.Now().Add(15 * time.Minute).Unix(),
	})

	return token.SignedString([]byte(s.secret))
}
