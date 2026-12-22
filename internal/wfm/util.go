package wfm

import (
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strings"
)

// The planning grid: 15-minute intervals from 07:00 to 19:00.
const (
	// IntervalMin is the length of a planning interval in minutes.
	IntervalMin = 15
	// MaxWeekOffset is the last week [Store] plans; weeks count from 0.
	MaxWeekOffset = 3

	intervalSec = IntervalMin * 60
	gridStart   = 7 * 60
	gridEnd     = 19 * 60
	slotsPerDay = (gridEnd - gridStart) / IntervalMin
	numDays     = 6
	saturday    = 5
	minutesDay  = 24 * 60
)

// Days lists the days of a planning week in order.
var Days = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

// weekdayFactor scales the daily volume from Monday to Friday. Saturday has
// its own factor per virtual queue.
var weekdayFactor = [numDays]float64{1.22, 1.05, 0.98, 0.96, 0.90, 0}

// openWindow returns the opening hours of a day in minutes after midnight.
func openWindow(day int) (start, end int) {
	if day == saturday {
		return 8 * 60, 13 * 60
	}
	return gridStart, gridEnd
}

// dayIndex returns the position of a day name in Days, or -1.
func dayIndex(day string) int {
	return slices.Index(Days, strings.ToLower(strings.TrimSpace(day)))
}

// slotOf returns the grid slot that contains the minute.
func slotOf(minute int) int { return (minute - gridStart) / IntervalMin }

// minuteOf returns the first minute of a grid slot.
func minuteOf(slot int) int { return gridStart + slot*IntervalMin }

// clock formats minutes after midnight as "HH:MM".
func clock(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

// parseClock reads "HH:MM" into minutes after midnight.
func parseClock(s string) (int, error) {
	var h, m int
	if len(s) != 5 || s[2] != ':' {
		return 0, fmt.Errorf("%w: time %q: want HH:MM", ErrInvalid, s)
	}
	if _, err := fmt.Sscanf(s, "%02d:%02d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, fmt.Errorf("%w: time %q: want HH:MM", ErrInvalid, s)
	}
	return h*60 + m, nil
}

// mustClock is parseClock for the constants of the catalog.
func mustClock(s string) int {
	m, err := parseClock(s)
	if err != nil {
		panic(err)
	}
	return m
}

// floorMod is the remainder that is never negative, so rotations also work
// for weeks before week 0.
func floorMod(a, n int) int {
	if n <= 0 {
		return 0
	}
	return ((a % n) + n) % n
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func filter[T any](in []T, keep func(T) bool) []T {
	out := make([]T, 0, len(in))
	for _, v := range in {
		if keep(v) {
			out = append(out, v)
		}
	}
	return out
}

// hash01 maps the parts to a number in [0, 1). It stands in for a random
// draw wherever the result has to be the same on every call.
func hash01(parts ...string) float64 {
	h := fnv.New64a()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	// A few rounds of mixing: FNV alone leaves similar inputs close together.
	x := h.Sum64()
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	x *= 0xc4ceb9fe1a85ec53
	x ^= x >> 33
	return float64(x>>11) / float64(1<<53)
}
