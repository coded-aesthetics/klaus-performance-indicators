package hookstate

import (
	"strings"
	"sync"
	"time"
)

type HookEvent struct {
	SessionID string
	Message   string
	Title     string
	Timestamp time.Time
}

type Store struct {
	mu     sync.RWMutex
	events map[string]HookEvent
}

func New() *Store {
	return &Store{events: make(map[string]HookEvent)}
}

func (s *Store) SetWaiting(sessionID, message, title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events[sessionID] = HookEvent{
		SessionID: sessionID,
		Message:   message,
		Title:     title,
		Timestamp: time.Now(),
	}
}

func (s *Store) ClearWaiting(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.events, sessionID)
}

func (s *Store) GetWaitingByFilePath(path string) *HookEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for sessionID, evt := range s.events {
		if strings.Contains(path, sessionID) {
			e := evt
			return &e
		}
	}
	return nil
}

func (s *Store) IsConfigured() bool {
	return s != nil
}

func (s *Store) Cleanup(maxAge time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-maxAge)
	for id, evt := range s.events {
		if evt.Timestamp.Before(cutoff) {
			delete(s.events, id)
		}
	}
}
