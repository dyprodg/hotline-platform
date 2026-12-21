package kpi

import (
	"slices"
	"time"
)

// Figures are the key figures of one selection, ready for JSON.
type Figures struct {
	Offered      int     `json:"offered"`
	Answered     int     `json:"answered"`
	Abandoned    int     `json:"abandoned"`
	Handled      int     `json:"handled"`
	Transfers    int     `json:"transfers"`
	Overflow     int     `json:"overflow"`
	ServiceLevel float64 `json:"serviceLevel"`
	AbandonRate  float64 `json:"abandonRate"`
	ASAMs        float64 `json:"asaMs"`
	AHTMs        float64 `json:"ahtMs"`
}

// HotlineFigures add what only exists for the hotline as a whole.
type HotlineFigures struct {
	Figures
	Occupancy   float64 `json:"occupancy"`
	Contacts    int     `json:"contacts"`
	FCR         float64 `json:"firstContactResolution"`
	RepeatShare float64 `json:"repeatShare"`
	CSAT        float64 `json:"csat"`
	Surveys     int     `json:"surveys"`
}

// Summary holds the figures of a run: in total, per queue, per local day, and
// per day and queue.
type Summary struct {
	Total  HotlineFigures                `json:"total"`
	Queues map[string]Figures            `json:"queues"`
	Days   map[string]HotlineFigures     `json:"days"`
	ByDay  map[string]map[string]Figures `json:"queuesByDay"`
}

func figures(s QueueStats) Figures {
	return Figures{
		Offered: s.Offered, Answered: s.Answered, Abandoned: s.Abandoned, Handled: s.Handled,
		Transfers: s.Transfers, Overflow: s.FlowOut,
		ServiceLevel: s.ServiceLevel(), AbandonRate: s.AbandonRate(),
		ASAMs: s.ASA().Seconds() * 1000, AHTMs: s.AHT().Seconds() * 1000,
	}
}

// Summary computes the figures. Call Close first, so that agent time is
// complete.
func (a *Aggregator) Summary() Summary {
	day := func(t time.Time) string { return t.In(a.loc).Format(time.DateOnly) }
	hotline := func(keep func(time.Time) bool) HotlineFigures {
		o := Summarize(a.Outcomes, func(o Outcome) bool { return keep(o.At) })
		return HotlineFigures{
			Figures:   figures(a.Totals(func(k Key) bool { return keep(k.Start) })),
			Occupancy: a.AgentTotals(keep).Occupancy(),
			Contacts:  o.Contacts, FCR: o.FCR, RepeatShare: o.RepeatShare, CSAT: o.CSAT, Surveys: o.Surveys,
		}
	}

	out := Summary{
		Total:  hotline(func(time.Time) bool { return true }),
		Queues: map[string]Figures{},
		Days:   map[string]HotlineFigures{},
		ByDay:  map[string]map[string]Figures{},
	}
	for _, q := range a.QueueIDs() {
		out.Queues[q] = figures(a.Totals(func(k Key) bool { return k.Queue == q }))
	}
	var days []string
	for k := range a.Queues {
		if d := day(k.Start); !slices.Contains(days, d) {
			days = append(days, d)
		}
	}
	for _, d := range days {
		out.Days[d] = hotline(func(t time.Time) bool { return day(t) == d })
		out.ByDay[d] = map[string]Figures{}
		for _, q := range a.QueueIDs() {
			out.ByDay[d][q] = figures(a.Totals(func(k Key) bool { return k.Queue == q && day(k.Start) == d }))
		}
	}
	return out
}
