package llm

import (
	"sync"
	"time"
)

// budget counts calls and cost of the current local day, in memory.
type budget struct {
	mu       sync.Mutex
	day      string
	calls    int
	costUSD  float64
	maxCalls int
	maxCost  float64
	now      func() time.Time
}

func newBudget(cfg Config) *budget {
	return &budget{maxCalls: cfg.MaxCallsPerDay, maxCost: cfg.MaxCostUSDPerDay, now: cfg.now}
}

func (b *budget) rollLocked() {
	if day := b.now().Format("2006-01-02"); day != b.day {
		b.day, b.calls, b.costUSD = day, 0, 0
	}
}

// reserve counts one call, or returns ErrBudget when a cap is reached.
func (b *budget) reserve() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollLocked()
	if (b.maxCalls > 0 && b.calls >= b.maxCalls) || (b.maxCost > 0 && b.costUSD >= b.maxCost) {
		return ErrBudget
	}
	b.calls++
	return nil
}

// release gives back a reservation of a call that was never sent.
func (b *budget) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollLocked()
	if b.calls > 0 {
		b.calls--
	}
}

func (b *budget) addCost(usd float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollLocked()
	b.costUSD += usd
}

func (b *budget) snapshot() (calls int, costUSD float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollLocked()
	return b.calls, b.costUSD
}
