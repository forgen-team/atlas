package llm

import "strings"

// Price is USD per million tokens.
type Price struct {
	Input, Output, CacheRead float64
}

// defaultPrices [추정 — DESIGN §6.5, 2026-11 기준 1st-party API 가격 가정]. Not
// verified against a price sheet: override via Config.Prices. Cache-creation
// tokens are billed here as plain input (the real surcharge is not modelled).
var defaultPrices = map[string]Price{
	"opus":   {Input: 4, Output: 20, CacheRead: 0.20},
	"sonnet": {Input: 2, Output: 10, CacheRead: 0.10},
	"haiku":  {Input: 0.10, Output: 0.50, CacheRead: 0.01},
}

// priceFor finds the price of model: exact override, family override, then
// the default table. Unknown models cost 0.
func (c Config) priceFor(model string) Price {
	if p, ok := c.Prices[model]; ok {
		return p
	}
	lower := strings.ToLower(model)
	for _, family := range []string{"opus", "sonnet", "haiku"} {
		if !strings.Contains(lower, family) {
			continue
		}
		if p, ok := c.Prices[family]; ok {
			return p
		}
		return defaultPrices[family]
	}
	return Price{}
}

// cost is the API-equivalent USD cost of one call.
func (c Config) cost(model string, in, out, cacheRead int) float64 {
	p := c.priceFor(model)
	return (float64(in)*p.Input + float64(out)*p.Output + float64(cacheRead)*p.CacheRead) / 1e6
}
