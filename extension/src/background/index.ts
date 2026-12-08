import {
  PROTOCOL_VERSION,
  type AuthOKPayload,
  type BackgroundToPortMessage,
  type ConnectionState,
  type Envelope,
  type ErrorPayload,
  type ExtensionSettings,
  type LLMHealthStatus,
  type PortToBackgroundMessage,
} from "../messaging/protocol";
import { executeBrowserCommand } from "../tools";

const DEFAULT_SETTINGS: ExtensionSettings = {
  backendUrl: "ws://127.0.0.1:8787/ws",
  authToken: "",
};

const STORAGE_KEY = "copilot_settings";

let settings: ExtensionSettings = { ...DEFAULT_SETTINGS };
let connectionState: ConnectionState = "disconnected";
let sessionId: string | null = null;
let lastError: string | undefined;
let llmStatus: LLMHealthStatus | null = null;
let socket: WebSocket | null = null;
let keepaliveTimer: number | null = null;
let reconnectTimer: number | null = null;

const ports = new Set<chrome.runtime.Port>();

chrome.sidePanel
  .setPanelBehavior({ openPanelOnActionClick: true })
  .catch(() => {});

async function loadSettings(): Promise<ExtensionSettings> {
  const result = await chrome.storage.local.get(STORAGE_KEY);
  const stored = result[STORAGE_KEY] as Partial<ExtensionSettings> | undefined;
  settings = {
    backendUrl: stored?.backendUrl?.trim() || DEFAULT_SETTINGS.backendUrl,
    authToken: stored?.authToken?.trim() || "",
  };
  return settings;
}

function currentStateMessage(): BackgroundToPortMessage {
  return {
    type: "connection_state",
    state: connectionState,
    sessionId,
    error: lastError,
    settings,
    llmStatus,
  };
}

function broadcast(msg: BackgroundToPortMessage): void {
  for (const port of ports) {
    try {
      port.postMessage(msg);
    } catch {
      ports.delete(port);
    }
  }
}

function broadcastState(): void {
  broadcast(currentStateMessage());
}

function stopTimers(): void {
  if (keepaliveTimer !== null) {
    clearInterval(keepaliveTimer);
    keepaliveTimer = null;
  }
  if (reconnectTimer !== null) {
    clearTimeout(reconnectTimer);
    reconnectTimer = null;
  }
}

function sendEnvelope<T>(env: Envelope<T>): boolean {
  if (!socket || socket.readyState !== WebSocket.OPEN) {
    return false;
  }
  socket.send(JSON.stringify(env));
  return true;
}

function scheduleReconnect(): void {
  if (reconnectTimer !== null || !settings.authToken || ports.size === 0) {
    return;
  }
  reconnectTimer = setTimeout(() => {
    reconnectTimer = null;
    void connect();
  }, 3000) as unknown as number;
}

async function connect(): Promise<void> {
  await loadSettings();
  stopTimers();

  if (socket) {
    socket.onclose = null;
    socket.close();
    socket = null;
  }

  if (!settings.authToken) {
    connectionState = "disconnected";
    sessionId = null;
    lastError = "Enter your local backend token in Settings to connect.";
    broadcastState();
    return;
  }

  let ws: WebSocket;
  try {
    ws = new WebSocket(settings.backendUrl);
  } catch (err) {
    connectionState = "disconnected";
    sessionId = null;
    lastError =
      err instanceof Error ? err.message : "Invalid backend WebSocket URL.";
    broadcastState();
    return;
  }

  connectionState = "connecting";
  sessionId = null;
  lastError = undefined;
  broadcastState();
  socket = ws;

  ws.onopen = () => {
    const authEnv: Envelope<{ token: string }> = {
      version: PROTOCOL_VERSION,
      type: "auth.hello",
      request_id: `auth_${Date.now()}`,
      payload: { token: settings.authToken },
    };
    ws.send(JSON.stringify(authEnv));
  };

  ws.onmessage = async (event) => {
    let env: Envelope;
    try {
      env = JSON.parse(String(event.data)) as Envelope;
    } catch {
      return;
    }

    if (env.type === "auth.ok") {
      const payload = env.payload as AuthOKPayload;
      connectionState = "connected";
      sessionId = payload.session_id;
      lastError = undefined;
      broadcastState();

      keepaliveTimer = setInterval(() => {
        sendEnvelope({
          version: PROTOCOL_VERSION,
          type: "ping",
          request_id: `ping_${Date.now()}`,
          session_id: sessionId ?? undefined,
        });
      }, 20000) as unknown as number;
      return;
    }

    if (env.type === "auth.error") {
      const errPayload = env.payload as ErrorPayload | undefined;
      connectionState = "auth_error";
      sessionId = null;
      lastError = errPayload?.message || "Authentication failed.";
      broadcastState();
      ws.close();
      return;
    }

    if (env.type === "llm.status") {
      llmStatus = env.payload as LLMHealthStatus;
      broadcastState();
      return;
    }

    if (env.type === "pong") {
      return;
    }

    if (
      env.type === "browser.navigate" ||
      env.type === "browser.search" ||
      env.type === "browser.get_current_tab" ||
      env.type === "browser.get_page_content" ||
      env.type === "browser.click" ||
      env.type === "browser.click_text" ||
      env.type === "browser.type" ||
      env.type === "browser.scroll" ||
      env.type === "browser.scroll_to_text" ||
      env.type === "browser.find_elements" ||
      env.type === "browser.press_key" ||
      env.type === "browser.list_tabs" ||
      env.type === "browser.switch_tab" ||
      env.type === "browser.new_tab" ||
      env.type === "browser.close_tab" ||
      env.type === "browser.go_back" ||
      env.type === "browser.inspect_screen"
    ) {
      const result = await executeBrowserCommand(env);
      sendEnvelope({
        version: PROTOCOL_VERSION,
        type: "browser.result",
        request_id: env.request_id,
        session_id: env.session_id ?? sessionId ?? undefined,
        payload: result,
      });
      return;
    }

    broadcast({
      type: "backend_event",
      envelope: env,
    });
  };

  ws.onerror = () => {
    if (connectionState !== "auth_error") {
      lastError = "Unable to reach local Go backend.";
    }
  };

  ws.onclose = () => {
    stopTimers();
    socket = null;
    sessionId = null;
    llmStatus = null;
    if (connectionState !== "auth_error") {
      connectionState = "disconnected";
      if (!lastError) {
        lastError = "Disconnected from backend.";
      }
      scheduleReconnect();
    }
    broadcastState();
  };
}

async function handleAction(
  msg: PortToBackgroundMessage
): Promise<BackgroundToPortMessage> {
  switch (msg.type) {
    case "get_status":
      await loadSettings();
      if (connectionState === "disconnected" && settings.authToken) {
        void connect();
      }
      return currentStateMessage();

    case "save_settings":
      await chrome.storage.local.set({ [STORAGE_KEY]: msg.settings });
      await connect();
      return currentStateMessage();

    case "reconnect":
      await connect();
      return currentStateMessage();

    case "send_command":
      if (connectionState !== "connected" || !sessionId) {
        return {
          type: "backend_event",
          envelope: {
            version: PROTOCOL_VERSION,
            type: "error",
            request_id: msg.requestId,
            payload: {
              code: "not_connected",
              message: "Not connected to local backend.",
            },
          },
        };
      }
      sendEnvelope({
        version: PROTOCOL_VERSION,
        type: "user.command",
        request_id: msg.requestId,
        session_id: sessionId,
        payload: {
          text: msg.text,
          input_mode: "text",
        },
      });
      return currentStateMessage();

    case "confirm_tool":
      if (connectionState === "connected" && sessionId) {
        sendEnvelope({
          version: PROTOCOL_VERSION,
          type: "tool.confirm_response",
          request_id: msg.requestId ?? `confirm_${Date.now()}`,
          session_id: sessionId,
          payload: {
            confirmation_id: msg.confirmationId,
            approved: msg.approved,
          },
        });
      }
      return currentStateMessage();

    case "cancel_request":
      if (connectionState === "connected" && sessionId) {
        sendEnvelope({
          version: PROTOCOL_VERSION,
          type: "request.cancel",
          request_id: `cancel_${Date.now()}`,
          session_id: sessionId,
          payload: { target_request_id: msg.targetRequestId },
        });
      }
      return currentStateMessage();
  }
}

chrome.runtime.onMessage.addListener(
  (msg: PortToBackgroundMessage, _sender, sendResponse) => {
    if (!msg || typeof msg.type !== "string") {
      return false;
    }
    void handleAction(msg)
      .then((reply) => sendResponse(reply))
      .catch((err) => {
        sendResponse({
          type: "connection_state",
          state: "disconnected",
          sessionId: null,
          error: err instanceof Error ? err.message : "Background error",
          settings,
        } satisfies BackgroundToPortMessage);
      });
    return true;
  }
);

chrome.runtime.onConnect.addListener((port) => {
  if (port.name !== "sidepanel") {
    return;
  }
  ports.add(port);
  try {
    port.postMessage(currentStateMessage());
  } catch {
    ports.delete(port);
  }

  port.onMessage.addListener((msg: PortToBackgroundMessage) => {
    void handleAction(msg).then((reply) => {
      if (reply.type === "backend_event") {
        try {
          port.postMessage(reply);
        } catch {
          ports.delete(port);
        }
      }
    });
  });

  port.onDisconnect.addListener(() => {
    ports.delete(port);
  });
});

void loadSettings().then(() => {
  if (settings.authToken) {
    void connect();
  }
});
