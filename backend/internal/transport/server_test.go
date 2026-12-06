package transport_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/browser-copilot/backend/internal/agent"
	"github.com/browser-copilot/backend/internal/browser"
	"github.com/browser-copilot/backend/internal/session"
	"github.com/browser-copilot/backend/internal/tools"
	"github.com/browser-copilot/backend/internal/transport"
	"github.com/gorilla/websocket"
)

type testSession struct {
	mgr   *session.Manager
	br    *browser.Bridge
	orch  *agent.Orchestrator
}

func (s *testSession) NewSessionID() string { return "session_test" }
func (s *testSession) HandleCommand(ctx context.Context, send transport.Sender, sessionID, reqID string, cmd transport.UserCommandPayload) {
	c, cleanup := s.mgr.StartRequest(ctx, reqID)
	defer cleanup()
	s.orch.HandleCommand(c, browser.Sender(send), sessionID, reqID, cmd)
}
func (s *testSession) HandleBrowserResult(env transport.Envelope) { s.br.Resolve(env) }
func (s *testSession) HandleConfirmResponse(string, bool)             {}
func (s *testSession) CancelRequest(reqID string) bool                { return s.mgr.CancelRequest(reqID) }
func (s *testSession) CancelSession()                                 { s.mgr.CancelAll() }

func TestWebSocketOpenCommandEndToEnd(t *testing.T) {
	registry := tools.NewDefaultRegistry()
	srv, err := transport.NewServer(transport.Config{
		Addr:      "127.0.0.1:8787",
		AuthToken: "secret-test-token",
		NewSessionHandler: func() transport.ConnectionCallbacks {
			br := browser.NewBridge()
			return &testSession{
				mgr:  session.NewManager(),
				br:   br,
				orch: agent.NewOrchestrator(registry, br, nil, nil, nil),
			}
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"

	// Non-extension origins must be rejected.
	badHeader := http.Header{"Origin": []string{"https://evil.example"}}
	if _, resp, err := websocket.DefaultDialer.Dial(wsURL, badHeader); err == nil {
		t.Fatalf("expected non-extension origin to be rejected")
	} else if resp != nil && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unexpected status for bad origin: %d", resp.StatusCode)
	}

	extHeader := http.Header{"Origin": []string{"chrome-extension://abcdefghijklmnop"}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, extHeader)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	// Authenticate.
	hello, _ := transport.NewEnvelope(transport.TypeAuthHello, "auth_1", "", transport.AuthHelloPayload{
		Token: "secret-test-token",
	})
	if err := conn.WriteJSON(hello); err != nil {
		t.Fatalf("write auth.hello: %v", err)
	}

	var authResp transport.Envelope
	if err := conn.ReadJSON(&authResp); err != nil {
		t.Fatalf("read auth.ok: %v", err)
	}
	if authResp.Type != transport.TypeAuthOK {
		t.Fatalf("expected auth.ok, got %s", authResp.Type)
	}

	// Send "open github.com".
	cmdEnv, _ := transport.NewEnvelope(transport.TypeUserCommand, "req_001", authResp.SessionID, transport.UserCommandPayload{
		Text:      "open github.com",
		InputMode: "text",
	})
	if err := conn.WriteJSON(cmdEnv); err != nil {
		t.Fatalf("write user.command: %v", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))

	var gotNavigate bool
	var gotMessage bool
	for !gotMessage {
		var env transport.Envelope
		if err := conn.ReadJSON(&env); err != nil {
			t.Fatalf("read envelope: %v", err)
		}
		switch env.Type {
		case transport.TypeBrowserNavigate:
			gotNavigate = true
			nav, err := transport.DecodePayload[transport.BrowserNavigatePayload](env.Payload)
			if err != nil {
				t.Fatalf("decode navigate: %v", err)
			}
			if nav.URL != "https://github.com" {
				t.Fatalf("got URL %q, want https://github.com", nav.URL)
			}
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com",
				Title:   "GitHub",
				TabID:   42,
			})
			if err := conn.WriteJSON(resEnv); err != nil {
				t.Fatalf("write browser.result: %v", err)
			}
		case transport.TypeAssistantMessage:
			gotMessage = true
			msg, err := transport.DecodePayload[transport.AssistantMessagePayload](env.Payload)
			if err != nil {
				t.Fatalf("decode assistant.message: %v", err)
			}
			if !strings.Contains(msg.Text, "https://github.com") {
				t.Fatalf("unexpected assistant message: %q", msg.Text)
			}
		case transport.TypeError:
			t.Fatalf("unexpected error envelope: %s", string(env.Payload))
		}
	}

	if !gotNavigate {
		t.Fatalf("expected browser.navigate before completion")
	}
}
