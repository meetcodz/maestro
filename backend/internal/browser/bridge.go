package browser

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/browser-copilot/backend/internal/transport"
)

// Sender delivers an outbound Envelope over the active connection.
type Sender func(env transport.Envelope) error

// Bridge correlates outbound browser commands with inbound browser.result events.
type Bridge struct {
	mu      sync.Mutex
	pending map[string]chan transport.Envelope
}

// NewBridge constructs a Bridge for correlating browser requests and results.
func NewBridge() *Bridge {
	return &Bridge{
		pending: make(map[string]chan transport.Envelope),
	}
}

// Execute sends a browser command and waits for the matching browser.result.
func (b *Bridge) Execute(ctx context.Context, send Sender, sessionID, requestID, msgType string, payload any) (transport.BrowserResultPayload, error) {
	if send == nil {
		return transport.BrowserResultPayload{}, errors.New("browser sender is not connected")
	}
	if requestID == "" {
		return transport.BrowserResultPayload{}, errors.New("request_id is required")
	}

	env, err := transport.NewEnvelope(msgType, requestID, sessionID, payload)
	if err != nil {
		return transport.BrowserResultPayload{}, err
	}

	ch := make(chan transport.Envelope, 1)
	b.mu.Lock()
	if _, exists := b.pending[requestID]; exists {
		b.mu.Unlock()
		return transport.BrowserResultPayload{}, fmt.Errorf("duplicate pending request_id %q", requestID)
	}
	b.pending[requestID] = ch
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		delete(b.pending, requestID)
		b.mu.Unlock()
	}()

	if err := send(env); err != nil {
		return transport.BrowserResultPayload{}, fmt.Errorf("dispatch %s: %w", msgType, err)
	}

	select {
	case <-ctx.Done():
		return transport.BrowserResultPayload{}, ctx.Err()
	case resEnv := <-ch:
		res, err := transport.DecodePayload[transport.BrowserResultPayload](resEnv.Payload)
		if err != nil {
			return transport.BrowserResultPayload{}, fmt.Errorf("decode browser.result: %w", err)
		}
		return res, nil
	}
}

// Resolve delivers an incoming browser.result envelope to the waiting caller.
func (b *Bridge) Resolve(env transport.Envelope) bool {
	if env.RequestID == "" {
		return false
	}
	b.mu.Lock()
	ch, ok := b.pending[env.RequestID]
	b.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case ch <- env:
		return true
	default:
		return false
	}
}
