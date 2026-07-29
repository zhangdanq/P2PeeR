package memory

import "sync"

type Store struct {
	mu    sync.RWMutex
	users map[string]string
}

func New() *Store {
	return &Store{
		users: map[string]string{},
	}
}

func (s *Store) SaveUser(username, passwordHash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[username] = passwordHash
}

func (s *Store) User(username string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	hash, ok := s.users[username]
	return hash, ok
}
