package stats

type ModelPricing struct {
	InputPerMTok      float64
	OutputPerMTok     float64
	CacheWritePerMTok float64
	CacheReadPerMTok  float64
	CO2InputPerMTok   float64
	CO2OutputPerMTok  float64
}

// CO2 factors in gCO2e/MTok from Jegham et al. 2025 (arxiv 2505.09598)
// Cache reads excluded — negligible energy consumption
var Pricing = map[string]ModelPricing{
	"claude-opus-4-7":           {5.0, 25.0, 1.25, 0.50, 500, 3000},
	"claude-opus-4-6":           {5.0, 25.0, 1.25, 0.50, 500, 3000},
	"claude-sonnet-4-6":         {3.0, 15.0, 0.75, 0.30, 190, 1140},
	"claude-haiku-4-5-20251001": {1.0, 5.0, 0.25, 0.10, 95, 570},
}

func LookupPricing(model string) ModelPricing {
	if p, ok := Pricing[model]; ok {
		return p
	}
	// Default to opus pricing as a safe fallback
	return Pricing["claude-opus-4-6"]
}

func Cost(p ModelPricing, input, output, cacheWrite, cacheRead int64) float64 {
	return float64(input)/1e6*p.InputPerMTok +
		float64(output)/1e6*p.OutputPerMTok +
		float64(cacheWrite)/1e6*p.CacheWritePerMTok +
		float64(cacheRead)/1e6*p.CacheReadPerMTok
}

func CO2Grams(p ModelPricing, input, output, cacheWrite int64) float64 {
	return float64(input+cacheWrite)/1e6*p.CO2InputPerMTok +
		float64(output)/1e6*p.CO2OutputPerMTok
}
