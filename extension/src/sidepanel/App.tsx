import { useEffect, useRef, useState, type FormEvent } from "react";
import type {
  AssistantMessagePayload,
  AssistantStatusPayload,
  BackgroundToPortMessage,
  ConnectionState,
  ErrorPayload,
  ExtensionSettings,
  LLMHealthStatus,
  PortToBackgroundMessage,
  ToolConfirmRequestPayload,
} from "../messaging/protocol";

interface ChatItem {
  id: string;
  requestId?: string;
  role: "user" | "assistant" | "error";
  text: string;
  streaming?: boolean;
}

interface PendingConfirmation extends ToolConfirmRequestPayload {
  requestId?: string;
}

const ONBOARDING_STORAGE_KEY = "maestro_onboarded";

const SAMPLE_COMMANDS = [
  "summarize this page",
  "explain what I selected",
  "open github.com",
  "list open tabs",
];

export function App() {
  const [view, setView] = useState<"welcome" | "main">("welcome");
  const [connState, setConnState] = useState<ConnectionState>("disconnected");
  const [connError, setConnError] = useState<string | undefined>();
  const [llmStatus, setLlmStatus] = useState<LLMHealthStatus | null>(null);
  const [showSettings, setShowSettings] = useState(false);
  const [backendUrl, setBackendUrl] = useState("ws://127.0.0.1:8787/ws");
  const [authToken, setAuthToken] = useState("");
  const [input, setInput] = useState("");
  const [messages, setMessages] = useState<ChatItem[]>([]);
  const [pendingConfirm, setPendingConfirm] = useState<PendingConfirmation | null>(null);
  const [activeRequestId, setActiveRequestId] = useState<string | null>(null);
  const [statusText, setStatusText] = useState<string>("Idle");

  const bottomRef = useRef<HTMLDivElement | null>(null);
  const initializedSettingsRef = useRef(false);
  const suppressedRequestIdsRef = useRef<Set<string>>(new Set());
  const logoUrl = chrome.runtime.getURL("logo.png");

  useEffect(() => {
    void chrome.storage.local.get(ONBOARDING_STORAGE_KEY).then((res) => {
      if (res[ONBOARDING_STORAGE_KEY] === true) {
        setView("main");
      }
    });
  }, []);

  function applyBackgroundMessage(
    msg: BackgroundToPortMessage,
    syncSettingsFields = false
  ) {
    if (msg.type === "connection_state") {
      setConnState(msg.state);
      setConnError(msg.error);
      if (msg.llmStatus !== undefined) {
        setLlmStatus(msg.llmStatus);
      }
      if (syncSettingsFields || !initializedSettingsRef.current) {
        initializedSettingsRef.current = true;
        setBackendUrl(msg.settings.backendUrl);
        setAuthToken(msg.settings.authToken);
        if (!msg.settings.authToken) {
          setShowSettings(true);
        }
      }
      return;
    }

    if (msg.type === "backend_event") {
      const env = msg.envelope;
      if (env.request_id && suppressedRequestIdsRef.current.has(env.request_id)) {
        return;
      }
      if (env.type === "assistant.status") {
        const payload = env.payload as AssistantStatusPayload;
        setStatusText(payload.message || payload.state);
        if (
          payload.state === "completed" ||
          payload.state === "error" ||
          payload.state === "cancelled"
        ) {
          setActiveRequestId(null);
          setPendingConfirm(null);
        }
      } else if (env.type === "assistant.message") {
        const payload = env.payload as AssistantMessagePayload;
        const reqId = env.request_id || "msg";
        setMessages((prev) => {
          let matchIdx = -1;
          for (let i = prev.length - 1; i >= 0; i--) {
            if (prev[i].role === "assistant" && prev[i].requestId === reqId) {
              matchIdx = i;
              break;
            }
          }
          if (matchIdx >= 0 && (prev[matchIdx].streaming || payload.replace)) {
            if (payload.replace && !payload.text && !payload.final) {
              return prev.filter((_, idx) => idx !== matchIdx);
            }
            const updated = [...prev];
            updated[matchIdx] = {
              ...prev[matchIdx],
              text: payload.replace
                ? payload.text
                : prev[matchIdx].text + payload.text,
              streaming: !payload.final,
            };
            return updated;
          }
          if (!payload.text && payload.final) {
            return prev;
          }
          return [
            ...prev,
            {
              id: `${reqId}_${Date.now()}`,
              requestId: reqId,
              role: "assistant",
              text: payload.text,
              streaming: !payload.final,
            },
          ];
        });
        if (payload.final) {
          setActiveRequestId(null);
        }
      } else if (env.type === "tool.confirm_request") {
        const payload = env.payload as ToolConfirmRequestPayload;
        setPendingConfirm({
          ...payload,
          requestId: env.request_id,
        });
      } else if (env.type === "error") {
        const payload = env.payload as ErrorPayload;
        setMessages((prev) => [
          ...prev,
          {
            id: `${env.request_id || "err"}_${Date.now()}`,
            role: "error",
            text: `${payload.code}: ${payload.message}`,
          },
        ]);
        setActiveRequestId(null);
        setPendingConfirm(null);
      }
    }
  }

  async function sendToBackground(
    msg: PortToBackgroundMessage,
    syncSettingsFields = false
  ): Promise<void> {
    try {
      const reply = (await chrome.runtime.sendMessage(
        msg
      )) as BackgroundToPortMessage | undefined;
      if (reply) {
        applyBackgroundMessage(reply, syncSettingsFields);
      }
    } catch (err) {
      setConnState("disconnected");
      setConnError(
        err instanceof Error ? err.message : "Failed to reach extension service worker."
      );
    }
  }

  useEffect(() => {
    let disposed = false;
    let port: chrome.runtime.Port | null = null;
    let reconnectTimer: number | null = null;

    const openPort = () => {
      if (disposed) return;
      port = chrome.runtime.connect({ name: "sidepanel" });
      port.onMessage.addListener((msg: BackgroundToPortMessage) => {
        applyBackgroundMessage(msg, false);
      });
      port.onDisconnect.addListener(() => {
        port = null;
        if (!disposed) {
          reconnectTimer = window.setTimeout(openPort, 1000);
        }
      });
    };

    openPort();
    void sendToBackground({ type: "get_status" }, true);

    return () => {
      disposed = true;
      if (reconnectTimer !== null) {
        clearTimeout(reconnectTimer);
      }
      port?.disconnect();
    };
  }, []);

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [messages, pendingConfirm]);

  function enterWorkspace(openSettings = false) {
    void chrome.storage.local.set({ [ONBOARDING_STORAGE_KEY]: true });
    if (openSettings) {
      setShowSettings(true);
    }
    setView("main");
  }

  function submitCommand(rawText: string) {
    const text = rawText.trim();
    if (!text) return;

    if (activeRequestId) {
      suppressedRequestIdsRef.current.add(activeRequestId);
      void sendToBackground({
        type: "cancel_request",
        targetRequestId: activeRequestId,
      });
      setPendingConfirm(null);
    }

    const requestId = `req_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
    setMessages((prev) => [
      ...prev.map((m) => (m.streaming ? { ...m, streaming: false } : m)),
      { id: `${requestId}_user`, role: "user", text },
    ]);
    setActiveRequestId(requestId);
    setStatusText("Sending...");
    setInput("");

    void sendToBackground({
      type: "send_command",
      requestId,
      text,
    });
  }

  function handleFormSubmit(e: FormEvent) {
    e.preventDefault();
    submitCommand(input);
  }

  async function handleSaveSettings(e: FormEvent) {
    e.preventDefault();
    const next: ExtensionSettings = {
      backendUrl: backendUrl.trim() || "ws://127.0.0.1:8787/ws",
      authToken: authToken.trim(),
    };
    setShowSettings(false);
    await sendToBackground({ type: "save_settings", settings: next }, true);
  }

  function handleCancel() {
    if (!activeRequestId) return;
    void sendToBackground({
      type: "cancel_request",
      targetRequestId: activeRequestId,
    });
    setStatusText("Cancelling...");
    setPendingConfirm(null);
  }

  function handleConfirmDecision(approved: boolean) {
    if (!pendingConfirm) return;
    const current = pendingConfirm;
    setPendingConfirm(null);
    void sendToBackground({
      type: "confirm_tool",
      requestId: current.requestId,
      confirmationId: current.confirmation_id,
      approved,
    });
  }

  const stateLabel: Record<ConnectionState, string> = {
    connected: "Connected",
    connecting: "Connecting...",
    disconnected: "Disconnected",
    auth_error: "Auth error",
  };

  const llmSummary = llmStatus
    ? llmStatus.reachable && llmStatus.model_installed
      ? `LLM: ${llmStatus.model}`
      : llmStatus.reachable
        ? `Pull ${llmStatus.model}`
        : "Ollama offline"
    : null;

  if (view === "welcome") {
    return (
      <div className="app welcome-shell">
        <div className="welcome-content">
          <div className="welcome-hero">
            <div className="welcome-logo-wrap">
              <img src={logoUrl} alt="Maestro" className="welcome-logo" />
            </div>
            <span className="welcome-badge">Local-First Browser Assistant</span>
            <h1 className="welcome-title">Meet Maestro</h1>
            <p className="welcome-subtitle">
              Control Chrome, summarize webpages, and run multi-step browser tasks
              using your local Ollama model—fast, private, and under your control.
            </p>
          </div>

          <div className="feature-list">
            <div className="feature-card">
              <div className="feature-icon" aria-hidden="true">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
                  <path d="M12 2L19 21l-7-4-7 4 7-19z" strokeLinejoin="round" />
                </svg>
              </div>
              <div>
                <div className="feature-title">Browser Control</div>
                <div className="feature-desc">
                  Open sites, switch tabs, search inside apps, and click or type
                  on active pages through validated tools.
                </div>
              </div>
            </div>

            <div className="feature-card">
              <div className="feature-icon" aria-hidden="true">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
                  <rect x="4" y="4" width="16" height="16" rx="3" />
                  <path d="M8 9h8M8 13h8M8 17h5" strokeLinecap="round" />
                </svg>
              </div>
              <div>
                <div className="feature-title">Webpage Intelligence</div>
                <div className="feature-desc">
                  Summarize articles, explain highlighted text, and ask follow-up
                  questions grounded in the page you are viewing.
                </div>
              </div>
            </div>

            <div className="feature-card">
              <div className="feature-icon" aria-hidden="true">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
                  <path d="M12 3l7 3v6c0 4.5-3 7.8-7 9-4-1.2-7-4.5-7-9V6l7-3z" />
                  <path d="M9.5 12l1.8 1.8L15 10" strokeLinecap="round" strokeLinejoin="round" />
                </svg>
              </div>
              <div>
                <div className="feature-title">Local &amp; Safe by Default</div>
                <div className="feature-desc">
                  Runs over a loopback Go backend (`127.0.0.1`) with token auth,
                  untrusted-page isolation, and zero cloud inference.
                </div>
              </div>
            </div>
          </div>

          <div className="welcome-status-pill">
            <span className={`status-dot ${connState}`} />
            <span>
              Backend: {stateLabel[connState]}
              {llmSummary ? ` • ${llmSummary}` : ""}
            </span>
          </div>
        </div>

        <div className="welcome-footer">
          <button
            type="button"
            className="btn-primary btn-welcome"
            onClick={() => enterWorkspace(false)}
          >
            Open Workspace
          </button>
          {!authToken && (
            <button
              type="button"
              className="btn-link"
              onClick={() => enterWorkspace(true)}
            >
              Configure backend token first
            </button>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="app">
      <header className="header">
        <div className="header-left">
          <img src={logoUrl} alt="Maestro" className="header-logo" />
          <div className="brand-stack">
            <h1 className="title">Maestro</h1>
            <span className="status-inline">
              <span className={`status-dot ${connState}`} title={stateLabel[connState]} />
              <span>{stateLabel[connState]}</span>
            </span>
          </div>
        </div>
        <div className="header-actions">
          {connState !== "connected" && (
            <button
              type="button"
              className="btn-secondary"
              onClick={() => void sendToBackground({ type: "reconnect" })}
            >
              Reconnect
            </button>
          )}
          {messages.length > 0 && (
            <button
              type="button"
              className="btn-secondary"
              onClick={() => {
                setMessages([]);
                setActiveRequestId(null);
                setPendingConfirm(null);
                void sendToBackground({ type: "reconnect" });
              }}
              title="Clear chat view"
            >
              Clear
            </button>
          )}
          <button
            type="button"
            className="btn-secondary"
            onClick={() => setView("welcome")}
            title="About Maestro"
          >
            About
          </button>
          <button
            type="button"
            className={`btn-secondary ${showSettings ? "active" : ""}`}
            onClick={() => setShowSettings((prev) => !prev)}
          >
            {showSettings ? "Close" : "Settings"}
          </button>
        </div>
      </header>

      {showSettings && (
        <form className="settings-panel" onSubmit={handleSaveSettings}>
          <div className="field">
            <label htmlFor="backend-url">Backend WebSocket URL</label>
            <input
              id="backend-url"
              type="text"
              value={backendUrl}
              onChange={(e) => setBackendUrl(e.target.value)}
            />
          </div>
          <div className="field">
            <label htmlFor="auth-token">Local Auth Token</label>
            <input
              id="auth-token"
              type="password"
              placeholder="Paste token from backend/.copilot-token"
              value={authToken}
              onChange={(e) => setAuthToken(e.target.value)}
            />
          </div>
          <p className="settings-hint">
            Start the Go server and paste the token generated in{" "}
            <code>backend/.copilot-token</code>.
          </p>
          <button type="submit" className="btn-primary btn-save">
            Save &amp; Connect
          </button>
        </form>
      )}

      {connError && connState !== "connected" && (
        <div className="banner">{connError}</div>
      )}

      <main className="messages">
        {messages.length === 0 ? (
          <div className="empty-state">
            <img src={logoUrl} alt="Maestro" className="empty-logo" />
            <div className="empty-heading">Ready to help</div>
            <div className="empty-sub">
              Ask about the current page, run a multi-step action, or pick a prompt:
            </div>
            <div className="chips">
              {SAMPLE_COMMANDS.map((cmd) => (
                <button
                  key={cmd}
                  type="button"
                  className="chip"
                  disabled={connState !== "connected"}
                  onClick={() => submitCommand(cmd)}
                >
                  {cmd}
                </button>
              ))}
            </div>
          </div>
        ) : (
          messages.map((m) => (
            <div key={m.id} className={`msg-row ${m.role}`}>
              <div className="msg-label">
                {m.role === "user" ? "You" : m.role === "error" ? "Error" : "Maestro"}
              </div>
              <div className={`msg ${m.role}`}>
                {m.text || (m.streaming ? "Thinking..." : "")}
              </div>
            </div>
          ))
        )}

        {pendingConfirm && (
          <div className="confirm-card">
            <div className="confirm-title">Confirmation Required</div>
            <div className="confirm-summary">{pendingConfirm.summary}</div>
            {pendingConfirm.arguments && (
              <pre className="confirm-args">
                {JSON.stringify(pendingConfirm.arguments, null, 2)}
              </pre>
            )}
            <div className="confirm-actions">
              <button
                type="button"
                className="btn-primary btn-confirm"
                onClick={() => handleConfirmDecision(true)}
              >
                Approve
              </button>
              <button
                type="button"
                className="btn-secondary"
                onClick={() => handleConfirmDecision(false)}
              >
                Deny
              </button>
            </div>
          </div>
        )}

        <div ref={bottomRef} />
      </main>

      <div className="status-bar">
        <span className="status-text">
          {activeRequestId && <span className="pulse-dot" />}
          <span>
            {statusText}
            {llmSummary ? ` • ${llmSummary}` : ""}
          </span>
        </span>
        {activeRequestId && (
          <button type="button" className="btn-secondary btn-cancel" onClick={handleCancel}>
            Cancel
          </button>
        )}
      </div>

      <form className="composer" onSubmit={handleFormSubmit}>
        <input
          type="text"
          placeholder={
            connState === "connected"
              ? "Ask Maestro anything or command Chrome..."
              : "Connect to backend first..."
          }
          value={input}
          onChange={(e) => setInput(e.target.value)}
          disabled={connState !== "connected"}
        />
        <button
          type="submit"
          className="btn-primary btn-send"
          disabled={connState !== "connected" || !input.trim()}
        >
          Send
        </button>
      </form>
    </div>
  );
}
