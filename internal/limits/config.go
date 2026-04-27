package limits

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type Config struct {
	OrgUUID         string `json:"org_uuid"`
	SessionKey      string `json:"session_key"`
	Cookie          string `json:"cookie"`
	WebMonitorIndex *int   `json:"web_monitor_index,omitempty"`
}

func LoadConfig() Config {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}
	}
	path := filepath.Join(home, ".claude", "klaus-config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}
	}
	var cfg Config
	_ = json.Unmarshal(data, &cfg)
	return cfg
}
