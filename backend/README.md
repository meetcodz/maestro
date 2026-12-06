# Browser Copilot — Go Backend

Local-first Go service backing the Browser Copilot Chrome extension.

## Run (Milestones 1 & 2)

1. Install and start Ollama, then pull a small quantized Qwen model:
   ```powershell
   winget install Ollama.Ollama
   ollama pull qwen2.5:3b
   ```
2. Start the Go backend:
   ```powershell
   cd backend
   go run ./cmd/server
   ```

On first start, the server creates `.copilot-token` (mode `0600`) in `backend/` unless `COPILOT_AUTH_TOKEN` is set, initializes `copilot.db` (SQLite), checks local Ollama readiness, and binds strictly to loopback (`127.0.0.1:8787` by default).

### Environment variables

- `COPILOT_ADDR`: Loopback bind address (default `127.0.0.1:8787`). Non-loopback hosts are rejected.
- `COPILOT_AUTH_TOKEN`: Optional explicit token. If unset, a random token is persisted to `COPILOT_TOKEN_FILE`.
- `COPILOT_TOKEN_FILE`: Path to the local token file (default `.copilot-token`).
- `COPILOT_EXTENSION_ID`: Optional Chrome extension ID to pin WebSocket `Origin` checks. When unset, any `chrome-extension://*` origin is permitted.
- `COPILOT_DB_PATH`: Path to the SQLite database file (default `copilot.db`).
- `COPILOT_OLLAMA_URL`: Local Ollama base URL (default `http://127.0.0.1:11434`).
- `COPILOT_OLLAMA_MODEL`: Ollama model name for tool calling and chat (default `qwen2.5:3b`).

## Test

```powershell
cd backend
go test -v ./...
```
