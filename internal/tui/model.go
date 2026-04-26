package tui

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/reinschjan/klaus-performance-indicators/pkg/limits"
	"github.com/reinschjan/klaus-performance-indicators/pkg/stats"
)

var (
	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("99"))
	labelStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("249"))
	valueStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("255"))
	costStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("34"))
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	barFull     = lipgloss.NewStyle().Foreground(lipgloss.Color("99"))
	barEmpty    = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	greenStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("34"))
	yellowStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("226"))
	redStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	warnStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("208"))
)

type tickMsg time.Time
type SnapshotMsg stats.Snapshot
type limitsMsg limits.Limits

type chartMode int

const (
	modeNormal chartMode = iota
	modeSelect
	modeDetail
)

type Model struct {
	collector    *stats.Collector
	snap         stats.Snapshot
	limitsClient *limits.Client
	limits       limits.Limits
	spinner      spinner.Model
	width        int
	height       int
	chartMode    chartMode
	cursor       int
	viewport     viewport.Model
}

func NewModel(collector *stats.Collector, limitsClient *limits.Client) Model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("99"))
	return Model{
		collector:    collector,
		limitsClient: limitsClient,
		spinner:      s,
	}
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.spinner.Tick, tickCmd()}
	if m.limitsClient.Configured() {
		cmds = append(cmds, fetchLimitsCmd(m.limitsClient))
	}
	return tea.Batch(cmds...)
}

func tickCmd() tea.Cmd {
	return tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func limitsTickCmd() tea.Cmd {
	return tea.Tick(30*time.Second, func(t time.Time) tea.Msg {
		return limitsTickMsg{}
	})
}

type limitsTickMsg struct{}

func fetchLimitsCmd(client *limits.Client) tea.Cmd {
	return func() tea.Msg {
		return limitsMsg(client.Fetch())
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch m.chartMode {
		case modeDetail:
			if msg.String() == "esc" || msg.String() == "q" {
				m.chartMode = modeSelect
				return m, nil
			}
			var cmd tea.Cmd
			m.viewport, cmd = m.viewport.Update(msg)
			return m, cmd
		case modeSelect:
			switch msg.String() {
			case "esc", "q":
				m.chartMode = modeNormal
				return m, nil
			case "left", "h":
				if m.cursor > 0 {
					m.cursor--
				}
				return m, nil
			case "right", "l":
				max := len(m.visiblePackages()) - 1
				if m.cursor < max {
					m.cursor++
				}
				return m, nil
			case "enter":
				m.chartMode = modeDetail
				m.viewport = viewport.New(m.width, m.height-10)
				m.viewport.SetContent(m.buildDetailContent())
				return m, nil
			}
		case modeNormal:
			switch msg.String() {
			case "q", "ctrl+c":
				return m, tea.Quit
			case "r":
				m.snap = m.collector.Refresh()
				return m, nil
			case "s":
				if len(m.snap.WorkPackages) > 0 {
					m.chartMode = modeSelect
					m.cursor = len(m.visiblePackages()) - 1
				}
				return m, nil
			}
		}
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.chartMode == modeDetail {
			m.viewport.Width = msg.Width
			m.viewport.Height = msg.Height - 10
		}
	case SnapshotMsg:
		m.snap = stats.Snapshot(msg)
		return m, nil
	case tickMsg:
		m.snap = m.collector.Refresh()
		return m, tickCmd()
	case limitsMsg:
		m.limits = limits.Limits(msg)
		return m, limitsTickCmd()
	case limitsTickMsg:
		if m.limitsClient.Configured() {
			return m, fetchLimitsCmd(m.limitsClient)
		}
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) View() string {
	if m.chartMode == modeDetail {
		return m.renderDetail()
	}

	s := m.snap
	var b strings.Builder

	b.WriteString(titleStyle.Render("  Klaus Performance Indicators") + "  " + m.spinner.View() + "\n")
	b.WriteString(dimStyle.Render(fmt.Sprintf("  %s", time.Now().Format("2006-01-02 15:04:05"))) + "\n\n")

	// Usage limits
	if m.limitsClient.Configured() {
		b.WriteString(m.renderLimits())
	}

	// Today
	b.WriteString(labelStyle.Render("  Today") + "  " + costStyle.Render(fmt.Sprintf("$%.2f", s.TodayCost)) + "  " + dimStyle.Render(fmtCO2(s.TodayCO2)) + "\n")
	b.WriteString(fmt.Sprintf("  %s %s  %s %s  %s %s  %s %s\n",
		labelStyle.Render("in:"), valueStyle.Render(fmtTokens(s.Today.Input)),
		labelStyle.Render("out:"), valueStyle.Render(fmtTokens(s.Today.Output)),
		labelStyle.Render("cw:"), valueStyle.Render(fmtTokens(s.Today.CacheWrite)),
		labelStyle.Render("cr:"), valueStyle.Render(fmtTokens(s.Today.CacheRead)),
	))

	// Session
	sessionName := "none"
	if s.SessionFile != "" {
		sessionName = filepath.Base(s.SessionFile)
		if len(sessionName) > 12 {
			sessionName = sessionName[:8] + "…"
		}
	}
	b.WriteString("\n")
	b.WriteString(labelStyle.Render("  Session") + "  " + dimStyle.Render(sessionName) + "  " + costStyle.Render(fmt.Sprintf("$%.2f", s.SessionCost)) + "\n")
	b.WriteString(fmt.Sprintf("  %s %s  %s %s  %s %s  %s %s\n",
		labelStyle.Render("in:"), valueStyle.Render(fmtTokens(s.Session.Input)),
		labelStyle.Render("out:"), valueStyle.Render(fmtTokens(s.Session.Output)),
		labelStyle.Render("cw:"), valueStyle.Render(fmtTokens(s.Session.CacheWrite)),
		labelStyle.Render("cr:"), valueStyle.Render(fmtTokens(s.Session.CacheRead)),
	))

	// Context fill bar
	b.WriteString("\n")
	b.WriteString(labelStyle.Render("  Context") + "  " + renderBar(s.ContextFill, 30) + "  " + valueStyle.Render(fmt.Sprintf("%.1f%%", s.ContextFill)) + "\n")

	// Cache hit ratio + TTL
	b.WriteString(labelStyle.Render("  Cache hit") + " " + valueStyle.Render(fmt.Sprintf("%.1f%%", s.CacheHitRatio*100)))
	if !s.UpdatedAt.IsZero() && len(s.RecentCosts) > 0 {
		lastReq := s.RecentCosts[len(s.RecentCosts)-1].Timestamp
		remaining := 5*time.Minute - time.Since(lastReq)
		if remaining > 0 {
			b.WriteString("  " + greenStyle.Render(fmt.Sprintf("● ttl %s", fmtDuration(remaining))))
		} else {
			b.WriteString("  " + dimStyle.Render(fmt.Sprintf("○ expired %s ago", fmtDuration(-remaining))))
		}
	}
	b.WriteString("\n")

	// Work package cost bar chart
	if len(s.WorkPackages) > 0 {
		b.WriteString("\n")
		label := "  Prompts"
		if m.chartMode == modeSelect {
			label = "  Prompts [select]"
		}
		b.WriteString(labelStyle.Render(label) + "\n")
		if m.chartMode == modeDetail {
			b.WriteString(m.renderDetail())
		} else {
			b.WriteString(m.renderWorkChart())
		}
	}

	// Model breakdown
	if len(s.ModelBreakdown) > 0 {
		b.WriteString("\n")
		b.WriteString(labelStyle.Render("  Models") + "\n")
		models := make([]string, 0, len(s.ModelBreakdown))
		for m := range s.ModelBreakdown {
			models = append(models, m)
		}
		sort.Strings(models)
		for _, model := range models {
			t := s.ModelBreakdown[model]
			p := stats.LookupPricing(model)
			c := t.CostWith(p)
			shortModel := model
			shortModel = strings.TrimPrefix(shortModel, "claude-")
			co2 := t.CO2With(p)
			b.WriteString(fmt.Sprintf("  %s %s  %s  %s\n",
				dimStyle.Render(fmt.Sprintf("%-20s", shortModel)),
				valueStyle.Render(fmt.Sprintf("%s in / %s out", fmtTokens(t.Input+t.CacheRead+t.CacheWrite), fmtTokens(t.Output))),
				costStyle.Render(fmt.Sprintf("$%.2f", c)),
				dimStyle.Render(fmtCO2(co2)),
			))
		}
	}

	switch m.chartMode {
	case modeSelect:
		b.WriteString("\n" + dimStyle.Render("  ←/→ select · enter details · esc exit") + "\n")
	case modeDetail:
		b.WriteString("")
	default:
		b.WriteString("\n" + dimStyle.Render("  q quit · r refresh · s select") + "\n")
	}

	return b.String()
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

func renderBar(pct float64, width int) string {
	filled := int(pct / 100 * float64(width))
	if filled > width {
		filled = width
	}
	empty := width - filled
	return barFull.Render(strings.Repeat("█", filled)) + barEmpty.Render(strings.Repeat("░", empty))
}

func (m Model) renderLimits() string {
	var b strings.Builder
	l := m.limits

	if l.Error == "session expired" {
		b.WriteString(warnStyle.Render("  ⚠ session expired") + "\n\n")
		return b.String()
	}
	if l.Error != "" && l.Error != "not configured" {
		return ""
	}

	if l.FiveHour != nil {
		info := fmt.Sprintf("%5.1f%%  resets %s", l.FiveHour.Utilization, fmtCountdown(l.FiveHour.ResetsAt))
		if depl := depletionETA(l.FiveHour.Utilization, l.FiveHour.ResetsAt, 5*time.Hour); depl != "" {
			info += "  " + depl
		}
		b.WriteString(fmt.Sprintf("  %s %s  %s\n",
			labelStyle.Render("5h limit  "),
			renderColorBar(l.FiveHour.Utilization, 16),
			colorForPct(l.FiveHour.Utilization).Render(info),
		))
	}

	if l.SevenDay != nil {
		b.WriteString(fmt.Sprintf("  %s %s  %s\n",
			labelStyle.Render("7d limit  "),
			renderColorBar(l.SevenDay.Utilization, 16),
			colorForPct(l.SevenDay.Utilization).Render(
				fmt.Sprintf("%5.1f%%  resets %s", l.SevenDay.Utilization, fmtCountdown(l.SevenDay.ResetsAt))),
		))
	}

	if l.ExtraUsage != nil {
		b.WriteString(fmt.Sprintf("  %s %s  %s\n",
			labelStyle.Render("Overage   "),
			renderColorBar(l.ExtraUsage.Utilization, 16),
			colorForPct(l.ExtraUsage.Utilization).Render(
				fmt.Sprintf("%5.1f%%  %.2f / %.2f %s",
					l.ExtraUsage.Utilization,
					l.ExtraUsage.UsedCredits/100,
					l.ExtraUsage.MonthlyLimit/100,
					l.ExtraUsage.Currency)),
		))
	}

	if l.FiveHour != nil || l.SevenDay != nil || l.ExtraUsage != nil {
		b.WriteString("\n")
	}

	return b.String()
}

func renderColorBar(pct float64, width int) string {
	filled := int(pct / 100 * float64(width))
	if filled > width {
		filled = width
	}
	empty := width - filled
	style := colorForPct(pct)
	return "[" + style.Render(strings.Repeat("█", filled)) + barEmpty.Render(strings.Repeat("░", empty)) + "]"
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
	return fmt.Sprintf("⚡ depletes %s", fmtCountdown(depleteAt))
}

func colorForPct(pct float64) lipgloss.Style {
	if pct > 90 {
		return redStyle
	}
	if pct > 70 {
		return yellowStyle
	}
	return greenStyle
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

func (m Model) visiblePackages() []stats.WorkPackage {
	pkgs := m.snap.WorkPackages
	if len(pkgs) > maxBars {
		pkgs = pkgs[len(pkgs)-maxBars:]
	}
	return pkgs
}

func fmtCO2(grams float64) string {
	km := grams / 120.0
	if grams >= 1000 {
		return fmt.Sprintf("%.1fkg CO2 · %.1fkm driven", grams/1000, km)
	}
	return fmt.Sprintf("%.1fg CO2 · %.1fkm driven", grams, km)
}

func fmtDuration(d time.Duration) string {
	d = d.Round(time.Second)
	m := int(d.Minutes())
	s := int(d.Seconds()) % 60
	if m > 0 {
		return fmt.Sprintf("%dm%02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

const maxBars = 60

func (m Model) renderWorkChart() string {
	visible := m.visiblePackages()
	if len(visible) == 0 {
		return ""
	}

	var maxCost float64
	for _, wp := range visible {
		if wp.Cost > maxCost {
			maxCost = wp.Cost
		}
	}
	if maxCost == 0 {
		return ""
	}

	blocks := []string{"▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"}
	levels := len(blocks) * 2

	var top, bottom, cursor strings.Builder
	top.WriteString("  ")
	bottom.WriteString("  ")
	cursor.WriteString("  ")

	for i, wp := range visible {
		ratio := wp.Cost / maxCost
		level := int(ratio * float64(levels))
		if level > levels {
			level = levels
		}
		style := workPackageColor(wp.Cost)

		if level > len(blocks) {
			topIdx := level - len(blocks) - 1
			if topIdx >= len(blocks) {
				topIdx = len(blocks) - 1
			}
			top.WriteString(style.Render(blocks[topIdx]))
			bottom.WriteString(style.Render(blocks[len(blocks)-1]))
		} else {
			top.WriteString(" ")
			bottomIdx := level - 1
			if bottomIdx < 0 {
				bottomIdx = 0
			}
			bottom.WriteString(style.Render(blocks[bottomIdx]))
		}

		if m.chartMode == modeSelect && i == m.cursor {
			cursor.WriteString(titleStyle.Render("^"))
		} else {
			cursor.WriteString(" ")
		}
	}

	var b strings.Builder
	b.WriteString(top.String() + "\n")
	b.WriteString(bottom.String() + "\n")

	if m.chartMode == modeSelect {
		b.WriteString(cursor.String() + "\n")
		sel := visible[m.cursor]
		b.WriteString(fmt.Sprintf("  %s %s %s\n",
			costStyle.Render(fmt.Sprintf("$%.2f", sel.Cost)),
			dimStyle.Render(fmt.Sprintf("(%d reqs)", sel.Requests)),
			dimStyle.Render(truncate(sel.Prompt, 50)),
		))
	} else {
		last := visible[len(visible)-1]
		b.WriteString(fmt.Sprintf("  %s %s %s  %s %s\n",
			labelStyle.Render("last:"),
			costStyle.Render(fmt.Sprintf("$%.2f", last.Cost)),
			dimStyle.Render(fmt.Sprintf("(%d reqs)", last.Requests)),
			labelStyle.Render("max:"),
			costStyle.Render(fmt.Sprintf("$%.2f", maxCost)),
		))
	}

	return b.String()
}

func projectName(sessionFile string) string {
	// Directory name is like "-Volumes-nuggerjaut-dev-klaus-performance-indicators"
	// which encodes the path /Volumes/nuggerjaut/dev/klaus-performance-indicators
	dir := filepath.Base(filepath.Dir(sessionFile))
	// Strip leading dash and split on "-dev-" or "-Dev-" to get the project portion
	// The pattern is: -<mount>-<..>-dev-<project-name>
	if idx := strings.LastIndex(dir, "-dev-"); idx >= 0 {
		return dir[idx+5:]
	}
	// Fallback: last path-like segment after common prefixes
	if idx := strings.LastIndex(dir, "-Dev-"); idx >= 0 {
		return dir[idx+5:]
	}
	// If no dev marker, just return the whole thing minus leading dash
	if len(dir) > 0 && dir[0] == '-' {
		return dir[1:]
	}
	return dir
}

func wrapText(s string, width, maxLines int) []string {
	var lines []string
	for _, paragraph := range strings.Split(s, "\n") {
		words := strings.Fields(paragraph)
		if len(words) == 0 {
			lines = append(lines, "")
			continue
		}
		current := words[0]
		for _, w := range words[1:] {
			if len(current)+1+len(w) > width {
				lines = append(lines, current)
				current = w
			} else {
				current += " " + w
			}
		}
		lines = append(lines, current)
	}
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		lines[maxLines-1] += "…"
	}
	return lines
}

func truncate(s string, max int) string {
	// Take first line only
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > max {
		return s[:max-1] + "…"
	}
	return s
}

func (m Model) renderDetail() string {
	visible := m.visiblePackages()
	if m.cursor >= len(visible) {
		return ""
	}
	wp := visible[m.cursor]

	var b strings.Builder

	// Sticky header: prompt + summary
	prompt := wp.Prompt
	if prompt == "" {
		prompt = "(no prompt captured)"
	}
	lines := wrapText(prompt, 76, 3)

	b.WriteString(titleStyle.Render("  Prompt") + "\n")
	for _, line := range lines {
		b.WriteString("  " + valueStyle.Render(line) + "\n")
	}
	b.WriteString(fmt.Sprintf("  %s %s  %s %s\n",
		labelStyle.Render("project:"),
		valueStyle.Render(projectName(wp.SessionFile)),
		labelStyle.Render("time:"),
		valueStyle.Render(wp.StartedAt.Format("15:04:05")),
	))
	b.WriteString(fmt.Sprintf("  %s $%.2f  %s %d  %s %s",
		labelStyle.Render("cost:"),
		wp.Cost,
		labelStyle.Render("reqs:"),
		wp.Requests,
		labelStyle.Render("duration:"),
		fmtDuration(wp.FinishedAt.Sub(wp.StartedAt)),
	))

	var totalInput, totalCacheRead int64
	for _, r := range wp.Details {
		totalInput += r.Input
		totalCacheRead += r.CacheRead
	}
	if totalInput+totalCacheRead > 0 {
		ratio := float64(totalCacheRead) / float64(totalInput+totalCacheRead) * 100
		b.WriteString(fmt.Sprintf("  %s %.1f%%",
			labelStyle.Render("cache:"),
			ratio,
		))
	}
	b.WriteString("\n")

	// Table header (sticky)
	b.WriteString(fmt.Sprintf("  %s  %s  %s  %s  %s  %s\n",
		dimStyle.Render(fmt.Sprintf("%-3s", "#")),
		dimStyle.Render(fmt.Sprintf("%-9s", "cost")),
		dimStyle.Render(fmt.Sprintf("%-8s", "input")),
		dimStyle.Render(fmt.Sprintf("%-8s", "output")),
		dimStyle.Render(fmt.Sprintf("%-8s", "cached")),
		dimStyle.Render(fmt.Sprintf("%-20s", "model")),
	))

	header := b.String()

	// Scrollable viewport
	footer := dimStyle.Render("  ↑/↓ scroll · esc back")

	return header + m.viewport.View() + "\n" + footer + "\n"
}

func (m Model) buildDetailContent() string {
	visible := m.visiblePackages()
	if m.cursor >= len(visible) {
		return ""
	}
	wp := visible[m.cursor]

	var b strings.Builder
	for i, r := range wp.Details {
		model := strings.TrimPrefix(r.Model, "claude-")
		b.WriteString(fmt.Sprintf("  %s  %s  %s  %s  %s  %s\n",
			dimStyle.Render(fmt.Sprintf("%-3d", i+1)),
			costStyle.Render(fmt.Sprintf("$%-8.4f", r.Cost)),
			valueStyle.Render(fmt.Sprintf("%-8s", fmtTokens(r.Input))),
			valueStyle.Render(fmt.Sprintf("%-8s", fmtTokens(r.Output))),
			valueStyle.Render(fmt.Sprintf("%-8s", fmtTokens(r.CacheRead))),
			dimStyle.Render(fmt.Sprintf("%-20s", model)),
		))
	}
	return b.String()
}

func workPackageColor(cost float64) lipgloss.Style {
	if cost > 0.50 {
		return redStyle
	}
	if cost > 0.15 {
		return yellowStyle
	}
	return greenStyle
}
