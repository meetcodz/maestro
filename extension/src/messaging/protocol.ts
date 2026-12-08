export const PROTOCOL_VERSION = 1;

export type EventType =
  | "auth.hello"
  | "auth.ok"
  | "auth.error"
  | "user.command"
  | "assistant.status"
  | "assistant.message"
  | "browser.navigate"
  | "browser.search"
  | "browser.get_current_tab"
  | "browser.get_page_content"
  | "browser.click"
  | "browser.click_text"
  | "browser.type"
  | "browser.scroll"
  | "browser.scroll_to_text"
  | "browser.find_elements"
  | "browser.press_key"
  | "browser.list_tabs"
  | "browser.switch_tab"
  | "browser.new_tab"
  | "browser.close_tab"
  | "browser.go_back"
  | "browser.inspect_screen"
  | "browser.result"
  | "tool.confirm_request"
  | "tool.confirm_response"
  | "llm.status"
  | "request.cancel"
  | "error"
  | "ping"
  | "pong";

export interface Envelope<T = unknown> {
  version: number;
  type: EventType;
  request_id?: string;
  session_id?: string;
  payload?: T;
}

export interface AuthOKPayload {
  session_id: string;
}

export interface LatencyMetrics {
  intent_ms: number;
  snapshot_ms?: number;
  llm_ttft_ms?: number;
  tool_ms?: number;
  e2e_ms: number;
}

export interface AssistantStatusPayload {
  state: string;
  message?: string;
  metrics?: LatencyMetrics;
}

export interface AssistantMessagePayload {
  text: string;
  final: boolean;
  replace?: boolean;
}

export interface BrowserNavigatePayload {
  url: string;
  new_tab?: boolean;
}

export interface BrowserSearchPayload {
  query: string;
}

export interface BrowserClickPayload {
  element_ref: string;
}

export interface BrowserTextTargetPayload {
  text: string;
}

export interface BrowserGetPageContentPayload {
  offset?: number;
  tab_id?: number;
}

export interface BrowserInspectScreenPayload {
  annotate?: boolean;
}

export interface BrowserTypePayload {
  element_ref?: string;
  target?: string;
  text: string;
  press_enter?: boolean;
}

export interface BrowserPressKeyPayload {
  key: string;
}

export interface BrowserScrollPayload {
  direction: "up" | "down" | "top" | "bottom";
}

export interface BrowserSwitchTabPayload {
  tab_id: number;
}

export interface BrowserCloseTabPayload {
  tab_id?: number;
}

export interface PageElement {
  ref: string;
  tag: string;
  type?: string;
  region?: string;
  label: string;
  hints?: string;
  href?: string;
  value?: string;
}

export interface PageCard {
  index: number;
  ref: string;
  title: string;
  meta?: string;
  href?: string;
}

export interface TabInfo {
  tab_id: number;
  title: string;
  url: string;
  active: boolean;
}

export interface BrowserResultPayload {
  success: boolean;
  url?: string;
  title?: string;
  tab_id?: number;
  content?: string;
  selected_text?: string;
  headings?: string[];
  cards?: PageCard[];
  elements?: PageElement[];
  tabs?: TabInfo[];
  total_length?: number;
  offset?: number;
  has_more?: boolean;
  image_base64?: string;
  expected_url?: string;
  message?: string;
  error?: string;
}

export interface ToolConfirmRequestPayload {
  confirmation_id: string;
  tool_name: string;
  summary: string;
  arguments?: Record<string, unknown>;
}

export interface LLMHealthStatus {
  reachable: boolean;
  model: string;
  model_installed: boolean;
  available_models?: string[];
  error?: string;
}

export interface ErrorPayload {
  code: string;
  message: string;
}

export type ConnectionState =
  | "disconnected"
  | "connecting"
  | "connected"
  | "auth_error";

export interface ExtensionSettings {
  backendUrl: string;
  authToken: string;
}

export type PortToBackgroundMessage =
  | { type: "get_status" }
  | { type: "reconnect" }
  | { type: "save_settings"; settings: ExtensionSettings }
  | { type: "send_command"; requestId: string; text: string }
  | { type: "cancel_request"; targetRequestId: string }
  | {
      type: "confirm_tool";
      requestId?: string;
      confirmationId: string;
      approved: boolean;
    };

export type BackgroundToPortMessage =
  | {
      type: "connection_state";
      state: ConnectionState;
      sessionId: string | null;
      error?: string;
      settings: ExtensionSettings;
      llmStatus?: LLMHealthStatus | null;
    }
  | { type: "backend_event"; envelope: Envelope };
