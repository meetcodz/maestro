package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/browser-copilot/backend/internal/agent"
	"github.com/browser-copilot/backend/internal/browser"
	"github.com/browser-copilot/backend/internal/conversation"
	"github.com/browser-copilot/backend/internal/llm"
	"github.com/browser-copilot/backend/internal/session"
	"github.com/browser-copilot/backend/internal/storage"
	"github.com/browser-copilot/backend/internal/tools"
	"github.com/browser-copilot/backend/internal/transport"
)

const defaultAddr = "127.0.0.1:8787"

type sessionAdapter struct {
	sessionMgr   *session.Manager
	bridge       *browser.Bridge
	confirmGate  *agent.ConfirmationGate
	orchestrator *agent.Orchestrator
}

func (a *sessionAdapter) NewSessionID() string {
	return session.NewID("session")
}

func (a *sessionAdapter) HandleCommand(
	ctx context.Context,
	send transport.Sender,
	sessionID string,
	requestID string,
	cmd transport.UserCommandPayload,
) {
	reqCtx, cleanup := a.sessionMgr.StartRequest(ctx, requestID)
	defer cleanup()
	a.orchestrator.HandleCommand(reqCtx, browser.Sender(send), sessionID, requestID, cmd)
}

func (a *sessionAdapter) HandleBrowserResult(env transport.Envelope) {
	a.bridge.Resolve(env)
}

func (a *sessionAdapter) HandleConfirmResponse(confirmationID string, approved bool) {
	a.confirmGate.Resolve(confirmationID, approved)
}

func (a *sessionAdapter) CancelRequest(requestID string) bool {
	return a.sessionMgr.CancelRequest(requestID)
}

func (a *sessionAdapter) CancelSession() {
	a.sessionMgr.CancelAll()
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	addr := os.Getenv("COPILOT_ADDR")
	if addr == "" {
		addr = defaultAddr
	}

	tokenPath := os.Getenv("COPILOT_TOKEN_FILE")
	if tokenPath == "" {
		tokenPath = ".copilot-token"
	}

	token, generated, err := transport.EnsureAuthToken(os.Getenv("COPILOT_AUTH_TOKEN"), tokenPath)
	if err != nil {
		logger.Error("failed to initialize auth token", "error", err)
		os.Exit(1)
	}
	if generated {
		logger.Info("generated local auth token file", "path", tokenPath)
	} else if os.Getenv("COPILOT_AUTH_TOKEN") == "" {
		logger.Info("loaded local auth token file", "path", tokenPath)
	}

	dbPath := os.Getenv("COPILOT_DB_PATH")
	if dbPath == "" {
		dbPath = "copilot.db"
	}
	store, err := storage.OpenSQLite(dbPath)
	if err != nil {
		logger.Error("failed to open sqlite store", "error", err)
		os.Exit(1)
	}
	defer store.Close()

	convMgr := conversation.NewManager(store, 20)
	ollamaClient := llm.NewOllamaClient(os.Getenv("COPILOT_OLLAMA_URL"), os.Getenv("COPILOT_OLLAMA_MODEL"))
	visionModel := os.Getenv("COPILOT_OLLAMA_VISION_MODEL")
	if visionModel == "" {
		visionModel = llm.DefaultVisionModel
	}
	visionClient := llm.NewOllamaClient(os.Getenv("COPILOT_OLLAMA_URL"), visionModel)

	health := ollamaClient.HealthCheck(context.Background())
	if health.Reachable && health.ModelInstalled {
		logger.Info("local ollama model ready", "model", health.Model)
		go func() {
			warmCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			if err := ollamaClient.Warmup(warmCtx); err != nil {
				logger.Warn("ollama warmup failed", "model", health.Model, "error", err)
			} else {
				logger.Info("ollama model warmed up in memory", "model", health.Model)
			}
		}()
	} else {
		logger.Warn("local ollama not ready yet", "model", health.Model, "reachable", health.Reachable, "detail", health.Error)
	}

	visionHealth := visionClient.HealthCheck(context.Background())
	if visionHealth.Reachable && visionHealth.ModelInstalled {
		logger.Info("local ollama vision model ready", "model", visionHealth.Model)
	} else {
		logger.Info("vision model not installed (optional for inspect_screen)", "model", visionHealth.Model)
	}

	registry := tools.NewDefaultRegistry()

	srv, err := transport.NewServer(transport.Config{
		Addr:                addr,
		AuthToken:           token,
		ExpectedExtensionID: os.Getenv("COPILOT_EXTENSION_ID"),
		Logger:              logger,
		LLMHealth: func(ctx context.Context) any {
			return ollamaClient.HealthCheck(ctx)
		},
		NewSessionHandler: func() transport.ConnectionCallbacks {
			bridge := browser.NewBridge()
			confirmGate := agent.NewConfirmationGate()
			return &sessionAdapter{
				sessionMgr:   session.NewManager(),
				bridge:       bridge,
				confirmGate:  confirmGate,
				orchestrator: agent.NewOrchestrator(registry, bridge, ollamaClient, convMgr, confirmGate).WithVisionClient(visionClient),
			}
		},
	})
	if err != nil {
		logger.Error("failed to configure server", "error", err)
		os.Exit(1)
	}

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("browser copilot backend listening", "addr", fmt.Sprintf("http://%s", addr))
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		logger.Error("server error", "error", err)
		os.Exit(1)
	case <-sigCtx.Done():
		logger.Info("shutting down backend")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}
}
