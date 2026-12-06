package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
)

// Manager tracks an active WebSocket session and cancellable in-flight requests.
type Manager struct {
	mu       sync.Mutex
	requests map[string]context.CancelFunc
}

// NewManager creates a new session Manager.
func NewManager() *Manager {
	return &Manager{
		requests: make(map[string]context.CancelFunc),
	}
}

// NewID generates a random opaque identifier with the given prefix.
func NewID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

// StartRequest derives a cancellable context registered under requestID.
func (m *Manager) StartRequest(parent context.Context, requestID string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	m.mu.Lock()
	m.requests[requestID] = cancel
	m.mu.Unlock()

	cleanup := func() {
		m.mu.Lock()
		delete(m.requests, requestID)
		m.mu.Unlock()
		cancel()
	}
	return ctx, cleanup
}

// CancelRequest cancels an in-flight request if it exists.
func (m *Manager) CancelRequest(requestID string) bool {
	m.mu.Lock()
	cancel, ok := m.requests[requestID]
	m.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

// CancelAll cancels every active request in the session.
func (m *Manager) CancelAll() {
	m.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(m.requests))
	for id, cancel := range m.requests {
		cancels = append(cancels, cancel)
		delete(m.requests, id)
	}
	m.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
}
