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
