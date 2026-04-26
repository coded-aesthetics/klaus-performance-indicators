package limits

import "time"

type UsageResponse struct {
	FiveHour   *WindowUsage `json:"five_hour"`
	SevenDay   *WindowUsage `json:"seven_day"`
	ExtraUsage *ExtraUsage  `json:"extra_usage"`
}

type WindowUsage struct {
	Utilization float64 `json:"utilization"`
	ResetsAt    string  `json:"resets_at"`
}

type ExtraUsage struct {
	IsEnabled    bool    `json:"is_enabled"`
	MonthlyLimit float64 `json:"monthly_limit"`
	UsedCredits  float64 `json:"used_credits"`
	Utilization  float64 `json:"utilization"`
	Currency     string  `json:"currency"`
}

type Limits struct {
	FiveHour   *WindowLimit
	SevenDay   *WindowLimit
	ExtraUsage *ExtraLimit
	Error      string
	FetchedAt  time.Time
}

type WindowLimit struct {
	Utilization float64
	ResetsAt    time.Time
}

type ExtraLimit struct {
	MonthlyLimit float64
	UsedCredits  float64
	Utilization  float64
	Currency     string
}
