package stats

import "time"

type UsageEntry struct {
	Model           string
	Timestamp       time.Time
	InputTokens     int64
	OutputTokens    int64
	CacheWriteTokens int64
	CacheReadTokens  int64
	SessionFile     string
}

type TokenTotals struct {
	Input      int64
	Output     int64
	CacheWrite int64
	CacheRead  int64
}

func (t *TokenTotals) Add(e UsageEntry) {
	t.Input += e.InputTokens
	t.Output += e.OutputTokens
	t.CacheWrite += e.CacheWriteTokens
	t.CacheRead += e.CacheReadTokens
}

func (t TokenTotals) CostWith(p ModelPricing) float64 {
	return Cost(p, t.Input, t.Output, t.CacheWrite, t.CacheRead)
}

func (t TokenTotals) CO2With(p ModelPricing) float64 {
	return CO2Grams(p, t.Input, t.Output, t.CacheWrite)
}

func (t TokenTotals) CacheHitRatio() float64 {
	total := t.Input + t.CacheRead
	if total == 0 {
		return 0
	}
	return float64(t.CacheRead) / float64(total)
}

type RequestCost struct {
	Cost      float64
	Timestamp time.Time
	Model     string
}

type WorkPackageRequest struct {
	Cost       float64
	Model      string
	Input      int64
	Output     int64
	CacheWrite int64
	CacheRead  int64
	Timestamp  time.Time
}

type WorkPackage struct {
	Prompt      string
	Cost        float64
	Requests    int
	Details     []WorkPackageRequest
	StartedAt   time.Time
	FinishedAt  time.Time
	SessionFile string
}

type Snapshot struct {
	Today          TokenTotals
	TodayCost      float64
	TodayCO2       float64
	Session        TokenTotals
	SessionCost    float64
	SessionFile    string
	ContextFill    float64
	ModelBreakdown map[string]TokenTotals
	CacheHitRatio  float64
	RecentCosts    []RequestCost
	WorkPackages   []WorkPackage
	UpdatedAt      time.Time
}
