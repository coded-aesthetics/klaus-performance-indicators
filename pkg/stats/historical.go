package stats

import (
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type fileCache struct {
	modTime time.Time
	events  []SessionEvent
}

type HistoricalCollector struct {
	rootDir string
	mu      sync.Mutex
	cache   map[string]fileCache
}

func NewHistoricalCollector(rootDir string) *HistoricalCollector {
	return &HistoricalCollector{
		rootDir: rootDir,
		cache:   make(map[string]fileCache),
	}
}

func (h *HistoricalCollector) Query(tr TimeRange) HistoricalSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()

	snap := HistoricalSnapshot{
		Range:          tr,
		ModelBreakdown: make(map[string]TokenTotals),
	}
	dailyMap := make(map[string]*DailyAggregate)

	type fileWithEvents struct {
		path   string
		events []SessionEvent
	}
	var filesWithData []fileWithEvents

	_ = filepath.Walk(h.rootDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || filepath.Ext(path) != ".jsonl" {
			return nil
		}
		cached, ok := h.cache[path]
		if !ok || !cached.modTime.Equal(info.ModTime()) {
			cached = fileCache{
				modTime: info.ModTime(),
				events:  ParseEvents(path),
			}
			h.cache[path] = cached
		}

		hasAny := false
		for _, ev := range cached.events {
			if ev.Entry == nil {
				continue
			}
			e := ev.Entry
			if e.Timestamp.Before(tr.Start) || !e.Timestamp.Before(tr.End) {
				continue
			}
			hasAny = true
			snap.Totals.Add(*e)
			mb := snap.ModelBreakdown[e.Model]
			mb.Add(*e)
			snap.ModelBreakdown[e.Model] = mb

			dayKey := e.Timestamp.Format("2006-01-02")
			if _, exists := dailyMap[dayKey]; !exists {
				dayDate := time.Date(e.Timestamp.Year(), e.Timestamp.Month(), e.Timestamp.Day(), 0, 0, 0, 0, e.Timestamp.Location())
				dailyMap[dayKey] = &DailyAggregate{
					Date:           dayDate,
					ModelBreakdown: make(map[string]TokenTotals),
				}
			}
			day := dailyMap[dayKey]
			day.Totals.Add(*e)
			dmb := day.ModelBreakdown[e.Model]
			dmb.Add(*e)
			day.ModelBreakdown[e.Model] = dmb
			day.RequestCount++
		}

		if hasAny {
			filesWithData = append(filesWithData, fileWithEvents{path, cached.events})
		}
		return nil
	})

	for model, totals := range snap.ModelBreakdown {
		p := LookupPricing(model)
		snap.TotalCost += totals.CostWith(p)
		snap.TotalCO2 += totals.CO2With(p)
	}

	for _, day := range dailyMap {
		for model, totals := range day.ModelBreakdown {
			p := LookupPricing(model)
			day.Cost += totals.CostWith(p)
			day.CO2 += totals.CO2With(p)
		}
	}

	days := make([]DailyAggregate, 0, len(dailyMap))
	for _, d := range dailyMap {
		days = append(days, *d)
	}
	sort.Slice(days, func(i, j int) bool {
		return days[i].Date.Before(days[j].Date)
	})
	snap.DailyBreakdown = days

	// Only build work packages for day view — week/month/year use drill-down navigation
	if tr.End.Sub(tr.Start) <= 25*time.Hour {
		for _, fd := range filesWithData {
			wps := BuildWorkPackages(fd.events, fd.path)
			for _, wp := range wps {
				if !wp.StartedAt.Before(tr.Start) && wp.StartedAt.Before(tr.End) {
					snap.WorkPackages = append(snap.WorkPackages, wp)
				}
			}
		}
		sort.Slice(snap.WorkPackages, func(i, j int) bool {
			return snap.WorkPackages[i].StartedAt.Before(snap.WorkPackages[j].StartedAt)
		})
	}

	return snap
}
