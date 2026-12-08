<p align="center">
  <img src="assets/logo-badge.png" alt="Maestro Logo" width="110" />
</p>

<h1 align="center">Maestro — Browser Copilot</h1>

<p align="center">
  A local-first AI browser assistant that lets you control Chrome, inspect and navigate webpages, and chat using a local LLM—backed by a Go orchestration service and a Chrome Manifest V3 extension.
</p>

---

## Overview

**Maestro (Browser Copilot)** connects a React + TypeScript Chrome Side Panel extension to a local Go backend over an authenticated WebSocket. Simple commands run on a deterministic fast path, while natural-language requests and multi-step page interactions run through a local Ollama model with validated, typed browser tools.

### Implemented Capabilities (Milestones 1–3)

- **Browser Control:** Open URLs, switch or list tabs, navigate history (`go back`), scroll, and run web searches in new tabs.
- **Webpage Intelligence:** Extract readable page text and user-selected text (`get_page_content`), summarize pages, explain highlighted sections, and answer context-aware questions about the active tab.
- **Page-Aware DOM Interaction:** Index visible interactive elements grouped by semantic region (`[overlay]`, `[header]`, `[main]`, `[sidebar]`), click by reference (`click`) or visible label (`click_text`), scroll to text (`scroll_to_text`), and type into SPA inputs (`type`).
- **Local AI Orchestration:** Streaming token responses from Ollama (`/api/chat`), native tool calling, bounded SQLite conversation history (`modernc.org/sqlite`), in-flight cancellation, and user confirmation prompts (`tool.confirm_request` / `tool.confirm_response`).
- **Security & Privacy:** Loopback-only binding (`127.0.0.1`), `chrome-extension://` origin validation, constant-time auth token handshake, `http`/`https`-only URL validation, and explicit untrusted-data framing around webpage content.

### Roadmap (Upcoming)

- **Milestone 4 — Voice:** Push-to-talk, Silero VAD (ONNX), local STT (`whisper.cpp`), local TTS (`Piper`), and continuous conversation with barge-in cancellation.
- **Milestone 5 — Performance & Reliability:** Latency instrumentation (`stt_latency`, `llm_ttft`, `tool_latency`, `e2e_latency`), model benchmarking, and timeout/retry tuning.

---

## Architecture

```text
+-----------------------------------+
|      Chrome Extension (MV3)       |
|  - React + Vite Side Panel UI     |
|  - Background Service Worker      |
|  - On-demand Content Script       |
+-----------------+-----------------+
                  |
       Authenticated WebSocket
         (ws://127.0.0.1:8787/ws)
                  |
+-----------------v-----------------+
|            Go Backend             |
|  - Chi HTTP/WS Transport          |
|  - Deterministic Command Router   |
|  - Agent Orchestrator & Gate      |
|  - Typed Tool Registry            |
|  - Browser Bridge & SQLite Store  |
+-----------------+-----------------+
                  |
            HTTP Streaming
                  |
+-----------------v-----------------+
|       Local LLM (Ollama)          |
|  - Default: qwen2.5:3b            |
|  - Recommended (6GB+ VRAM): 7B    |
+-----------------------------------+
```

---

## Repository Layout

```text
.
├── assets/
│   ├── logo.png                    # Transparent brand mark
│   └── logo-badge.png              # Rounded dark badge logo
├── backend/
│   ├── cmd/server/main.go          # Server entrypoint & wiring
│   └── internal/
│       ├── agent/                  # LLM tool-calling loop & confirmation gate
│       ├── browser/                # Request/result correlation bridge
│       ├── conversation/           # Bounded history & stale-dump pruning
│       ├── llm/                    # Streaming Ollama client & health checks
│       ├── router/                 # Fast-path deterministic command routing
│       ├── session/                # Per-session request lifecycle & cancel
│       ├── speech/                 # Placeholder for Milestone 4 (STT/VAD/TTS)
│       ├── storage/                # SQLite persistence (modernc.org/sqlite)
│       ├── tools/                  # Tool schemas, risk levels & validators
│       └── transport/              # Chi router, WebSocket server & auth
├── extension/
│   ├── manifest.json               # Chrome Manifest V3 manifest
│   ├── public/
│   │   ├── logo.png                # Side panel header mark
│   │   └── icons/                  # Toolbar & Chrome extension icons
│   └── src/
│       ├── audio/                  # Placeholder for Milestone 4
│       ├── background/             # Service worker & WebSocket client
│       ├── content/                # Readable extraction & DOM element indexing
│       ├── messaging/              # Typed protocol & port definitions
│       ├── sidepanel/              # React chat, streaming & confirmation UI
│       └── tools/                  # Browser-side Chrome API tool executors
└── browser-copilot-project.md      # Full architecture & roadmap specification
```

---

## Quick Start

### Prerequisites

- **Go** 1.24+
- **Node.js** 20+ and **npm**
- **Google Chrome** (Manifest V3)
- **Ollama** running locally

### 1. Pull a Local Model

```powershell
winget install Ollama.Ollama
ollama pull qwen2.5:7b   # Recommended on 6 GB+ VRAM (or qwen2.5:3b for lighter setups)
```

### 2. Start the Go Backend

```powershell
cd backend
$env:COPILOT_OLLAMA_MODEL="qwen2.5:7b"   # Optional; defaults to qwen2.5:3b
go run ./cmd/server
```

On first start, the backend generates a 32-byte hex token in `backend/.copilot-token` (mode `0600`), initializes `backend/copilot.db`, warms up the Ollama model, and listens on `http://127.0.0.1:8787`.

### 3. Build & Load the Chrome Extension

```powershell
cd extension
npm install
npm run build
```

1. Open `chrome://extensions` in Chrome and enable **Developer mode**.
2. Click **Load unpacked** and select `extension/dist`.
3. Click the **Browser Copilot** toolbar icon to open the Side Panel.
4. Open **Settings**, paste the token from `backend/.copilot-token`, and click **Save & Connect**.

---

## Configuration

| Variable | Default | Description |
| :--- | :--- | :--- |
| `COPILOT_ADDR` | `127.0.0.1:8787` | Loopback bind address (non-loopback hosts are rejected) |
| `COPILOT_AUTH_TOKEN` | *(auto-generated)* | Explicit auth token (overrides `COPILOT_TOKEN_FILE`) |
| `COPILOT_TOKEN_FILE` | `.copilot-token` | Path to locally persisted auth token |
| `COPILOT_EXTENSION_ID` | *(unset)* | Optional Chrome extension ID to pin WebSocket `Origin` checks |
| `COPILOT_DB_PATH` | `copilot.db` | SQLite database path |
| `COPILOT_OLLAMA_URL` | `http://127.0.0.1:11434` | Local Ollama API base URL |
| `COPILOT_OLLAMA_MODEL` | `qwen2.5:3b` | Ollama model used for chat and tool calling |

---

## Browser Tools

The LLM never generates or executes arbitrary JavaScript—every browser action maps to a validated schema in `backend/internal/tools`:

| Tool | Purpose |
| :--- | :--- |
| `navigate(url, new_tab?)` | Navigate to a validated `http`/`https` URL |
| `search(query)` | Open a Google search in a new tab |
| `get_current_tab()` | Read active tab URL, title, and tab ID |
| `get_page_content(offset?, tab_id?)` | Extract readable text (chunked), headings, result cards, selection, and elements from the active tab or another `tab_id` |
| `click(element_ref)` | Click an indexed element (e.g., `e4`) |
| `click_text(text)` | Find and click a visible link, button, or menu item by label |
| `type(element_ref, text, press_enter?)` | Type into a `[typeable]` input/textarea |
| `scroll(direction)` | Scroll `up`, `down`, `top`, or `bottom` |
| `scroll_to_text(text)` | Scroll matching text into the viewport |
| `list_tabs()` / `switch_tab(tab_id)` | Inspect and switch between open tabs |
| `new_tab()` / `go_back()` | Open a blank new tab or navigate back in history |
| `save_site_hint(domain, hint)` | Save reusable domain navigation tips in SQLite |

---

## Testing

Run backend unit tests and live Ollama eval suite:

```powershell
cd backend
go test -v ./...
go run ./cmd/eval -model qwen2.5:7b
```

Run extension unit tests and typecheck/build:

```powershell
cd extension
npm test
npm run build
```
