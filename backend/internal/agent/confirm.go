package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/browser-copilot/backend/internal/browser"
	"github.com/browser-copilot/backend/internal/session"
	"github.com/browser-copilot/backend/internal/transport"
)

// ConfirmationGate manages pending user confirmation prompts for sensitive actions.
type ConfirmationGate struct {
	mu      sync.Mutex
	pending map[string]chan bool
}

// NewConfirmationGate creates a ConfirmationGate.
func NewConfirmationGate() *ConfirmationGate {
	return &ConfirmationGate{
		pending: make(map[string]chan bool),
	}
}

// Request sends tool.confirm_request to the extension and waits for user approval or cancellation.
func (g *ConfirmationGate) Request(
	ctx context.Context,
	send browser.Sender,
	sessionID string,
	requestID string,
	toolName string,
	summary string,
	args map[string]any,
) (bool, error) {
	if send == nil {
		return false, errors.New("cannot request confirmation without active connection")
	}

	confirmID := session.NewID("confirm")
	ch := make(chan bool, 1)

	g.mu.Lock()
	g.pending[confirmID] = ch
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.pending, confirmID)
		g.mu.Unlock()
	}()

	env, err := transport.NewEnvelope(transport.TypeToolConfirmRequest, requestID, sessionID, transport.ToolConfirmRequestPayload{
		ConfirmationID: confirmID,
		ToolName:       toolName,
		Summary:        summary,
		Arguments:      args,
	})
	if err != nil {
		return false, fmt.Errorf("build confirmation request: %w", err)
	}
	if err := send(env); err != nil {
		return false, fmt.Errorf("send confirmation request: %w", err)
	}

	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case approved := <-ch:
		return approved, nil
	}
}

// Resolve delivers a user's approval decision to a waiting Request.
func (g *ConfirmationGate) Resolve(confirmationID string, approved bool) bool {
	if confirmationID == "" {
		return false
	}
	g.mu.Lock()
	ch, ok := g.pending[confirmationID]
	g.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case ch <- approved:
		return true
	default:
		return false
	}
}
