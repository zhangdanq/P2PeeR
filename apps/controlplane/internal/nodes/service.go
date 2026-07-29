package nodes

import (
	"sort"
	"sync"
	"time"
)

const (
	StatusOnline  = "online"
	StatusOffline = "offline"
)

type Node struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Runtime  string    `json:"runtime"`
	Status   string    `json:"status"`
	LastSeen time.Time `json:"last_seen"`
}

type Service struct {
	mu        sync.RWMutex
	ttl       time.Duration
	now       func() time.Time
	nodesByID map[string]Node
}

func NewService(ttl time.Duration) *Service {
	return &Service{
		ttl:       ttl,
		now:       time.Now,
		nodesByID: map[string]Node{},
	}
}

func (s *Service) Heartbeat(id, name, runtime string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.nodesByID[id] = Node{
		ID:       id,
		Name:     name,
		Runtime:  runtime,
		Status:   StatusOnline,
		LastSeen: s.now(),
	}
}

func (s *Service) Get(id string) (Node, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	node, ok := s.nodesByID[id]
	if !ok {
		return Node{}, false
	}

	return s.withDerivedStatus(node), true
}

func (s *Service) List() []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]Node, 0, len(s.nodesByID))
	for _, node := range s.nodesByID {
		out = append(out, s.withDerivedStatus(node))
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})

	return out
}

func (s *Service) withDerivedStatus(node Node) Node {
	if s.ttl > 0 && s.now().Sub(node.LastSeen) > s.ttl {
		node.Status = StatusOffline
		return node
	}

	node.Status = StatusOnline
	return node
}
