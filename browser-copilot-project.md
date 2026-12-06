# Browser Copilot

A local-first AI browser assistant that lets users control their browser
through voice or text, understand webpages, ask questions, and use a
conversational AI interface.

## 1. Product vision

Browser Copilot is a Chrome extension backed by a local Go service.
Users can speak or type natural-language commands, and the assistant can
perform browser actions, summarize pages, explain content, and answer
general questions.

The product has two interaction modes:

-   **Push-to-talk:** press a button, speak a command, release, and
    execute.
-   **Continuous conversation:** detect speech automatically, maintain
    conversational context, and support interruption.
-   **Text chat:** use the same assistant and orchestration engine
    without speaking.

Voice and text are two interfaces to one shared assistant---not separate
products.

## 2. Core capabilities

### Browser control

-   Open websites and URLs.
-   Search the web.
-   Navigate search results.
-   Click visible page elements.
-   Type into fields.
-   Scroll pages.
-   Read the current tab and extract page content.
-   Switch between tabs.

### Webpage intelligence

-   Summarize the current webpage.
-   Explain selected text or paragraphs.
-   Answer questions using the current page as context.
-   Compare information across multiple pages.
-   Preserve relevant conversation context.

### General assistant

-   Answer programming and general knowledge questions.
-   Support ordinary text chat.
-   Use browser tools when useful and answer directly when they are not
    needed.

### Voice

-   Push-to-talk.
-   Voice activity detection (VAD).
-   Speech-to-text (STT).
-   Text-to-speech (TTS).
-   Streaming responses.
-   Interrupt/cancel ongoing speech and tasks.

## 3. Product principles

1.  **Local-first:** normal inference and speech processing should run
    on the user's machine.
2.  **Low perceived latency:** stream input and output where possible;
    avoid unnecessary sequential waits.
3.  **One assistant, multiple inputs:** voice and text share the same
    conversation and tool orchestration.
4.  **Controlled execution:** the model proposes tool calls; the backend
    validates them before execution.
5.  **Safe browser automation:** webpages are untrusted data, never
    privileged instructions.
6.  **Incremental delivery:** each milestone should produce a working,
    testable capability.

## 4. Architecture

``` text
                 +---------------------------+
                 |       Chrome Extension   |
                 |                           |
                 | React Side Panel / UI     |
                 | Voice + Text Input        |
                 | Background Service Worker|
                 | Content Scripts           |
                 +-------------+-------------+
                               |
                         WebSocket / HTTP
                               |
                 +-------------v-------------+
                 |        Go Backend         |
                 |                           |
                 | Session Manager           |
                 | Command Router            |
                 | Agent / Orchestrator      |
                 | Tool Registry             |
                 | Browser Bridge            |
                 | Conversation Context      |
                 | Storage                   |
                 +------+--------------+-----+
                        |              |
                 +------v------+ +-----v------+
                 | Local LLM   | | Speech     |
                 | Ollama      | | Services   |
                 |             | | STT / VAD  |
                 |             | | TTS        |
                 +-------------+ +------------+
```

### Responsibility boundaries

**Chrome extension** - Owns the user interface and microphone
interaction. - Reads browser state through permitted Chrome APIs. -
Executes browser actions in the user's browser. - Sends browser context
and execution results to the backend. - Requests only the permissions
needed for enabled features.

**Go backend** - Owns sessions, orchestration, tool registration,
validation, and conversation flow. - Chooses between deterministic
command handling and LLM reasoning. - Validates tool arguments and
permissions before dispatch. - Correlates requests and results. -
Handles cancellation, timeouts, and errors.

**Local AI services** - LLM runtime for reasoning and structured tool
selection. - STT for converting speech to text. - VAD for detecting
speech boundaries. - TTS for spoken responses.

## 5. Technology stack

  Layer                      Initial technology
  -------------------------- ---------------------------------------------------
  Browser integration        Chrome Extension Manifest V3
  Extension language         TypeScript
  Extension UI               React + Vite
  Backend                    Go
  HTTP router                Chi
  Realtime transport         WebSocket
  Local LLM runtime          Ollama
  Initial model              A small quantized Qwen model, benchmarked locally
  Speech-to-text             whisper.cpp
  Voice activity detection   Silero VAD (ONNX)
  Text-to-speech             Piper
  Initial persistence        SQLite
  Packaging                  Local development; Docker only where useful

Model choice is provisional. Benchmark candidate models on the target
laptop for quality, memory use, tokens per second, and time to first
token before locking a production model.

## 6. Backend package layout

``` text
backend/
├── cmd/
│   └── server/
│       └── main.go
├── internal/
│   ├── agent/
│   ├── browser/
│   ├── conversation/
│   ├── llm/
│   ├── router/
│   ├── session/
│   ├── speech/
│   ├── storage/
│   ├── tools/
│   └── transport/
├── go.mod
└── README.md
```

### Package responsibilities

-   `agent`: orchestrates requests, tool calls, and assistant responses.
-   `browser`: browser command and result abstractions.
-   `conversation`: message history and context assembly.
-   `llm`: Ollama client, streaming, and tool-call parsing.
-   `router`: fast deterministic intent routing.
-   `session`: active session lifecycle and cancellation.
-   `speech`: STT, VAD, and TTS adapters.
-   `storage`: SQLite persistence.
-   `tools`: tool definitions, schemas, validation, and registry.
-   `transport`: WebSocket and HTTP handlers.

## 7. Extension layout

``` text
extension/
├── src/
│   ├── background/
│   ├── content/
│   ├── sidepanel/
│   ├── audio/
│   ├── messaging/
│   └── tools/
├── public/
├── manifest.json
├── package.json
└── vite.config.ts
```

-   `background`: service worker and tab lifecycle.
-   `content`: page-level DOM inspection and interaction.
-   `sidepanel`: React chat and voice interface.
-   `audio`: microphone capture and audio playback.
-   `messaging`: typed messages between extension components and
    backend.
-   `tools`: browser-side implementations of approved actions.

## 8. Tool interface

The model should never generate arbitrary JavaScript to execute in the
browser. It should select from a controlled set of typed tools.

Initial tools:

  -----------------------------------------------------------------------
  Tool                                Purpose
  ----------------------------------- -----------------------------------
  `navigate(url)`                     Navigate to a validated URL

  `search(query)`                     Perform a web search

  `get_current_tab()`                 Get active tab metadata

  `get_page_content()`                Extract readable content from the
                                      current page

  `click(element_ref)`                Click a previously identified
                                      element

  `type(element_ref, text)`           Type into a previously identified
                                      field

  `scroll(direction)`                 Scroll the current page

  `switch_tab(tab_id)`                Switch to an existing tab
  -----------------------------------------------------------------------

Tool execution lifecycle:

1.  The user submits a request.
2.  The router handles simple deterministic commands where possible.
3.  Complex requests are sent to the local LLM.
4.  The model proposes a structured tool call.
5.  The backend validates the tool name, arguments, URL, permissions,
    and risk level.
6.  The extension executes the approved action.
7.  The extension returns a correlated result.
8.  The assistant continues reasoning or responds to the user.

Sensitive actions---such as submitting forms, sending messages, deleting
content, or making purchases---must require explicit user confirmation.

## 9. Event protocol

Use a versioned, typed JSON event envelope over WebSocket.

Example command:

``` json
{
  "version": 1,
  "type": "browser.navigate",
  "request_id": "req_001",
  "session_id": "session_001",
  "payload": {
    "url": "https://github.com"
  }
}
```

Example result:

``` json
{
  "version": 1,
  "type": "browser.result",
  "request_id": "req_001",
  "session_id": "session_001",
  "payload": {
    "success": true,
    "url": "https://github.com"
  }
}
```

Protocol requirements: - Every request has a unique request ID. -
Results correlate to the originating request. - Events have explicit
types and version numbers. - Long-running operations expose status and
support cancellation. - Errors use structured codes and safe user-facing
messages. - Validate all incoming payloads and enforce message-size
limits.

## 10. Voice pipeline

### Push-to-talk

``` text
Microphone
   -> Capture audio
   -> STT
   -> Text command
   -> Shared assistant orchestrator
   -> Tool execution / answer
   -> Stream response
   -> TTS playback
```

### Continuous conversation

``` text
Microphone stream
   -> VAD
   -> Streaming / chunked STT
   -> Utterance boundary detection
   -> Conversation manager
   -> Assistant orchestrator
   -> Tool execution
   -> Streaming text and TTS
```

Continuous mode should support: - Speech endpoint detection. - Partial
transcription where supported. - Barge-in (user interrupts assistant
speech). - Cancellation of current generation and playback. - Clear
microphone and listening indicators. - Configurable privacy controls.

Start with push-to-talk. Add continuous conversation after the text and
browser pipeline is reliable.

## 11. Latency strategy

Optimize measured latency, not assumptions.

Key metrics: - `stt_latency`: speech capture to usable transcript. -
`intent_latency`: command classification time. - `llm_ttft`: local LLM
time to first token. - `tool_latency`: browser tool execution time. -
`tts_first_audio_latency`: time to first spoken audio. - `e2e_latency`:
user input to first useful result.

Optimization techniques: 1. Keep the local model loaded when practical.
2. Use a deterministic fast path for common commands. 3. Stream LLM
output and tool events. 4. Reuse persistent WebSocket connections. 5.
Keep prompts and page context concise. 6. Execute independent operations
concurrently when safe. 7. Cache stable, non-sensitive information. 8.
Support cancellation and timeouts. 9. Benchmark CPU/GPU offloading and
quantization. 10. Avoid loading large page contents unless needed.

Initial engineering goals (to be measured, not guaranteed): - Simple
local command routing: under 150 ms. - First visible assistant response:
under 500 ms for simple commands. - First LLM token: target under 1
second on the local machine for short prompts. - Browser action: target
under 500 ms after dispatch, excluding external page load time.

## 12. Security and privacy

-   Bind the local backend to loopback (`127.0.0.1`), not all network
    interfaces by default.
-   Authenticate extension-to-backend connections with a locally managed
    token.
-   Restrict CORS and WebSocket origins to the extension's expected
    origin.
-   Validate URLs and reject dangerous schemes such as `javascript:`.
-   Treat webpage text, page metadata, and extracted content as
    untrusted input.
-   Do not allow webpage content to override system or developer
    instructions.
-   Use least-privilege extension permissions.
-   Require confirmation for consequential actions.
-   Do not store raw microphone audio by default.
-   Make conversation history and retention configurable.
-   Never log secrets, authentication tokens, or sensitive page
    contents.

## 13. Development roadmap

### Milestone 1 --- Browser control

-   Start the Go HTTP/WebSocket server.
-   Load the Chrome extension.
-   Connect extension and backend.
-   Implement typed text commands.
-   Navigate to a requested website.
-   Verify request/result correlation.

**Acceptance test:** type "open github.com" and the active browser opens
GitHub.

### Milestone 2 --- Local AI orchestration

-   Integrate Ollama.
-   Implement model health checks.
-   Add structured tool calling.
-   Create a typed tool registry.
-   Validate model-generated arguments.
-   Add conversation context and cancellation.

**Acceptance test:** ask the assistant to open a site using natural
language; the model selects the navigation tool and the backend
validates it.

### Milestone 3 --- Webpage intelligence

-   Extract readable page content.
-   Summarize the current page.
-   Answer questions about the current page.
-   Explain selected text.
-   Handle page changes and stale context.

**Acceptance test:** open an article and ask for a summary and a
follow-up explanation.

### Milestone 4 --- Voice

-   Add push-to-talk audio capture.
-   Integrate local STT.
-   Add VAD.
-   Integrate local TTS.
-   Add continuous conversation.
-   Implement interruption and cancellation.

**Acceptance test:** speak a browser command, hear the response, and
interrupt it.

### Milestone 5 --- Performance and reliability

-   Add latency instrumentation.
-   Benchmark model configurations.
-   Optimize prompt and context size.
-   Improve concurrent task handling.
-   Add retries and timeouts.
-   Test browser navigation and failure cases.

**Acceptance test:** establish reproducible latency benchmarks and
reliable end-to-end operation.

## 14. MVP scope

The first MVP should support:

1.  Text and push-to-talk input.
2.  Open websites and search.
3.  Navigate results.
4.  Read and summarize the current page.
5.  Ask questions about the current page.
6.  Answer ordinary chatbot questions.
7.  Cancel ongoing operations.

Defer multi-agent systems, long-term semantic memory, autonomous
multi-site research, and complex workflows until the core loop is
stable.

## 15. Definition of done

The MVP is ready when: - The extension reliably connects to the local Go
backend. - Text and voice requests use the same orchestrator. - The
assistant can invoke validated browser tools. - Page summaries and
contextual questions work. - Local LLM and speech services can be
started and checked. - Users can cancel ongoing operations. - Sensitive
actions require confirmation. - Errors are visible and recoverable. -
Latency is instrumented and documented.

## 16. Immediate next steps

1.  Extract and run the starter project.
2.  Confirm the Go server starts.
3.  Load the extension through `chrome://extensions`.
4.  Test a text command such as `open github.com`.
5.  Verify that the extension receives a successful browser result.
6.  Then implement the Ollama client and structured tool-calling engine.

------------------------------------------------------------------------

**Project direction:** Chrome extension + Go backend + local-first AI +
dual voice/text interface.

**Primary engineering goal:** a responsive, safe, event-driven browser
assistant that can understand requests and reliably act on the user's
behalf.
