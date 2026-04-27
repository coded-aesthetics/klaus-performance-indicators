package stats

import (
	"bufio"
	"encoding/json"
	"os"
	"time"
)

type jsonLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Message   *struct {
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

type SessionEvent struct {
	IsUserTurn bool
	Prompt     string
	Entry      *UsageEntry
	Timestamp  time.Time
}

func ParseFile(path string) ([]UsageEntry, error) {
	events := ParseEvents(path)
	var entries []UsageEntry
	for _, ev := range events {
		if ev.Entry != nil {
			entries = append(entries, *ev.Entry)
		}
	}
	return entries, nil
}

func ParseEvents(path string) []SessionEvent {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var events []SessionEvent
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 512*1024), 1024*1024)

	for scanner.Scan() {
		var line jsonLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			continue
		}

		ts, _ := time.Parse(time.RFC3339Nano, line.Timestamp)
		if ts.IsZero() {
			ts, _ = time.Parse(time.RFC3339, line.Timestamp)
		}

		if line.Type == "user" && line.Message != nil && isHumanPrompt(line.Message.Content) {
			prompt := extractPrompt(line.Message.Content)
			events = append(events, SessionEvent{IsUserTurn: true, Prompt: prompt, Timestamp: ts})
			continue
		}

		if line.Type != "assistant" || line.Message == nil || line.Message.Usage == nil {
			continue
		}
		if line.Message.Model == "" || line.Message.Model == "<synthetic>" {
			continue
		}
		if ts.IsZero() {
			continue
		}

		entry := &UsageEntry{
			Model:            line.Message.Model,
			Timestamp:        ts,
			InputTokens:      line.Message.Usage.InputTokens,
			OutputTokens:     line.Message.Usage.OutputTokens,
			CacheWriteTokens: line.Message.Usage.CacheCreationInputTokens,
			CacheReadTokens:  line.Message.Usage.CacheReadInputTokens,
			SessionFile:      path,
		}
		events = append(events, SessionEvent{Entry: entry, Timestamp: ts})
	}
	return events
}

// ParsePendingToolUse returns the timestamp of the most recent tool_use in the
// session file if it has no matching tool_result — meaning Claude is blocked
// waiting for user interaction (permission prompt or user turn).
//
// Rejected tool calls never get a tool_result, so we only consider tool_uses
// from the last assistant message in the file. If Claude has already produced
// a newer assistant message, the tool was resolved (or rejected) and we're done.
func ParsePendingToolUse(path string) *time.Time {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	type rawLine struct {
		Type      string          `json:"type"`
		Timestamp string          `json:"timestamp"`
		Message   json.RawMessage `json:"message"`
	}
	type msgContent struct {
		Content json.RawMessage `json:"content"`
	}
	type contentItem struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		ToolUseID string `json:"tool_use_id"`
	}

	type pendingEntry struct {
		ts           time.Time
		assistantSeq int // which assistant message this came from
	}

	pending := map[string]pendingEntry{}
	assistantSeq := 0 // increments on each assistant message
	resolvedSeqs := map[int]struct{}{}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 512*1024), 1024*1024)
	for scanner.Scan() {
		var line rawLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			continue
		}
		ts, _ := time.Parse(time.RFC3339Nano, line.Timestamp)
		if ts.IsZero() {
			ts, _ = time.Parse(time.RFC3339, line.Timestamp)
		}

		if line.Type != "assistant" && line.Type != "user" {
			continue
		}
		var msg msgContent
		if err := json.Unmarshal(line.Message, &msg); err != nil {
			continue
		}
		var items []contentItem
		if err := json.Unmarshal(msg.Content, &items); err != nil {
			continue
		}

		if line.Type == "assistant" {
			assistantSeq++
			for _, item := range items {
				if item.Type == "tool_use" && item.ID != "" {
					pending[item.ID] = pendingEntry{ts: ts, assistantSeq: assistantSeq}
				}
			}
		} else {
			for _, item := range items {
				if item.Type == "tool_result" && item.ToolUseID != "" {
					if e, ok := pending[item.ToolUseID]; ok {
						resolvedSeqs[e.assistantSeq] = struct{}{}
						delete(pending, item.ToolUseID)
					}
				}
			}
		}
	}

	if len(pending) == 0 {
		return nil
	}

	// Only consider tool_uses from the latest assistant message. Older
	// pending entries are rejected/denied tool calls that never got a result.
	var earliest time.Time
	for _, e := range pending {
		if e.assistantSeq != assistantSeq {
			continue
		}
		if _, resolved := resolvedSeqs[e.assistantSeq]; resolved {
			continue
		}
		if earliest.IsZero() || e.ts.Before(earliest) {
			earliest = e.ts
		}
	}
	if earliest.IsZero() {
		return nil
	}
	return &earliest
}

func isHumanPrompt(content json.RawMessage) bool {
	if len(content) == 0 {
		return false
	}
	return content[0] == '"'
}

func extractPrompt(content json.RawMessage) string {
	var s string
	if err := json.Unmarshal(content, &s); err != nil {
		return ""
	}
	return s
}

func BuildWorkPackages(events []SessionEvent, sessionFile string) []WorkPackage {
	var packages []WorkPackage
	var current *WorkPackage

	for _, ev := range events {
		if ev.IsUserTurn {
			if current != nil && current.Requests > 0 {
				packages = append(packages, *current)
			}
			current = &WorkPackage{StartedAt: ev.Timestamp, Prompt: ev.Prompt, SessionFile: sessionFile}
			continue
		}
		if ev.Entry == nil {
			continue
		}
		if current == nil {
			current = &WorkPackage{StartedAt: ev.Timestamp, SessionFile: sessionFile}
		}
		p := LookupPricing(ev.Entry.Model)
		reqCost := Cost(p, ev.Entry.InputTokens, ev.Entry.OutputTokens, ev.Entry.CacheWriteTokens, ev.Entry.CacheReadTokens)
		current.Cost += reqCost
		current.Requests++
		current.FinishedAt = ev.Timestamp
		current.Details = append(current.Details, WorkPackageRequest{
			Cost:       reqCost,
			Model:      ev.Entry.Model,
			Input:      ev.Entry.InputTokens,
			Output:     ev.Entry.OutputTokens,
			CacheWrite: ev.Entry.CacheWriteTokens,
			CacheRead:  ev.Entry.CacheReadTokens,
			Timestamp:  ev.Timestamp,
		})
	}

	if current != nil && current.Requests > 0 {
		packages = append(packages, *current)
	}
	return packages
}
