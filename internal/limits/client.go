package limits

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/reinschjan/klaus-performance-indicators/internal/browser"
)

const cacheTTL = 30 * time.Second

type Client struct {
	OrgUUID        string
	fallbackCookie string
	useBrowser     bool
	httpClient     *http.Client
	logger         *log.Logger
	mu             sync.Mutex
	cached         Limits
	cacheExpiry    time.Time
}

func NewClient(cfg Config) *Client {
	fallback := cfg.Cookie
	if fallback == "" && cfg.SessionKey != "" {
		fallback = fmt.Sprintf("sessionKey=%s", cfg.SessionKey)
	}

	var logger *log.Logger
	home, err := os.UserHomeDir()
	if err == nil {
		logPath := filepath.Join(home, ".claude", "klaus-debug.log")
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err == nil {
			logger = log.New(f, "[limits] ", log.LstdFlags)
		}
	}
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	return &Client{
		OrgUUID:        cfg.OrgUUID,
		fallbackCookie: fallback,
		useBrowser:     true,
		httpClient:     &http.Client{Timeout: 10 * time.Second},
		logger:         logger,
	}
}

func (c *Client) Configured() bool {
	return c.OrgUUID != ""
}

func (c *Client) cookies() string {
	if c.useBrowser {
		cookie, err := browser.ReadClaudeCookies()
		if err != nil {
			c.logger.Printf("browser cookies failed: %v, using fallback", err)
			return c.fallbackCookie
		}
		c.logger.Printf("read %d bytes of cookies from Brave", len(cookie))
		return cookie
	}
	return c.fallbackCookie
}

func (c *Client) Fetch() Limits {
	if !c.Configured() {
		return Limits{Error: "not configured", FetchedAt: time.Now()}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if time.Now().Before(c.cacheExpiry) {
		return c.cached
	}

	result := c.fetch()
	c.cached = result
	c.cacheExpiry = time.Now().Add(cacheTTL)
	return result
}

func (c *Client) fetch() Limits {
	url := fmt.Sprintf("https://claude.ai/api/organizations/%s/usage", c.OrgUUID)
	c.logger.Printf("GET %s", url)

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		c.logger.Printf("request build error: %v", err)
		return Limits{Error: err.Error(), FetchedAt: time.Now()}
	}

	cookie := c.cookies()
	if cookie == "" {
		c.logger.Printf("no cookies available")
		return Limits{Error: "no cookies available", FetchedAt: time.Now()}
	}

	req.Header.Set("Cookie", cookie)
	req.Header.Set("accept", "*/*")
	req.Header.Set("content-type", "application/json")
	req.Header.Set("anthropic-client-platform", "web_claude_ai")
	req.Header.Set("anthropic-client-version", "1.0.0")
	req.Header.Set("user-agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.logger.Printf("request error: %v", err)
		return Limits{Error: err.Error(), FetchedAt: time.Now()}
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	c.logger.Printf("status=%d", resp.StatusCode)

	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return Limits{Error: "session expired", FetchedAt: time.Now()}
	}
	if resp.StatusCode != 200 {
		return Limits{Error: fmt.Sprintf("HTTP %d", resp.StatusCode), FetchedAt: time.Now()}
	}

	var usage UsageResponse
	if err := json.Unmarshal(body, &usage); err != nil {
		c.logger.Printf("decode error: %v", err)
		return Limits{Error: err.Error(), FetchedAt: time.Now()}
	}

	c.logger.Printf("parsed: five_hour=%+v seven_day=%+v extra=%+v", usage.FiveHour, usage.SevenDay, usage.ExtraUsage)

	result := Limits{FetchedAt: time.Now()}

	if usage.FiveHour != nil {
		resetsAt, _ := time.Parse(time.RFC3339, usage.FiveHour.ResetsAt)
		result.FiveHour = &WindowLimit{
			Utilization: usage.FiveHour.Utilization,
			ResetsAt:    resetsAt,
		}
	}

	if usage.SevenDay != nil {
		resetsAt, _ := time.Parse(time.RFC3339, usage.SevenDay.ResetsAt)
		result.SevenDay = &WindowLimit{
			Utilization: usage.SevenDay.Utilization,
			ResetsAt:    resetsAt,
		}
	}

	if usage.ExtraUsage != nil && usage.ExtraUsage.IsEnabled {
		result.ExtraUsage = &ExtraLimit{
			MonthlyLimit: usage.ExtraUsage.MonthlyLimit,
			UsedCredits:  usage.ExtraUsage.UsedCredits,
			Utilization:  usage.ExtraUsage.Utilization,
			Currency:     usage.ExtraUsage.Currency,
		}
	}

	return result
}
