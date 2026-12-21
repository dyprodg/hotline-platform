package kpi

import (
	"math"
	"time"
)

// ErlangC returns the probability that a contact has to wait, for a
// traffic of a erlangs offered to n agents. It uses the numerically stable
// recursion over the Erlang B formula.
func ErlangC(a float64, n int) float64 {
	if n <= 0 || a <= 0 {
		return 1
	}
	if a >= float64(n) {
		return 1
	}
	b := 1.0
	for k := 1; k <= n; k++ {
		b = a * b / (float64(k) + a*b)
	}
	return float64(n) * b / (float64(n) - a*(1-b))
}

// ErlangServiceLevel returns the share of contacts answered within t,
// for traffic a, n agents and average handle time aht.
func ErlangServiceLevel(a float64, n int, aht, t time.Duration) float64 {
	if float64(n) <= a {
		return 0
	}
	return 1 - ErlangC(a, n)*math.Exp(-(float64(n)-a)*t.Seconds()/aht.Seconds())
}

// RequiredAgents returns the smallest number of agents that reaches the
// target service level, for contacts per hour and handle time aht. It
// ignores shrinkage (breaks, absences), which planners add on top.
func RequiredAgents(perHour float64, aht time.Duration, target float64, t time.Duration) int {
	a := perHour * aht.Hours()
	if a <= 0 {
		return 0
	}
	for n := int(math.Ceil(a)); n < int(a)+1000; n++ {
		if ErlangServiceLevel(a, n, aht, t) >= target {
			return n
		}
	}
	return -1
}
