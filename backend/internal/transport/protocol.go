package transport

import (
	"encoding/json"
	"errors"
	"fmt"
)

const (
	// ProtocolVersion is the current WebSocket JSON envelope version.
	ProtocolVersion = 1

	// MaxMessageBytes caps inbound WebSocket payload sizes (2 MiB to carry compressed JPEG screenshots).
	MaxMessageBytes = 2 * 1024 * 1024
)

// WebSocket event types.
const (
	TypeAuthHello             = "auth.hello"
	TypeAuthOK                = "auth.ok"
	TypeAuthError             = "auth.error"
	TypeUserCommand           = "user.command"
	TypeAssistantStatus       = "assistant.status"
	TypeAssistantMessage      = "assistant.message"
	TypeBrowserNavigate       = "browser.navigate"
	TypeBrowserSearch         = "browser.search"
	TypeBrowserGetTab         = "browser.get_current_tab"
	TypeBrowserGetPageContent = "browser.get_page_content"
	TypeBrowserClick          = "browser.click"
	TypeBrowserClickText      = "browser.click_text"
	TypeBrowserType           = "browser.type"
	TypeBrowserScroll         = "browser.scroll"
	TypeBrowserScrollToText   = "browser.scroll_to_text"
	TypeBrowserFindElements   = "browser.find_elements"
	TypeBrowserPressKey       = "browser.press_key"
	TypeBrowserListTabs       = "browser.list_tabs"
	TypeBrowserSwitchTab      = "browser.switch_tab"
	TypeBrowserNewTab         = "browser.new_tab"
	TypeBrowserCloseTab       = "browser.close_tab"
	TypeBrowserGoBack         = "browser.go_back"
	TypeBrowserInspectScreen  = "browser.inspect_screen"
	TypeBrowserResult         = "browser.result"
	TypeToolConfirmRequest    = "tool.confirm_request"
	TypeToolConfirmResponse   = "tool.confirm_response"
	TypeLLMStatus             = "llm.status"
	TypeRequestCancel         = "request.cancel"
	TypeError                 = "error"
	TypePing                  = "ping"
	TypePong                  = "pong"
)

// Envelope is the versioned JSON event wrapper used on the WebSocket.
type Envelope struct {
	Version   int             `json:"version"`
	Type      string          `json:"type"`
	RequestID string          `json:"request_id,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// NewEnvelope builds a typed Envelope by marshaling payload to JSON.
func NewEnvelope(msgType, requestID, sessionID string, payload any) (Envelope, error) {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return Envelope{}, fmt.Errorf("marshal %s payload: %w", msgType, err)
		}
		raw = b
	}
	return Envelope{
		Version:   ProtocolVersion,
		Type:      msgType,
		RequestID: requestID,
		SessionID: sessionID,
		Payload:   raw,
	}, nil
}

// DecodePayload unmarshals an envelope payload into T.
func DecodePayload[T any](raw json.RawMessage) (T, error) {
	var out T
	if len(raw) == 0 {
		return out, errors.New("missing payload")
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("invalid payload: %w", err)
	}
	return out, nil
}

// ValidateEnvelope checks version and required fields on inbound envelopes.
func ValidateEnvelope(env Envelope) error {
	if env.Version != ProtocolVersion {
		return fmt.Errorf("unsupported protocol version: %d", env.Version)
	}
	if env.Type == "" {
		return errors.New("missing event type")
	}
	return nil
}

type AuthHelloPayload struct {
	Token string `json:"token"`
}

type AuthOKPayload struct {
	SessionID string `json:"session_id"`
}

type UserCommandPayload struct {
	Text      string `json:"text"`
	InputMode string `json:"input_mode,omitempty"`
}

type LatencyMetrics struct {
	IntentMs   int64 `json:"intent_ms"`
	SnapshotMs int64 `json:"snapshot_ms,omitempty"`
	LLMTTFTMs  int64 `json:"llm_ttft_ms,omitempty"`
	ToolMs     int64 `json:"tool_ms,omitempty"`
	E2EMs      int64 `json:"e2e_ms"`
}

type AssistantStatusPayload struct {
	State   string          `json:"state"`
	Message string          `json:"message,omitempty"`
	Metrics *LatencyMetrics `json:"metrics,omitempty"`
}

type AssistantMessagePayload struct {
	Text    string `json:"text"`
	Final   bool   `json:"final"`
	Replace bool   `json:"replace,omitempty"`
}

type BrowserNavigatePayload struct {
	URL    string `json:"url"`
	NewTab bool   `json:"new_tab,omitempty"`
}

type BrowserSearchPayload struct {
	Query string `json:"query"`
}

type BrowserClickPayload struct {
	ElementRef string `json:"element_ref"`
}

type BrowserTextTargetPayload struct {
	Text string `json:"text"`
}

type BrowserGetPageContentPayload struct {
	Offset int `json:"offset,omitempty"`
	TabID  int `json:"tab_id,omitempty"`
}

type BrowserInspectScreenPayload struct {
	Annotate bool `json:"annotate,omitempty"`
}

type BrowserTypePayload struct {
	ElementRef string `json:"element_ref,omitempty"`
	Target     string `json:"target,omitempty"`
	Text       string `json:"text"`
	PressEnter bool   `json:"press_enter,omitempty"`
}

type BrowserPressKeyPayload struct {
	Key string `json:"key"`
}

type BrowserScrollPayload struct {
	Direction string `json:"direction"`
}

type BrowserSwitchTabPayload struct {
	TabID int `json:"tab_id"`
}

type BrowserCloseTabPayload struct {
	TabID int `json:"tab_id,omitempty"`
}

type PageElement struct {
	Ref    string `json:"ref"`
	Tag    string `json:"tag"`
	Type   string `json:"type,omitempty"`
	Region string `json:"region,omitempty"`
	Label  string `json:"label"`
	Hints  string `json:"hints,omitempty"`
	Href   string `json:"href,omitempty"`
	Value  string `json:"value,omitempty"`
}

type PageCard struct {
	Index int    `json:"index"`
	Ref   string `json:"ref"`
	Title string `json:"title"`
	Meta  string `json:"meta,omitempty"`
	Href  string `json:"href,omitempty"`
}

type TabInfo struct {
	TabID  int    `json:"tab_id"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

type BrowserResultPayload struct {
	Success      bool          `json:"success"`
	URL          string        `json:"url,omitempty"`
	Title        string        `json:"title,omitempty"`
	TabID        int           `json:"tab_id,omitempty"`
	Content      string        `json:"content,omitempty"`
	SelectedText string        `json:"selected_text,omitempty"`
	Headings     []string      `json:"headings,omitempty"`
	Cards        []PageCard    `json:"cards,omitempty"`
	Elements     []PageElement `json:"elements,omitempty"`
	Tabs         []TabInfo     `json:"tabs,omitempty"`
	TotalLength  int           `json:"total_length,omitempty"`
	Offset       int           `json:"offset,omitempty"`
	HasMore      bool          `json:"has_more,omitempty"`
	ImageBase64  string        `json:"image_base64,omitempty"`
	ExpectedURL  string        `json:"expected_url,omitempty"`
	Message      string        `json:"message,omitempty"`
	Error        string        `json:"error,omitempty"`
}

type ToolConfirmRequestPayload struct {
	ConfirmationID string         `json:"confirmation_id"`
	ToolName       string         `json:"tool_name"`
	Summary        string         `json:"summary"`
	Arguments      map[string]any `json:"arguments,omitempty"`
}

type ToolConfirmResponsePayload struct {
	ConfirmationID string `json:"confirmation_id"`
	Approved       bool   `json:"approved"`
}

type RequestCancelPayload struct {
	TargetRequestID string `json:"target_request_id"`
}

type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
