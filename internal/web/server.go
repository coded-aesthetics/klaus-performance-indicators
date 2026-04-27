package web

import (
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/reinschjan/klaus-performance-indicators/internal/hookstate"
	"github.com/reinschjan/klaus-performance-indicators/internal/limits"
	"github.com/reinschjan/klaus-performance-indicators/pkg/stats"
)

//go:embed dashboard.html
var content embed.FS

type Server struct {
	collector           *stats.Collector
	historicalCollector *stats.HistoricalCollector
	limitsClient        *limits.Client
	hookStore           *hookstate.Store

	mu      sync.RWMutex
	clients map[chan []byte]struct{}

	addr string
}

func NewServer(collector *stats.Collector, historicalCollector *stats.HistoricalCollector, limitsClient *limits.Client, hookStore *hookstate.Store) *Server {
	return &Server{
		collector:           collector,
		historicalCollector: historicalCollector,
		limitsClient:        limitsClient,
		hookStore:           hookStore,
		clients:             make(map[chan []byte]struct{}),
	}
}

func (s *Server) Addr() string {
	return s.addr
}

func (s *Server) Start() error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleDashboard)
	mux.HandleFunc("/events", s.handleSSE)
	mux.HandleFunc("/api/history", s.handleHistory)
	mux.HandleFunc("/api/hook", s.handleHook)

	ln, err := net.Listen("tcp", "127.0.0.1:8420")
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
	}
	s.addr = ln.Addr().String()

	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	go s.broadcastLoop()
	return nil
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	data, _ := content.ReadFile("dashboard.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan []byte, 8)
	s.mu.Lock()
	s.clients[ch] = struct{}{}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.clients, ch)
		s.mu.Unlock()
	}()

	if payload := s.buildPayload(); payload != nil {
		fmt.Fprintf(w, "data: %s\n\n", payload)
		flusher.Flush()
	}

	for {
		select {
		case msg := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) broadcastLoop() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		s.collector.Refresh()
		s.hookStore.Cleanup(2 * time.Hour)
		s.broadcast()
	}
}

type hookInput struct {
	SessionID string `json:"session_id"`
	EventName string `json:"hook_event_name"`
	Message   string `json:"message"`
	Title     string `json:"title"`
}

func (s *Server) handleHook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var h hookInput
	if err := json.NewDecoder(r.Body).Decode(&h); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	switch h.EventName {
	case "Notification", "PermissionRequest":
		s.hookStore.SetWaiting(h.SessionID, h.Message, h.Title)
	case "UserPromptSubmit":
		s.hookStore.ClearWaiting(h.SessionID)
	}
	s.broadcast()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) broadcast() {
	payload := s.buildPayload()
	if payload == nil {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for ch := range s.clients {
		select {
		case ch <- payload:
		default:
		}
	}
}

func (s *Server) BroadcastSnapshot() {
	s.broadcast()
}

type dashboardPayload struct {
	TodayCost     float64              `json:"todayCost"`
	TodayCO2      float64              `json:"todayCO2"`
	SessionCost   float64              `json:"sessionCost"`
	CacheHitRatio float64              `json:"cacheHitRatio"`
	ContextFill   float64              `json:"contextFill"`
	Tokens        tokenPayload         `json:"tokens"`
	SessionTokens tokenPayload         `json:"sessionTokens"`
	CacheTTL      *cacheTTLPayload     `json:"cacheTTL"`
	Limits        *limitsPayload       `json:"limits"`
	WorkPackages  []workPackagePayload `json:"workPackages"`
	Models        []modelPayload       `json:"models"`
	Activity      []int                `json:"activity"`
	WaitingSince  *string              `json:"waitingSince"`
	Timestamp     string               `json:"timestamp"`
}

type tokenPayload struct {
	Input      string `json:"input"`
	Output     string `json:"output"`
	CacheWrite string `json:"cacheWrite"`
	CacheRead  string `json:"cacheRead"`
}

type cacheTTLPayload struct {
	Remaining float64 `json:"remaining"`
	Expired   bool    `json:"expired"`
	Label     string  `json:"label"`
}

type limitsPayload struct {
	FiveHour   *limitWindowPayload `json:"fiveHour"`
	SevenDay   *limitWindowPayload `json:"sevenDay"`
	ExtraUsage *extraUsagePayload  `json:"extraUsage"`
	Error      string              `json:"error"`
}

type limitWindowPayload struct {
	Utilization  float64 `json:"utilization"`
	ResetsIn     string  `json:"resetsIn"`
	DepletionETA string  `json:"depletionETA"`
}

type extraUsagePayload struct {
	Utilization  float64 `json:"utilization"`
	UsedCredits  float64 `json:"usedCredits"`
	MonthlyLimit float64 `json:"monthlyLimit"`
	Currency     string  `json:"currency"`
	DepletionETA string  `json:"depletionETA"`
}

type workPackagePayload struct {
	Cost          float64           `json:"cost"`
	Requests      int               `json:"requests"`
	Prompt        string            `json:"prompt"`
	PromptFull    string            `json:"promptFull"`
	Project       string            `json:"project"`
	StartedAt     string            `json:"startedAt"`
	Duration      string            `json:"duration"`
	CacheHitRatio float64           `json:"cacheHitRatio"`
	Details       []wpDetailPayload `json:"details"`
}

type wpDetailPayload struct {
	Cost       float64 `json:"cost"`
	Model      string  `json:"model"`
	Input      string  `json:"input"`
	Output     string  `json:"output"`
	CacheRead  string  `json:"cacheRead"`
	CacheWrite string  `json:"cacheWrite"`
}

type modelPayload struct {
	Name     string `json:"name"`
	Cost     float64 `json:"cost"`
	Activity []int  `json:"activity"`
}

func (s *Server) buildPayload() []byte {
	snap := s.collector.Current()
	lim := limits.Limits{}
	if s.limitsClient.Configured() {
		lim = s.limitsClient.Fetch()
	}

	now := time.Now()
	p := dashboardPayload{
		TodayCost:     snap.TodayCost,
		TodayCO2:      snap.TodayCO2,
		SessionCost:   snap.SessionCost,
		CacheHitRatio: snap.CacheHitRatio,
		ContextFill:   snap.ContextFill,
		Tokens: tokenPayload{
			Input:      fmtTokens(snap.Today.Input),
			Output:     fmtTokens(snap.Today.Output),
			CacheWrite: fmtTokens(snap.Today.CacheWrite),
			CacheRead:  fmtTokens(snap.Today.CacheRead),
		},
		SessionTokens: tokenPayload{
			Input:      fmtTokens(snap.Session.Input),
			Output:     fmtTokens(snap.Session.Output),
			CacheWrite: fmtTokens(snap.Session.CacheWrite),
			CacheRead:  fmtTokens(snap.Session.CacheRead),
		},
		CacheTTL:     buildCacheTTL(snap),
		WorkPackages: buildWorkPackagePayloads(snap),
		Models:       buildModelPayloads(snap, now),
		Activity:     buildBuckets(snap.RecentTimestamps, now),
		Timestamp:    now.Format("15:04:05"),
	}

	if lim.Error != "not configured" {
		p.Limits = buildLimitsPayload(lim)
	}

	// Hook-based waiting state overrides the JSONL heuristic when available.
	if evt := s.hookStore.GetWaitingByFilePath(snap.SessionFile); evt != nil {
		snap.WaitingSince = &evt.Timestamp
	}

	if snap.WaitingSince != nil {
		str := snap.WaitingSince.UTC().Format(time.RFC3339)
		p.WaitingSince = &str
	}

	data, err := json.Marshal(p)
	if err != nil {
		return nil
	}
	return data
}

func buildCacheTTL(snap stats.Snapshot) *cacheTTLPayload {
	if snap.UpdatedAt.IsZero() || len(snap.RecentCosts) == 0 {
		return nil
	}
	lastReq := snap.RecentCosts[len(snap.RecentCosts)-1].Timestamp
	remaining := 5*time.Minute - time.Since(lastReq)
	ttl := &cacheTTLPayload{}
	if remaining > 0 {
		ttl.Remaining = remaining.Seconds()
		ttl.Label = fmtDuration(remaining)
	} else {
		ttl.Expired = true
		ttl.Label = fmtDuration(-remaining) + " ago"
	}
	return ttl
}

func buildLimitsPayload(lim limits.Limits) *limitsPayload {
	lp := &limitsPayload{Error: lim.Error}
	if lim.FiveHour != nil {
		lp.FiveHour = &limitWindowPayload{
			Utilization:  lim.FiveHour.Utilization,
			ResetsIn:     fmtCountdown(lim.FiveHour.ResetsAt),
			DepletionETA: depletionETA(lim.FiveHour.Utilization, lim.FiveHour.ResetsAt, 5*time.Hour),
		}
	}
	if lim.SevenDay != nil {
		lp.SevenDay = &limitWindowPayload{
			Utilization:  lim.SevenDay.Utilization,
			ResetsIn:     fmtCountdown(lim.SevenDay.ResetsAt),
			DepletionETA: depletionETA(lim.SevenDay.Utilization, lim.SevenDay.ResetsAt, 7*24*time.Hour),
		}
	}
	if lim.ExtraUsage != nil {
		lp.ExtraUsage = &extraUsagePayload{
			Utilization:  lim.ExtraUsage.Utilization,
			UsedCredits:  lim.ExtraUsage.UsedCredits / 100,
			MonthlyLimit: lim.ExtraUsage.MonthlyLimit / 100,
			Currency:     lim.ExtraUsage.Currency,
		}
	}
	return lp
}

func buildWorkPackagePayloadsFromSlice(wps []stats.WorkPackage) []workPackagePayload {
	out := make([]workPackagePayload, 0, len(wps))
	for _, wp := range wps {
		prompt := wp.Prompt
		if i := strings.IndexByte(prompt, '\n'); i >= 0 {
			prompt = prompt[:i]
		}
		if len(prompt) > 80 {
			prompt = prompt[:77] + "..."
		}

		var totalInput, totalCacheRead int64
		details := make([]wpDetailPayload, 0, len(wp.Details))
		for _, r := range wp.Details {
			totalInput += r.Input
			totalCacheRead += r.CacheRead
			details = append(details, wpDetailPayload{
				Cost:       r.Cost,
				Model:      strings.TrimPrefix(r.Model, "claude-"),
				Input:      fmtTokens(r.Input),
				Output:     fmtTokens(r.Output),
				CacheRead:  fmtTokens(r.CacheRead),
				CacheWrite: fmtTokens(r.CacheWrite),
			})
		}
		var cacheRatio float64
		if totalInput+totalCacheRead > 0 {
			cacheRatio = float64(totalCacheRead) / float64(totalInput+totalCacheRead) * 100
		}

		out = append(out, workPackagePayload{
			Cost:          wp.Cost,
			Requests:      wp.Requests,
			Prompt:        prompt,
			PromptFull:    wp.Prompt,
			Project:       projectName(wp.SessionFile),
			StartedAt:     wp.StartedAt.Format("15:04:05"),
			Duration:      fmtDuration(wp.FinishedAt.Sub(wp.StartedAt)),
			CacheHitRatio: cacheRatio,
			Details:       details,
		})
	}
	return out
}

func buildWorkPackagePayloads(snap stats.Snapshot) []workPackagePayload {
	return buildWorkPackagePayloadsFromSlice(snap.WorkPackages)
}

func buildModelPayloads(snap stats.Snapshot, now time.Time) []modelPayload {
	models := make([]string, 0, len(snap.ModelBreakdown))
	for m := range snap.ModelBreakdown {
		models = append(models, m)
	}
	sort.Strings(models)

	out := make([]modelPayload, 0, len(models))
	for _, model := range models {
		t := snap.ModelBreakdown[model]
		pr := stats.LookupPricing(model)
		out = append(out, modelPayload{
			Name:     strings.TrimPrefix(model, "claude-"),
			Cost:     t.CostWith(pr),
			Activity: buildBuckets(snap.ModelRecentTimestamps[model], now),
		})
	}
	return out
}

func buildBuckets(timestamps []time.Time, now time.Time) []int {
	const (n = 20; binSec = 30)
	b := make([]int, n)
	for _, ts := range timestamps {
		age := now.Sub(ts).Seconds()
		if age < 0 {
			age = 0
		}
		if idx := n - 1 - int(age/binSec); idx >= 0 {
			b[idx]++
		}
	}
	return b
}

func fmtTokens(n int64) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprintf("%d", n)
}

func fmtDuration(d time.Duration) string {
	d = d.Round(time.Second)
	m := int(d.Minutes())
	sec := int(d.Seconds()) % 60
	if m > 0 {
		return fmt.Sprintf("%dm%02ds", m, sec)
	}
	return fmt.Sprintf("%ds", sec)
}

func fmtCountdown(t time.Time) string {
	d := time.Until(t)
	if d <= 0 {
		return "now"
	}
	d = d.Round(time.Minute)
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	minutes := int(math.Mod(d.Minutes(), 60))
	if days > 0 {
		return fmt.Sprintf("in %dd %dh", days, hours)
	}
	if hours > 0 {
		return fmt.Sprintf("in %dh %dm", hours, minutes)
	}
	return fmt.Sprintf("in %dm", minutes)
}

func projectName(sessionFile string) string {
	dir := filepath.Base(filepath.Dir(sessionFile))
	if idx := strings.LastIndex(dir, "-dev-"); idx >= 0 {
		return dir[idx+5:]
	}
	if idx := strings.LastIndex(dir, "-Dev-"); idx >= 0 {
		return dir[idx+5:]
	}
	if len(dir) > 0 && dir[0] == '-' {
		return dir[1:]
	}
	return dir
}

type historicalPayload struct {
	PeriodLabel    string               `json:"periodLabel"`
	PeriodCost     float64              `json:"periodCost"`
	PeriodCO2      float64              `json:"periodCO2"`
	PeriodTokens   tokenPayload         `json:"periodTokens"`
	ActivityBars   []activityBarPayload `json:"activityBars"`
	WorkPackages   []workPackagePayload `json:"workPackages"`
	Models         []modelPayload       `json:"models"`
	CanGoNext      bool                 `json:"canGoNext"`
}

type activityBarPayload struct {
	Label        string  `json:"label"`
	Date         string  `json:"date"` // ISO date for drill-down navigation; empty for day-mode hourly bars
	Cost         float64 `json:"cost"`
	CO2          float64 `json:"co2"`
	RequestCount int     `json:"requestCount"`
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	mode := r.URL.Query().Get("mode")
	dateStr := r.URL.Query().Get("date")

	var date time.Time
	if dateStr != "" {
		d, err := time.ParseInLocation("2006-01-02", dateStr, time.Local)
		if err != nil {
			http.Error(w, "invalid date", http.StatusBadRequest)
			return
		}
		date = d
	} else {
		date = time.Now().AddDate(0, 0, -1)
	}

	tr, label := timeRangeForMode(mode, date)
	snap := s.historicalCollector.Query(tr)

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	canGoNext := tr.End.Before(today.AddDate(0, 0, 1))

	p := buildHistoricalPayload(mode, tr, snap, label, canGoNext)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(p)
}

func timeRangeForMode(mode string, date time.Time) (stats.TimeRange, string) {
	loc := date.Location()
	switch mode {
	case "week":
		weekday := int(date.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		monday := date.AddDate(0, 0, -(weekday - 1))
		monday = time.Date(monday.Year(), monday.Month(), monday.Day(), 0, 0, 0, 0, loc)
		sunday := monday.AddDate(0, 0, 7)
		_, week := date.ISOWeek()
		label := fmt.Sprintf("Week %d, %d", week, date.Year())
		return stats.TimeRange{Start: monday, End: sunday}, label
	case "month":
		start := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, loc)
		end := start.AddDate(0, 1, 0)
		return stats.TimeRange{Start: start, End: end}, date.Format("January 2006")
	case "year":
		start := time.Date(date.Year(), 1, 1, 0, 0, 0, 0, loc)
		end := start.AddDate(1, 0, 0)
		return stats.TimeRange{Start: start, End: end}, fmt.Sprintf("%d", date.Year())
	default: // day
		start := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
		end := start.AddDate(0, 0, 1)
		return stats.TimeRange{Start: start, End: end}, date.Format("January 2, 2006")
	}
}

func buildHistoricalPayload(mode string, tr stats.TimeRange, snap stats.HistoricalSnapshot, label string, canGoNext bool) historicalPayload {
	p := historicalPayload{
		PeriodLabel: label,
		PeriodCost:  snap.TotalCost,
		PeriodCO2:   snap.TotalCO2,
		PeriodTokens: tokenPayload{
			Input:      fmtTokens(snap.Totals.Input),
			Output:     fmtTokens(snap.Totals.Output),
			CacheWrite: fmtTokens(snap.Totals.CacheWrite),
			CacheRead:  fmtTokens(snap.Totals.CacheRead),
		},
		CanGoNext:    canGoNext,
		ActivityBars: buildActivityBars(mode, tr, snap),
		WorkPackages: buildWorkPackagePayloadsFromSlice(snap.WorkPackages),
	}

	models := make([]string, 0, len(snap.ModelBreakdown))
	for m := range snap.ModelBreakdown {
		models = append(models, m)
	}
	sort.Strings(models)
	for _, model := range models {
		t := snap.ModelBreakdown[model]
		pr := stats.LookupPricing(model)
		p.Models = append(p.Models, modelPayload{
			Name:     strings.TrimPrefix(model, "claude-"),
			Cost:     t.CostWith(pr),
			Activity: nil,
		})
	}

	return p
}

func buildActivityBars(mode string, tr stats.TimeRange, snap stats.HistoricalSnapshot) []activityBarPayload {
	switch mode {
	case "day":
		bars := make([]activityBarPayload, 24)
		for h := range bars {
			bars[h].Label = fmt.Sprintf("%02d:00", h)
		}
		for _, wp := range snap.WorkPackages {
			h := wp.StartedAt.Hour()
			bars[h].Cost += wp.Cost
			bars[h].RequestCount += wp.Requests
		}
		return bars

	case "year":
		bars := make([]activityBarPayload, 12)
		months := []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
		for m := range bars {
			bars[m].Label = months[m]
			bars[m].Date = fmt.Sprintf("%d-%02d-01", tr.Start.Year(), m+1)
		}
		for _, d := range snap.DailyBreakdown {
			m := int(d.Date.Month()) - 1
			bars[m].Cost += d.Cost
			bars[m].CO2 += d.CO2
			bars[m].RequestCount += d.RequestCount
		}
		return bars

	default: // week, month
		dailyMap := make(map[string]stats.DailyAggregate)
		for _, d := range snap.DailyBreakdown {
			dailyMap[d.Date.Format("2006-01-02")] = d
		}
		var bars []activityBarPayload
		cur := tr.Start
		for cur.Before(tr.End) {
			key := cur.Format("2006-01-02")
			d := dailyMap[key]
			bars = append(bars, activityBarPayload{
				Label:        cur.Format("Jan 2"),
				Date:         key,
				Cost:         d.Cost,
				CO2:          d.CO2,
				RequestCount: d.RequestCount,
			})
			cur = cur.AddDate(0, 0, 1)
		}
		return bars
	}
}

func depletionETA(utilization float64, resetsAt time.Time, windowDuration time.Duration) string {
	if utilization <= 0 {
		return ""
	}
	elapsed := windowDuration - time.Until(resetsAt)
	if elapsed <= 0 {
		return ""
	}
	rate := utilization / elapsed.Seconds()
	remaining := (100 - utilization) / rate
	depleteAt := time.Now().Add(time.Duration(remaining) * time.Second)
	if depleteAt.After(resetsAt) {
		return ""
	}
	return fmtCountdown(depleteAt)
}
