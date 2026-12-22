package wfm

import (
	"math"
	"slices"
)

// demand is the forecast of one week: per planning group, day and grid slot
// the offered contacts, their handle time and the agents Erlang C asks for.
type demand struct {
	offered  [][numDays][slotsPerDay]float64
	aht      [][numDays][slotsPerDay]float64
	required [][numDays][slotsPerDay]int
	// vqDay is the offered volume per virtual queue and day.
	vqDay [][numDays]float64
}

// gauss is a bell curve of height 1 around center.
func gauss(t, center, sigma float64) float64 {
	z := (t - center) / sigma
	return math.Exp(-0.5 * z * z)
}

// intradayWeight is the relative volume of the interval that starts at the
// given minute. Live channels have a broad daytime swell with two peaks on
// top, the higher one at 09:30 and the lower one at 14:30, and a dip over
// lunch. Written work arrives far more evenly, because customers also write
// when the lines are closed and the inbox is worked off during the day.
func intradayWeight(minute int, written bool) float64 {
	t := float64(minute)
	swell := gauss(t, 720, 170)
	if written {
		return 0.35 + 0.65*swell
	}
	return 0.06 + 0.45*swell + 0.8*gauss(t, 570, 55) + 0.6*gauss(t, 878, 65)
}

// covers reports whether the incident is in effect at that time.
func (in *IncidentPreset) covers(day, minute int) bool {
	if len(in.Days) > 0 && !slices.Contains(in.Days, Days[day]) {
		return false
	}
	if in.StartMin == 0 && in.EndMin == 0 {
		return true
	}
	return minute >= in.StartMin && minute < in.EndMin
}

// uplift returns the factor the active incidents put on the volume of a
// queue. The percentages of all matching impacts add up.
func (m *Model) uplift(q *VirtualQueue, day, minute int) float64 {
	pct := 0.0
	for i := range m.Incidents {
		in := &m.Incidents[i]
		if !in.Active || !in.covers(day, minute) {
			continue
		}
		for _, imp := range in.Impacts {
			if imp.TargetType == TargetVirtualQueue && imp.TargetID == q.ID ||
				imp.TargetType == TargetPlanningGroup && imp.TargetID == q.PlanningGroupID {
				pct += imp.VolumePct
			}
		}
	}
	return math.Max(0, 1+pct/100)
}

// forecast builds the demand of a week. Every week has the same baseline;
// what differs between weeks is the shift rotation, not the forecast.
func (m *Model) forecast() demand {
	n := len(m.PlanningGroups)
	d := demand{
		offered:  make([][numDays][slotsPerDay]float64, n),
		aht:      make([][numDays][slotsPerDay]float64, n),
		required: make([][numDays][slotsPerDay]int, n),
		vqDay:    make([][numDays]float64, len(m.VirtualQueues)),
	}
	for qi := range m.VirtualQueues {
		q := &m.VirtualQueues[qi]
		g := m.pgIndex(q.PlanningGroupID)
		if g < 0 {
			continue
		}
		for day := range numDays {
			factor := weekdayFactor[day]
			if day == saturday {
				factor = q.SaturdayFactor
			}
			open, closed := openWindow(day)
			var total float64
			for minute := open; minute < closed; minute += IntervalMin {
				total += intradayWeight(minute, q.WrittenOnly())
			}
			if total == 0 || factor <= 0 || q.DailyVolume <= 0 {
				continue
			}
			for minute := open; minute < closed; minute += IntervalMin {
				share := intradayWeight(minute, q.WrittenOnly()) / total
				v := q.DailyVolume * factor * share * m.uplift(q, day, minute)
				slot := slotOf(minute)
				d.offered[g][day][slot] += v
				d.aht[g][day][slot] += v * float64(q.AHTSec)
				d.vqDay[qi][day] += v
			}
		}
	}
	for g := range m.PlanningGroups {
		pg := &m.PlanningGroups[g]
		for day := range numDays {
			for slot := range slotsPerDay {
				v := d.offered[g][day][slot]
				if v <= 0 {
					d.aht[g][day][slot] = m.meanAHT(pg)
					continue
				}
				d.aht[g][day][slot] /= v
				d.required[g][day][slot] = RequiredNetAgents(v, d.aht[g][day][slot], intervalSec,
					pg.ServiceLevelPct/100, float64(pg.ServiceLevelSec), pg.MaxOccupancyPct/100)
			}
		}
	}
	return d
}

// meanAHT is the plain average handle time of the queues of a group, used
// for intervals without volume.
func (m *Model) meanAHT(pg *PlanningGroup) float64 {
	var sum float64
	var n int
	for _, id := range pg.VirtualQueues {
		if i := m.vqIndex(id); i >= 0 {
			sum += float64(m.VirtualQueues[i].AHTSec)
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}
