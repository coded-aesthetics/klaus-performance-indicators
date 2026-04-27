package stats

import (
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const ContextWindowLimit = 200_000

type Collector struct {
	rootDir string
	mu      sync.RWMutex
	snap    Snapshot
}

func NewCollector(rootDir string) *Collector {
	return &Collector{rootDir: rootDir}
}

func (c *Collector) Refresh() Snapshot {
	entries, files := c.scanFiles()
	snap := c.buildSnapshot(entries, files)
	c.mu.Lock()
	c.snap = snap
	c.mu.Unlock()
	return snap
}

func (c *Collector) Current() Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snap
}

func (c *Collector) scanFiles() ([]UsageEntry, []string) {
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	var all []UsageEntry
	var files []string
	_ = filepath.Walk(c.rootDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || filepath.Ext(path) != ".jsonl" {
			return nil
		}
		if info.ModTime().Before(todayStart) {
			return nil
		}
		entries, err := ParseFile(path)
		if err != nil {
			return nil
		}
		hasToday := false
		for _, e := range entries {
			if !e.Timestamp.Before(todayStart) {
				all = append(all, e)
				hasToday = true
			}
		}
		if hasToday {
			files = append(files, path)
		}
		return nil
	})
	return all, files
}

func (c *Collector) buildSnapshot(entries []UsageEntry, todayFiles []string) Snapshot {
	snap := Snapshot{
		ModelBreakdown:        make(map[string]TokenTotals),
		ModelRecentTimestamps: make(map[string][]time.Time),
		UpdatedAt:             time.Now(),
	}

	var latestTime time.Time
	var latestFile string
	for _, e := range entries {
		if e.Timestamp.After(latestTime) {
			latestTime = e.Timestamp
			latestFile = e.SessionFile
		}
	}

	for _, e := range entries {
		snap.Today.Add(e)
		mb := snap.ModelBreakdown[e.Model]
		mb.Add(e)
		snap.ModelBreakdown[e.Model] = mb

		if e.SessionFile == latestFile {
			snap.Session.Add(e)
		}
	}

	snap.SessionFile = latestFile
	snap.CacheHitRatio = snap.Today.CacheHitRatio()

	// Compute costs and CO2 per model
	for model, totals := range snap.ModelBreakdown {
		p := LookupPricing(model)
		snap.TodayCost += totals.CostWith(p)
		snap.TodayCO2 += totals.CO2With(p)
	}

	// Session cost by model entries in session
	sessionByModel := make(map[string]TokenTotals)
	for _, e := range entries {
		if e.SessionFile == latestFile {
			mb := sessionByModel[e.Model]
			mb.Add(e)
			sessionByModel[e.Model] = mb
		}
	}
	for model, totals := range sessionByModel {
		p := LookupPricing(model)
		snap.SessionCost += totals.CostWith(p)
	}

	snap.ContextFill = float64(snap.Session.Output) / float64(ContextWindowLimit) * 100
	if snap.ContextFill > 100 {
		snap.ContextFill = 100
	}

	// Per-request costs for current session
	var sessionEntries []UsageEntry
	for _, e := range entries {
		if e.SessionFile == latestFile {
			sessionEntries = append(sessionEntries, e)
		}
	}
	sort.Slice(sessionEntries, func(i, j int) bool {
		return sessionEntries[i].Timestamp.Before(sessionEntries[j].Timestamp)
	})
	for _, e := range sessionEntries {
		p := LookupPricing(e.Model)
		snap.RecentCosts = append(snap.RecentCosts, RequestCost{
			Cost:      Cost(p, e.InputTokens, e.OutputTokens, e.CacheWriteTokens, e.CacheReadTokens),
			Timestamp: e.Timestamp,
			Model:     e.Model,
		})
	}

	// All request timestamps in the last 10 minutes across all sessions
	cutoff := time.Now().Add(-10 * time.Minute)
	for _, e := range entries {
		if e.Timestamp.After(cutoff) {
			snap.RecentTimestamps = append(snap.RecentTimestamps, e.Timestamp)
			snap.ModelRecentTimestamps[e.Model] = append(snap.ModelRecentTimestamps[e.Model], e.Timestamp)
		}
	}

	snap.WaitingSince = ParsePendingToolUse(snap.SessionFile)

	// Work packages across all today's sessions
	for _, f := range todayFiles {
		events := ParseEvents(f)
		snap.WorkPackages = append(snap.WorkPackages, BuildWorkPackages(events, f)...)
	}
	sort.Slice(snap.WorkPackages, func(i, j int) bool {
		return snap.WorkPackages[i].StartedAt.Before(snap.WorkPackages[j].StartedAt)
	})

	return snap
}
