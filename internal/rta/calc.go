package rta

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

// CalculateMetrics computes Adherence % and Conformance % from duration totals.
//
// Formulas:
//   - Adherence %   = (scheduled - out_of_adherence - excused) / (scheduled - excused) * 100
//   - Conformance % = actual_productive / scheduled_productive * 100 (may exceed 100%)
//
// outOfAdherenceSec is the unexcused out-of-adherence duration within scheduledSec.
// excusedSec is the excused duration removed from both numerator and denominator.
func CalculateMetrics(
	scheduledSec int64,
	outOfAdherenceSec int64,
	excusedSec int64,
	scheduledProductiveSec int64,
	actualProductiveSec int64,
) Metrics {
	m := Metrics{
		ScheduledSec:           scheduledSec,
		OutOfAdherenceSec:      outOfAdherenceSec,
		ExcusedSec:             excusedSec,
		ScheduledProductiveSec: scheduledProductiveSec,
		ActualProductiveSec:    actualProductiveSec,
	}

	denom := scheduledSec - excusedSec
	if denom <= 0 {
		m.AdherencePct = 100.0
	} else {
		numer := scheduledSec - outOfAdherenceSec - excusedSec
		if numer < 0 {
			numer = 0
		}
		if numer > denom {
			numer = denom
		}
		m.AdherencePct = (float64(numer) / float64(denom)) * 100.0
	}

	if scheduledProductiveSec > 0 {
		// Conformance is intentionally uncapped and may exceed 100%.
		m.ConformancePct = (float64(actualProductiveSec) / float64(scheduledProductiveSec)) * 100.0
	}

	return m
}

// PseudonymizeID returns a deterministic, privacy-safe identifier for an agent.
func PseudonymizeID(agentID string) string {
	sum := sha256.Sum256([]byte("hotline-rta-anon:" + agentID))
	return "anon-" + hex.EncodeToString(sum[:4])
}

// PseudonymizeName returns a deterministic, privacy-safe display name for an agent.
func PseudonymizeName(agentID string) string {
	sum := sha256.Sum256([]byte("hotline-rta-anon:" + agentID))
	return fmt.Sprintf("Agent %s", hex.EncodeToString(sum[:3]))
}

type alignedInterval struct {
	start          time.Time
	end            time.Time
	planned        wfm.ActivityKind
	actualPresence api.Presence
	actualRouting  api.RoutingStatus
	writtenQueue   bool
}

// intersectTimelines sweeps all planned and actual slice boundaries within
// [windowStart, windowEnd] and returns contiguous, non-overlapping intervals.
func intersectTimelines(
	planned []PlannedSlice,
	actual []ActualSlice,
	windowStart, windowEnd time.Time,
) []alignedInterval {
	if !windowEnd.After(windowStart) {
		return nil
	}

	points := make([]time.Time, 0, 2+2*len(planned)+2*len(actual))
	points = append(points, windowStart, windowEnd)

	for _, p := range planned {
		if p.End.After(windowStart) && p.Start.Before(windowEnd) {
			points = append(points, clampTime(p.Start, windowStart, windowEnd))
			points = append(points, clampTime(p.End, windowStart, windowEnd))
		}
	}
	for _, a := range actual {
		if a.End.After(windowStart) && a.Start.Before(windowEnd) {
			points = append(points, clampTime(a.Start, windowStart, windowEnd))
			points = append(points, clampTime(a.End, windowStart, windowEnd))
		}
	}

	sort.Slice(points, func(i, j int) bool {
		return points[i].Before(points[j])
	})

	// Deduplicate timestamps.
	uniq := points[:0]
	for _, t := range points {
		if len(uniq) == 0 || !t.Equal(uniq[len(uniq)-1]) {
			uniq = append(uniq, t)
		}
	}

	out := make([]alignedInterval, 0, len(uniq)-1)
	for i := 0; i < len(uniq)-1; i++ {
		s, e := uniq[i], uniq[i+1]
		if !e.After(s) {
			continue
		}
		iv := alignedInterval{
			start:          s,
			end:            e,
			actualPresence: api.PresenceOffline,
			actualRouting:  api.RoutingOffQueue,
		}
		for _, p := range planned {
			if !p.Start.After(s) && !p.End.Before(e) {
				iv.planned = p.Activity
				break
			}
		}
		for _, a := range actual {
			if !a.Start.After(s) && !a.End.Before(e) {
				iv.actualPresence = a.Presence
				iv.actualRouting = a.Routing
				iv.writtenQueue = a.WrittenQueue
				break
			}
		}
		out = append(out, iv)
	}
	return out
}

func clampTime(t, minT, maxT time.Time) time.Time {
	if t.Before(minT) {
		return minT
	}
	if t.After(maxT) {
		return maxT
	}
	return t
}

func computeAuditHash(r AuditRecord) string {
	payload := fmt.Sprintf("%d|%s|%s|%s|%s|%s|%s|%s|%s",
		r.Seq,
		r.Timestamp.UTC().Format(time.RFC3339Nano),
		r.Action,
		r.Actor,
		r.TargetID,
		r.AgentID,
		r.ReasonCode,
		r.Note,
		r.PrevHash,
	)
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func makeExceptionID(agentID string, start, end time.Time, severity Severity) string {
	raw := fmt.Sprintf("%s|%d|%d|%s", agentID, start.UTC().Unix(), end.UTC().Unix(), severity)
	sum := sha256.Sum256([]byte(raw))
	return "exc-" + hex.EncodeToString(sum[:6])
}
