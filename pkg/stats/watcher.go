package stats

import (
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
)

type Watcher struct {
	collector *Collector
	onChange  func(Snapshot)
	done     chan struct{}
}

func NewWatcher(collector *Collector, onChange func(Snapshot)) *Watcher {
	return &Watcher{
		collector: collector,
		onChange:  onChange,
		done:     make(chan struct{}),
	}
}

func (w *Watcher) Start() error {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}

	// Walk and watch all directories under root
	_ = filepath.Walk(w.collector.rootDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || !info.IsDir() {
			return nil
		}
		_ = fsw.Add(path)
		return nil
	})

	go func() {
		defer fsw.Close()
		// Debounce: coalesce rapid writes into a single refresh
		var timer *time.Timer
		debounce := 500 * time.Millisecond

		for {
			select {
			case event, ok := <-fsw.Events:
				if !ok {
					return
				}
				if filepath.Ext(event.Name) != ".jsonl" {
					// Watch new directories as they appear
					if event.Has(fsnotify.Create) {
						if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
							_ = fsw.Add(event.Name)
						}
					}
					continue
				}
				if timer != nil {
					timer.Stop()
				}
				timer = time.AfterFunc(debounce, func() {
					snap := w.collector.Refresh()
					w.onChange(snap)
				})
			case _, ok := <-fsw.Errors:
				if !ok {
					return
				}
			case <-w.done:
				return
			}
		}
	}()

	return nil
}

func (w *Watcher) Stop() {
	close(w.done)
}
