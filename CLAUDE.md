# CLAUDE.md

## Project overview

Klaus Performance Indicators is a web dashboard for monitoring Claude Code usage and costs. Built with Go, it serves an embedded single-file dashboard with Server-Sent Events for live updates.

## Build & run

```sh
go build -o klaus ./cmd/klaus
./klaus
```

## Test

```sh
go test ./...
```

Note: `pkg/browser` tests require Brave to be installed with an active claude.ai session and Keychain access.

## Architecture

- `cmd/klaus/main.go` — entrypoint, wires up collector + limits client + web server
- `internal/web/` — web-based dashboard with SSE live updates
  - `server.go` — HTTP server, SSE streaming, JSON API
  - `dashboard.html` — embedded single-file dashboard
- `internal/display/` — platform-specific display helpers (macOS multi-monitor positioning)
- `internal/limits/` — claude.ai usage API:
  - `client.go` — HTTP client with 30s cache, debug logging, reads cookies from browser
  - `types.go` — API response types and internal limit structs
  - `config.go` — loads `~/.claude/klaus-config.json`
- `internal/browser/` — reads and decrypts Brave cookies on macOS via Keychain + AES-CBC
- `pkg/stats/` — core data layer:
  - `parser.go` — reads JSONL session logs, extracts usage entries and work packages
  - `collector.go` — scans all today's sessions, builds snapshots
  - `watcher.go` — fsnotify-based live reload
  - `types.go` — data structures (UsageEntry, Snapshot, WorkPackage, etc.)
  - `pricing.go` — model pricing table and cost calculation

## Key conventions

- All pricing is per million tokens (MTok)
- The JSONL parser distinguishes user prompts (string content) from tool results (array content) to correctly group work packages
- Project names are derived from session file paths by splitting on `-dev-`
- Cookie values containing control characters are skipped to avoid HTTP header errors
- The usage limits API requires full browser cookies (Cloudflare protection); these are read from Brave's SQLite DB on each poll

## Config

`~/.claude/klaus-config.json` with `org_uuid` (required) and optional `cookie` fallback.

## Dependencies

- `github.com/fsnotify/fsnotify` — file watching
- `modernc.org/sqlite` — pure-Go SQLite for reading Brave cookies
- `golang.org/x/crypto/pbkdf2` — cookie decryption key derivation
