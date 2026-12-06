package transport

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/gorilla/websocket"
)

const (
	authHandshakeTimeout = 5 * time.Second
	writeWait            = 10 * time.Second
	pongWait             = 60 * time.Second
)

// Sender writes a typed Envelope to the active WebSocket connection.
type Sender func(env Envelope) error

// ConnectionCallbacks decouples WebSocket transport from session/agent orchestration.
type ConnectionCallbacks interface {
	NewSessionID() string
	HandleCommand(ctx context.Context, send Sender, sessionID, requestID string, cmd UserCommandPayload)
	HandleBrowserResult(env Envelope)
	HandleConfirmResponse(confirmationID string, approved bool)
	CancelRequest(requestID string) bool
	CancelSession()
}

// Config configures the local HTTP/WebSocket server.
type Config struct {
	Addr                string
	AuthToken           string
	ExpectedExtensionID string
	Logger              *slog.Logger
	NewSessionHandler   func() ConnectionCallbacks
	LLMHealth           func(ctx context.Context) any
}

// Server serves health and authenticated WebSocket endpoints on loopback.
type Server struct {
	cfg      Config
	upgrader websocket.Upgrader
	router   chi.Router
}

// NewServer constructs a configured HTTP/WebSocket Server.
func NewServer(cfg Config) (*Server, error) {
	if err := ValidateLoopbackAddr(cfg.Addr); err != nil {
		return nil, err
	}
	if cfg.AuthToken == "" {
		return nil, errors.New("auth token cannot be empty")
	}
	if cfg.NewSessionHandler == nil {
		return nil, errors.New("NewSessionHandler is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	s := &Server{cfg: cfg}
	s.upgrader = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin: func(r *http.Request) bool {
			return CheckWebSocketOrigin(r, cfg.ExpectedExtensionID)
		},
	}

	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(middleware.RealIP)
	r.Get("/health", s.handleHealth)
	r.Get("/ws", s.handleWebSocket)
	s.router = r
	return s, nil
}

// Handler returns the HTTP handler for serving or testing.
func (s *Server) Handler() http.Handler {
	return s.router
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	payload := map[string]any{
		"status":  "ok",
		"version": ProtocolVersion,
	}
	if s.cfg.LLMHealth != nil {
		payload["llm"] = s.cfg.LLMHealth(r.Context())
	}
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.cfg.Logger.Warn("websocket upgrade rejected", "error", err)
		return
	}
	defer conn.Close()

	conn.SetReadLimit(MaxMessageBytes)

	var writeMu sync.Mutex
	send := func(env Envelope) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
		return conn.WriteJSON(env)
	}

	callbacks := s.cfg.NewSessionHandler()
	sessionID := callbacks.NewSessionID()

	if !s.authenticate(conn, send, sessionID) {
		return
	}

	if s.cfg.LLMHealth != nil {
		go func(ctx context.Context) {
			status := s.cfg.LLMHealth(ctx)
			if env, err := NewEnvelope(TypeLLMStatus, "", sessionID, status); err == nil {
				_ = send(env)
			}
		}(r.Context())
	}

	connCtx, cancelConn := context.WithCancel(r.Context())
	defer func() {
		cancelConn()
		callbacks.CancelSession()
	}()

	_ = conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	for {
		var env Envelope
		if err := conn.ReadJSON(&env); err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				s.cfg.Logger.Debug("websocket closed", "session_id", sessionID, "error", err)
			}
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(pongWait))

		if err := ValidateEnvelope(env); err != nil {
			s.sendError(send, env.RequestID, sessionID, "invalid_envelope", err.Error())
			continue
		}

		switch env.Type {
		case TypePing:
			if pong, err := NewEnvelope(TypePong, env.RequestID, sessionID, nil); err == nil {
				_ = send(pong)
			}

		case TypeBrowserResult:
			callbacks.HandleBrowserResult(env)

		case TypeToolConfirmResponse:
			resp, err := DecodePayload[ToolConfirmResponsePayload](env.Payload)
			if err != nil || resp.ConfirmationID == "" {
				s.sendError(send, env.RequestID, sessionID, "invalid_payload", "confirmation_id is required")
				continue
			}
			callbacks.HandleConfirmResponse(resp.ConfirmationID, resp.Approved)

		case TypeRequestCancel:
			payload, err := DecodePayload[RequestCancelPayload](env.Payload)
			if err != nil || payload.TargetRequestID == "" {
				s.sendError(send, env.RequestID, sessionID, "invalid_payload", "target_request_id is required")
				continue
			}
			callbacks.CancelRequest(payload.TargetRequestID)

		case TypeUserCommand:
			cmd, err := DecodePayload[UserCommandPayload](env.Payload)
			if err != nil {
				s.sendError(send, env.RequestID, sessionID, "invalid_payload", err.Error())
				continue
			}
			reqID := env.RequestID
			if reqID == "" {
				s.sendError(send, "", sessionID, "missing_request_id", "request_id is required for user.command")
				continue
			}
			// Preempt any still-running command in this session immediately.
			callbacks.CancelSession()
			go callbacks.HandleCommand(connCtx, send, sessionID, reqID, cmd)

		default:
			s.sendError(send, env.RequestID, sessionID, "unsupported_type", "unsupported message type: "+env.Type)
		}
	}
}

func (s *Server) authenticate(conn *websocket.Conn, send Sender, sessionID string) bool {
	_ = conn.SetReadDeadline(time.Now().Add(authHandshakeTimeout))
	var env Envelope
	if err := conn.ReadJSON(&env); err != nil {
		return false
	}
	if err := ValidateEnvelope(env); err != nil || env.Type != TypeAuthHello {
		if errEnv, e := NewEnvelope(TypeAuthError, env.RequestID, "", ErrorPayload{
			Code:    "auth_required",
			Message: "first message must be auth.hello",
		}); e == nil {
			_ = send(errEnv)
		}
		return false
	}
	hello, err := DecodePayload[AuthHelloPayload](env.Payload)
	if err != nil || !ConstantTimeTokenMatch(s.cfg.AuthToken, hello.Token) {
		if errEnv, e := NewEnvelope(TypeAuthError, env.RequestID, "", ErrorPayload{
			Code:    "invalid_token",
			Message: "authentication failed",
		}); e == nil {
			_ = send(errEnv)
		}
		return false
	}

	okEnv, err := NewEnvelope(TypeAuthOK, env.RequestID, sessionID, AuthOKPayload{
		SessionID: sessionID,
	})
	if err != nil {
		return false
	}
	return send(okEnv) == nil
}

func (s *Server) sendError(send Sender, requestID, sessionID, code, message string) {
	env, err := NewEnvelope(TypeError, requestID, sessionID, ErrorPayload{
		Code:    code,
		Message: message,
	})
	if err == nil {
		_ = send(env)
	}
}
