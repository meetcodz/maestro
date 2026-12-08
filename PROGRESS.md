# Maestro (Browser Copilot) — Project Progress & Status

_Last updated: 2026-12-08_  
_Repository: https://github.com/meetcodz/maestro_

---

## 1. Milestone Status

| Milestone | Status | Notes |
| :--- | :--- | :--- |
| **Milestone 1 — Browser Control** | Complete | Go Chi + WebSocket backend on `127.0.0.1:8787`, MV3 extension, auth token handshake, origin checks, deterministic routing, request/result correlation. |
| **Milestone 2 — Local AI Orchestration** | Complete | Streaming Ollama client (`qwen2.5:3b` / `qwen2.5:7b`), SQLite conversation history (`modernc.org/sqlite`), typed tool schemas, argument validation, cancellation, and `tool.confirm_request` confirmation flow. |
| **Milestone 3 — Webpage Intelligence & DOM Actions** | Complete | On-demand content script (`get_page_content` with chunked `offset` reading & cross-tab `tab_id` support, `headings`, semantic `cards` across Google/YouTube/GitHub/Reddit/Maps, region-grouped `elements`), `click`, `click_text`, `type`, `scroll`, `scroll_to_text`, `list_tabs`, `switch_tab`, `new_tab`, `go_back`, and untrusted-data framing. |
| **Milestone 4 — Voice** | Pending (On Hold) | Placeholder stubs exist at `backend/internal/speech` and `extension/src/audio`; Push-to-Talk (`whisper.cpp`, Piper TTS) and Continuous Mode (Silero VAD, barge-in) not started yet. |
| **Milestone 5 — Performance & Reliability** | In Progress | Startup Ollama warmup, `keep_alive: "15m"`, `num_ctx: 8192`, stale tool-dump pruning, `StreamMetrics` (`ttft_ms`, `prompt_eval_count`, `eval_count`) + `LatencyMetrics` (`intent_ms`, `snapshot_ms`, `llm_ttft_ms`, `tool_ms`, `e2e_ms`) reported on `assistant.status`, and 8-scenario `cmd/eval` benchmark CLI. |

---

## 2. Implemented Components

### Backend (`backend/`)
- **Server (`cmd/server/main.go`):** Loopback HTTP/WS server (`127.0.0.1:8787`), `.copilot-token` management, SQLite initialization (`copilot.db`), background Ollama warmup, and `COPILOT_OLLAMA_VISION_MODEL` (default `qwen2.5vl:3b`) wiring.
- **Transport (`internal/transport/`):** Versioned JSON envelopes (`v1`), 2 MiB payload limit (supporting JPEG screenshots), `chrome-extension://` origin check, constant-time token auth, immediate preemption of prior in-flight commands on new `user.command`, `GET /health` with LLM status, and `LatencyMetrics` on `assistant.status`.
- **Orchestrator & Tools (`internal/agent/`, `internal/tools/`, `internal/router/`, `internal/browser/`, `internal/session/`):**
  - Fast-path routing for direct URLs (`open github.com`), `google <query>`, `go back`, `new tab`, and `help`.
  - Registered tools: `navigate`, `search`, `get_current_tab`, `get_page_content(offset?, tab_id?)`, `inspect_screen(question?, annotate?)`, `click`, `click_text`, `find_elements`, `type(element_ref?, target?, text, press_enter?)`, `press_key`, `scroll`, `scroll_to_text`, `list_tabs`, `switch_tab`, `new_tab`, `close_tab`, `go_back`, `save_site_hint`.
  - Vision pipeline (`inspect_screen`): captures active tab JPEG (`chrome.tabs.captureVisibleTab`) with optional Set-of-Mark (`[e#]`) badges, sends base64 image via Ollama `Images` field to `visionClient`, and wraps output with untrusted-data framing.
  - Verification & guards (`qwen2.5:7b` default): buffers/validates LLM text per step before streaming to the UI, keeps rejected retries out of persistent `copilot.db` history, and blocks internal ref leaks, unexecuted action claims, and unverified navigation URL claims (`looksLikeUnverifiedNavClaim`).
- **Memory & Eval (`internal/storage/`, `internal/conversation/`, `internal/eval/`, `cmd/eval/`):**
  - SQLite `messages` and `site_hints` tables (seeded with `github.com`, `mail.google.com`, `www.youtube.com`, `www.google.com` navigation & workflow skills; up to 800-char hints).
  - Historical tool-result compaction in `conversation.Manager.BuildMessages`.
  - 8-scenario golden eval suite (`github_profile_from_pr`, `youtube_play_first_video`, `maps_gardens_search`, `github_go_to_homepage`, `general_question_no_tools`, `chunked_page_reading`, `cross_tab_compare`, `multi_turn_follow_up`).

### Extension (`extension/`)
- **MV3 Setup & Branding:** `manifest.json` (`Maestro`, permissions: `sidePanel`, `tabs`, `storage`, `scripting`; host permissions: `http://*/*`, `https://*/*`), icons in `public/icons/`, and `logo.png`.
- **UI (`src/sidepanel/`):** Welcome/About view (`maestro_onboarded`), workspace chat with streaming & bubble replacement, inline confirmation cards, settings drawer, and live LLM status + timing indicator.
- **Content & Tools (`src/content/`, `src/tools/`, `src/background/`):** MV3 service-worker message wakeup, cross-tab reading, `screen.ts` (JPEG capture with `show_marks`/`clear_marks` `[e#]` overlay), `highlightElement` outlines, priority-budgeted `MAX_ELEMENTS = 75` (`[overlay]`/`[header <=18]`/`[main]`/`[sidebar]`/`[footer]`), whole-DOM `find_elements`, semantic-target `type`, `press_key`, `close_tab`, expected-URL SPA/Turbo settle polling, YouTube `/watch` sidebar filtering, `contenteditable` line-break preservation, and result card extraction (Google, YouTube, GitHub PRs/repos, Reddit, Maps).

---

## 3. Benchmark & Verification Snapshot (2026-12-08)

- **Go unit tests (`cd backend; go test ./...`):** Passed (`agent`, `eval`, `llm`, `router`, `storage`, `tools`, `transport`).
- **Extension (`cd extension; npm test && npm run build`):** `vitest run` passed (2/2 tests); `tsc --noEmit && vite build` succeeded cleanly.
- **Live eval comparison (`go run ./cmd/eval`) on RTX 4050 Laptop (6 GB VRAM):**

| Model | Score | Warm TTFT Range | Notes |
| :--- | :--- | :--- | :--- |
| **`qwen2.5:7b`** *(Recommended)* | **8/8 passed** | `249 ms – 3000 ms` | Passed all single-step, chunked offset, cross-tab compare, and multi-turn cases. |
| **`qwen2.5:3b`** | **6/8 passed** | `352 ms – 703 ms` | Fast responses; failed `maps_gardens_search` (used Google Search instead of Maps input) and `cross_tab_compare` (re-read active tab `101` instead of `202`). |

---

## 4. Planned Next Improvements

1. **Model Benchmarking:**
   - Pull and benchmark `qwen3:4b` / `qwen3:8b` via `cmd/eval` against `qwen2.5:7b` for accuracy vs. TTFT on 6 GB VRAM.
2. **UI Redesign (Deferred from Demo):**
   - Implement the Option 1 Side Panel redesign (minimal hero + 2×2 action tiles, icon header, unified auto-growing textarea composer, Markdown rendering) when ready.
3. **Vision Model Setup:**
   - Pull `qwen2.5vl:3b` (`ollama pull qwen2.5vl:3b`) locally to enable live `inspect_screen` multimodal analysis.
4. **Milestone 4 — Voice:**
   - Push-to-talk audio capture in `extension/src/audio/`, `whisper.cpp` STT, Piper TTS, and Silero VAD continuous mode with barge-in cancellation.
5. **Chrome Web Store Packaging:**
   - Add `PRIVACY.md`, cross-compiled Go server release builds, and `maestro-extension.zip` packaging.
