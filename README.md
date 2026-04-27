# Klaus Performance Indicators

A web dashboard for monitoring Claude Code usage, costs, and rate limits in real-time.

## Features

- **Live token tracking** — input, output, cache write, cache read for today and current session
- **Cost breakdown by model** — see spending per model (Opus, Sonnet, Haiku)
- **Usage limits** — polls claude.ai for 5h/7d rate limits and overage budget, with colored progress bars
- **Prompt cache TTL** — shows whether the API cache is still alive with a countdown timer
- **Work package chart** — sparkline bar chart showing cost per prompt across all today's sessions
- **Detail drill-down** — select any bar to see the prompt text, per-request token breakdown, cache efficiency, and timing

## Requirements

- Go 1.26+
- macOS (for Brave cookie reading via Keychain)
- Brave browser with an active claude.ai session

## Install

```sh
go install github.com/reinschjan/klaus-performance-indicators/cmd/klaus@latest
```

Or build from source:

```sh
go build -o klaus ./cmd/klaus
./klaus
```

## Configuration

Create `~/.claude/klaus-config.json`:

```json
{
  "org_uuid": "your-claude-ai-org-uuid"
}
```

The `org_uuid` can be found in your claude.ai URL or network requests.

Cookies are read automatically from Brave's cookie database. You'll get a one-time Keychain prompt to allow access to "Brave Safe Storage". If Brave isn't available, you can provide cookies manually:

```json
{
  "org_uuid": "your-org-uuid",
  "cookie": "sessionKey=sk-ant-...; cf_clearance=..."
}
```

### Optional: open on a specific monitor

```json
{
  "org_uuid": "...",
  "web_monitor_index": 1
}
```

Setting `web_monitor_index` causes Klaus to open the dashboard in an app-mode browser window fullscreened on that display (0 = primary, 1 = first secondary, etc.).

## Usage

```sh
./klaus
```

Klaus opens the dashboard in your browser automatically. Press `Ctrl+C` to quit.

## Architecture

```
cmd/klaus/          — entrypoint, wires collector + limits client + web server
internal/web/       — HTTP server with SSE live updates + embedded dashboard HTML
internal/limits/    — claude.ai usage API client and config
internal/browser/   — Brave cookie decryption (macOS Keychain + AES-CBC)
internal/display/   — macOS display bounds for multi-monitor positioning
pkg/stats/          — JSONL parser, token collector, file watcher, pricing
```

## How it works

Klaus reads Claude Code's JSONL session logs from `~/.claude/projects/` and computes token usage and costs. It watches for file changes via fsnotify to update in real-time. Usage limits are fetched from claude.ai's internal API (with a 30-second cache) using cookies read directly from Brave's SQLite database.

## Debug

Logs are written to `~/.claude/klaus-debug.log` for troubleshooting the usage limits API.
