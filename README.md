# Klaus Performance Indicators

A terminal dashboard for monitoring Claude Code usage, costs, and rate limits in real-time.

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

## Usage

```sh
klaus
```

### Keybindings

| Key | Action |
|-----|--------|
| `q` / `Ctrl+C` | Quit |
| `r` | Refresh |
| `s` | Enter selection mode (chart) |
| `←` / `→` | Move cursor between bars |
| `Enter` | Show detail view |
| `↑` / `↓` | Scroll in detail view |
| `Esc` | Back / exit mode |

## Architecture

```
cmd/klaus/         — entrypoint
internal/tui/      — Bubble Tea TUI (model, view, update)
pkg/stats/         — JSONL parser, token collector, file watcher, pricing
pkg/limits/        — claude.ai usage API client, config
pkg/browser/       — Brave cookie decryption (macOS Keychain + AES-CBC)
```

## How it works

Klaus reads Claude Code's JSONL session logs from `~/.claude/projects/` and computes token usage and costs. It watches for file changes via fsnotify to update in real-time. Usage limits are fetched from claude.ai's internal API every 30 seconds using cookies read directly from Brave's SQLite database.

## Debug

Logs are written to `~/.claude/klaus-debug.log` for troubleshooting the usage limits API.
# klaus-performance-indicators
