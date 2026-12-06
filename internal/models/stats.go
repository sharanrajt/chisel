package models

import (
	"fmt"
	"os"
	"strconv"
	"sync"
)

// GlobalModelStats tracks total cost and calls across models in a thread-safe way.
type GlobalModelStats struct {
	mu        sync.Mutex
	cost      float64
	nCalls    int
	CostLimit float64
	CallLimit int
}

var GlobalStats = newGlobalModelStats()

func newGlobalModelStats() *GlobalModelStats {
	costLimit, _ := strconv.ParseFloat(os.Getenv("CHISEL_GLOBAL_COST_LIMIT"), 64)
	callLimit, _ := strconv.Atoi(os.Getenv("CHISEL_GLOBAL_CALL_LIMIT"))
	return &GlobalModelStats{
		CostLimit: costLimit,
		CallLimit: callLimit,
	}
}

func (g *GlobalModelStats) Add(cost float64) error {
	g.mu.Lock()
	g.cost += cost
	g.nCalls++
	totalCost := g.cost
	totalCalls := g.nCalls
	g.mu.Unlock()

	if (g.CostLimit > 0 && g.CostLimit < totalCost) || (g.CallLimit > 0 && g.CallLimit < totalCalls+1) {
		return fmt.Errorf("global cost/call limit exceeded: %.4f / %d", totalCost, totalCalls)
	}
	return nil
}

func (g *GlobalModelStats) Cost() float64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cost
}

func (g *GlobalModelStats) NCalls() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.nCalls
}
