package acd

import (
	"math"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

// AgingConfig defines priority aging parameters for a queue.
type AgingConfig struct {
	EverySec int
	Step     int
	Max      int
}

// EffectivePriority calculates the aged priority using:
//
//	effective_priority = base_priority + min(aging.max, floor(wait_sec/aging.every_sec)*aging.step)
func EffectivePriority(basePriority int, waitSec float64, aging AgingConfig) int {
	if waitSec < 0 {
		waitSec = 0
	}
	if aging.EverySec <= 0 || aging.Step <= 0 || aging.Max <= 0 {
		return basePriority
	}
	steps := int(math.Floor(waitSec / float64(aging.EverySec)))
	bonus := steps * aging.Step
	if bonus > aging.Max {
		bonus = aging.Max
	}
	return basePriority + bonus
}

// InteractionScore computes the routing priority score for an interaction:
//
//	effective_priority = base_priority + min(aging.max, floor(wait_sec/aging.every_sec)*aging.step)
//	score = wait_sec/60 + effective_priority
func InteractionScore(basePriority int, waitSec float64, aging AgingConfig) float64 {
	if waitSec < 0 {
		waitSec = 0
	}
	eff := EffectivePriority(basePriority, waitSec, aging)
	return waitSec/60.0 + float64(eff)
}

// interactionBefore reports whether a should be routed before b given their
// computed scores at the same instant. Ties break by earlier EnqueuedAt, then
// deterministic ID ascending.
func interactionBefore(a *api.Interaction, scoreA float64, b *api.Interaction, scoreB float64) bool {
	const eps = 1e-9
	if math.Abs(scoreA-scoreB) > eps {
		return scoreA > scoreB
	}
	if !a.EnqueuedAt.Equal(b.EnqueuedAt) {
		return a.EnqueuedAt.Before(b.EnqueuedAt)
	}
	return a.ID < b.ID
}

// idleDuration returns how long an agent has been idle since their last ACD
// interaction ended. A zero LastACDEnd is treated as maximally idle.
func idleDuration(a *api.Agent, now time.Time) time.Duration {
	if a.LastACDEnd.IsZero() {
		return time.Duration(math.MaxInt64 / 2)
	}
	if now.Before(a.LastACDEnd) {
		return 0
	}
	return now.Sub(a.LastACDEnd)
}

// agentIdleBefore reports whether a has been idle strictly longer than b,
// breaking ties deterministically by Agent.ID ascending.
func agentIdleBefore(a, b *api.Agent, now time.Time) bool {
	ia := idleDuration(a, now)
	ib := idleDuration(b, now)
	if ia != ib {
		return ia > ib
	}
	return a.ID < b.ID
}
