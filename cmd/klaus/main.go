package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/reinschjan/klaus-performance-indicators/internal/display"
	"github.com/reinschjan/klaus-performance-indicators/internal/hookstate"
	"github.com/reinschjan/klaus-performance-indicators/internal/limits"
	"github.com/reinschjan/klaus-performance-indicators/internal/web"
	"github.com/reinschjan/klaus-performance-indicators/pkg/stats"
)

const (
	hookPort    = "8420"
	hookCommand = "curl -s -X POST http://127.0.0.1:" + hookPort + "/api/hook -H 'Content-Type: application/json' -d @-"
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	if len(os.Args) > 1 && os.Args[1] == "--install-hooks" {
		if err := installHooks(home); err != nil {
			fmt.Fprintf(os.Stderr, "error installing hooks: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Klaus hooks installed in ~/.claude/settings.json")
		return
	}

	rootDir := filepath.Join(home, ".claude", "projects")

	collector := stats.NewCollector(rootDir)
	collector.Refresh()

	historicalCollector := stats.NewHistoricalCollector(rootDir)

	cfg := limits.LoadConfig()
	limitsClient := limits.NewClient(cfg)

	hookStore := hookstate.New()

	if hooksConfigured(home) {
		fmt.Println("Klaus hooks: configured")
	} else {
		fmt.Println("Klaus hooks: not configured — run `./klaus --install-hooks` to enable instant waiting detection")
	}

	webSrv := web.NewServer(collector, historicalCollector, limitsClient, hookStore)
	if err := webSrv.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "web server error: %v\n", err)
		os.Exit(1)
	}
	browserCmd := openBrowserApp(webSrv.Addr(), cfg)

	watcher := stats.NewWatcher(collector, func(_ stats.Snapshot) {
		webSrv.BroadcastSnapshot()
	})
	if err := watcher.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "watcher error: %v\n", err)
	}
	defer watcher.Stop()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit

	closeBrowserWindow(webSrv.Addr(), browserCmd)
}

func hooksConfigured(home string) bool {
	settings := readSettings(home)
	hooks, _ := settings["hooks"].(map[string]interface{})
	if hooks == nil {
		return false
	}
	for _, key := range []string{"Notification", "PermissionRequest", "UserPromptSubmit"} {
		entries, _ := hooks[key].([]interface{})
		found := false
		for _, e := range entries {
			entry, _ := e.(map[string]interface{})
			innerHooks, _ := entry["hooks"].([]interface{})
			for _, ih := range innerHooks {
				h, _ := ih.(map[string]interface{})
				if cmd, _ := h["command"].(string); cmd == hookCommand {
					found = true
				}
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func installHooks(home string) error {
	settings := readSettings(home)

	hooks, _ := settings["hooks"].(map[string]interface{})
	if hooks == nil {
		hooks = make(map[string]interface{})
		settings["hooks"] = hooks
	}

	hookEntry := map[string]interface{}{
		"hooks": []interface{}{
			map[string]interface{}{
				"type":    "command",
				"command": hookCommand,
			},
		},
	}

	for _, event := range []string{"Notification", "PermissionRequest", "UserPromptSubmit"} {
		entries, _ := hooks[event].([]interface{})
		// check if already present
		alreadyPresent := false
		for _, e := range entries {
			entry, _ := e.(map[string]interface{})
			innerHooks, _ := entry["hooks"].([]interface{})
			for _, ih := range innerHooks {
				h, _ := ih.(map[string]interface{})
				if cmd, _ := h["command"].(string); cmd == hookCommand {
					alreadyPresent = true
				}
			}
		}
		if !alreadyPresent {
			hooks[event] = append(entries, hookEntry)
		}
	}

	settingsPath := filepath.Join(home, ".claude", "settings.json")
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(settingsPath, data, 0644)
}

func readSettings(home string) map[string]interface{} {
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return make(map[string]interface{})
	}
	var settings map[string]interface{}
	if err := json.Unmarshal(data, &settings); err != nil {
		return make(map[string]interface{})
	}
	return settings
}

func closeBrowserWindow(addr string, cmd *exec.Cmd) {
	url := "http://" + addr
	apps := []string{"Google Chrome", "Brave Browser", "Chromium"}
	for _, app := range apps {
		script := fmt.Sprintf(`
tell application "%s"
	set wins to every window
	repeat with w in wins
		try
			if URL of active tab of w starts with "%s" then
				close w
				return
			end if
		end try
	end repeat
end tell`, app, url)
		if err := exec.Command("osascript", "-e", script).Run(); err == nil {
			return
		}
	}
	// fallback: kill the process directly if AppleScript found nothing
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Kill()
	}
}

func openBrowserApp(addr string, cfg limits.Config) *exec.Cmd {
	url := "http://" + addr

	browsers := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	}

	var browserPath string
	for _, p := range browsers {
		if _, err := os.Stat(p); err == nil {
			browserPath = p
			break
		}
	}

	if cfg.WebMonitorIndex != nil {
		if b, ok := display.GetDisplayBounds(*cfg.WebMonitorIndex); ok {
			var appName string
			switch browserPath {
			case "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome":
				appName = "Google Chrome"
			case "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser":
				appName = "Brave Browser"
			case "/Applications/Chromium.app/Contents/MacOS/Chromium":
				appName = "Chromium"
			}

			if appName != "" {
				cmd := exec.Command(browserPath, "--app="+url)
				cmd.Start()
				time.Sleep(2 * time.Second)
				script := fmt.Sprintf(`
tell application "%s"
	set bounds of window 1 to {%d, %d, %d, %d}
	activate
end tell
delay 0.5
tell application "System Events"
	tell process "%s"
		set value of attribute "AXFullScreen" of window 1 to true
	end tell
end tell`, appName, b.X, b.Y, b.X+b.W, b.Y+b.H, appName)
				exec.Command("osascript", "-e", script).Start()
				return cmd
			}
		}
	}

	if browserPath != "" {
		cmd := exec.Command(browserPath, "--app="+url)
		cmd.Start()
		return cmd
	}
	exec.Command("open", url).Start()
	return nil
}
