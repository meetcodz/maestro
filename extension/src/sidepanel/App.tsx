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

const SAMPLE_COMMANDS = [
  "summarize this page",
  "explain what I selected",
  "open github.com",
  "list open tabs",
];

export function App() {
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
          const lastIdx = prev.length - 1;
          const last = lastIdx >= 0 ? prev[lastIdx] : null;
          if (last && last.role === "assistant" && last.requestId === reqId && last.streaming) {
            const updated = [...prev];
            updated[lastIdx] = {
              ...last,
              text: last.text + payload.text,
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

  function submitCommand(rawText: string) {
    const text = rawText.trim();
    if (!text) return;

    const requestId = `req_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
    setMessages((prev) => [
      ...prev,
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

  const logoUrl = chrome.runtime.getURL("logo.png");

  return (
    <div className="app">
      <header className="header">
        <div className="header-left">
          <img src={logoUrl} alt="Maestro" className="header-logo" />
          <h1 className="title">Maestro</h1>
          <span className={`status-dot ${connState}`} title={stateLabel[connState]} />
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
          <button
            type="button"
            className="btn-secondary"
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
          <button type="submit" className="btn-primary" style={{ padding: "7px 12px" }}>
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
            <div>
              <strong>Maestro — Local AI</strong>
            </div>
            <div>
              Use fast commands or ask in natural language (powered by local Ollama).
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
            <div key={m.id} className={`msg ${m.role}`}>
              {m.text || (m.streaming ? "..." : "")}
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
                className="btn-primary"
                style={{ padding: "6px 12px" }}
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
        <span>
          {stateLabel[connState]} • {statusText}
          {llmSummary ? ` • ${llmSummary}` : ""}
        </span>
        {activeRequestId && (
          <button type="button" className="btn-secondary" onClick={handleCancel}>
            Cancel
          </button>
        )}
      </div>

      <form className="composer" onSubmit={handleFormSubmit}>
        <input
          type="text"
          placeholder={
            connState === "connected"
              ? "Ask anything or type a command..."
              : "Connect to backend first..."
          }
          value={input}
          onChange={(e) => setInput(e.target.value)}
          disabled={connState !== "connected"}
        />
        <button
          type="submit"
          className="btn-primary"
          disabled={connState !== "connected" || !input.trim()}
        >
          Send
        </button>
      </form>
    </div>
  );
}
