package main

import (
	"fmt"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/reinschjan/klaus-performance-indicators/internal/tui"
	"github.com/reinschjan/klaus-performance-indicators/pkg/limits"
	"github.com/reinschjan/klaus-performance-indicators/pkg/stats"
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	rootDir := filepath.Join(home, ".claude", "projects")

	collector := stats.NewCollector(rootDir)
	collector.Refresh()

	cfg := limits.LoadConfig()
	limitsClient := limits.NewClient(cfg)

	p := tea.NewProgram(tui.NewModel(collector, limitsClient), tea.WithAltScreen())

	watcher := stats.NewWatcher(collector, func(snap stats.Snapshot) {
		p.Send(tui.SnapshotMsg(snap))
	})
	if err := watcher.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "watcher error: %v\n", err)
	}
	defer watcher.Stop()

	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
