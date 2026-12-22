package wfm

import "math"

// erlangB returns the blocking probability of the Erlang B formula for a
// traffic of a erlangs offered to n agents. It uses the recursion
//
//	B(0) = 1,  B(k) = a·B(k-1) / (k + a·B(k-1))
//
// which works on ratios only: no factorial and no power is ever formed, so
// it neither overflows nor loses precision at hundreds of erlangs.
func erlangB(n int, a float64) float64 {
	b := 1.0
	for k := 1; k <= n; k++ {
		b = a * b / (float64(k) + a*b)
	}
	return b
}

// erlangCFromB turns a blocking probability into the Erlang C probability
// of waiting. It needs a < n.
func erlangCFromB(n int, a, b float64) float64 {
	c := float64(n) * b / (float64(n) - a*(1-b))
	return math.Min(1, math.Max(0, c))
}

// Traffic returns the offered load in erlangs: contacts per interval times
// handle time, divided by the length of the interval.
func Traffic(offered, ahtSec, intervalSec float64) float64 {
	if offered <= 0 || ahtSec <= 0 || intervalSec <= 0 || math.IsNaN(offered+ahtSec+intervalSec) {
		return 0
	}
	return offered * ahtSec / intervalSec
}

// ProbabilityOfWait returns the Erlang C probability that a contact has to
// wait, for a traffic of trafficErlangs offered to agents.
//
// Without traffic nobody waits and the result is 0. Without agents, or when
// the traffic reaches the number of agents, the queue grows without bound
// and the result is 1.
func ProbabilityOfWait(agents int, trafficErlangs float64) float64 {
	if trafficErlangs <= 0 || math.IsNaN(trafficErlangs) {
		return 0
	}
	if agents <= 0 || trafficErlangs >= float64(agents) {
		return 1
	}
	return erlangCFromB(agents, trafficErlangs, erlangB(agents, trafficErlangs))
}

// ServiceLevel returns the share (0 to 1) of contacts answered within
// targetSec, for offered contacts per interval of intervalSec seconds with
// an average handle time of ahtSec, served by agents.
//
// It is 1 without volume and 0 when the agents cannot carry the traffic.
func ServiceLevel(agents int, offered, ahtSec, intervalSec, targetSec float64) float64 {
	a := Traffic(offered, ahtSec, intervalSec)
	if a <= 0 {
		return 1
	}
	if agents <= 0 || a >= float64(agents) {
		return 0
	}
	return serviceLevel(agents, a, ProbabilityOfWait(agents, a), ahtSec, targetSec)
}

func serviceLevel(n int, a, pw, ahtSec, targetSec float64) float64 {
	sl := 1 - pw*math.Exp(-(float64(n)-a)*math.Max(0, targetSec)/ahtSec)
	return math.Min(1, math.Max(0, sl))
}

// ASA returns the average speed of answer in seconds. It is 0 without
// volume and +Inf when the agents cannot carry the traffic; callers that
// serialise the value have to cap it first.
func ASA(agents int, offered, ahtSec, intervalSec float64) float64 {
	a := Traffic(offered, ahtSec, intervalSec)
	if a <= 0 {
		return 0
	}
	if agents <= 0 || a >= float64(agents) {
		return math.Inf(1)
	}
	return ProbabilityOfWait(agents, a) * ahtSec / (float64(agents) - a)
}

// Occupancy returns the share (0 to 1) of their time agents spend on
// contacts. It is capped at 1 when the traffic exceeds the agents.
func Occupancy(agents int, offered, ahtSec, intervalSec float64) float64 {
	a := Traffic(offered, ahtSec, intervalSec)
	if a <= 0 {
		return 0
	}
	if agents <= 0 {
		return 1
	}
	return math.Min(1, a/float64(agents))
}

// maxServiceLevelTarget keeps RequiredNetAgents finite: Erlang C reaches a
// service level of exactly 1 only with infinitely many agents.
const maxServiceLevelTarget = 0.9999

// RequiredNetAgents returns the smallest number of agents on the queue that
// answers the share slTarget (0 to 1) of the contacts within targetSec and
// keeps the occupancy at or below maxOcc (0 to 1; 0 or more than 1 switches
// the cap off). Shrinkage is not included, see [RequiredGrossAgents].
//
// It returns 0 without volume.
func RequiredNetAgents(offered, ahtSec, intervalSec, slTarget, targetSec, maxOcc float64) int {
	a := Traffic(offered, ahtSec, intervalSec)
	if a <= 0 {
		return 0
	}
	slTarget = math.Min(maxServiceLevelTarget, math.Max(0, slTarget))
	if maxOcc <= 0 || maxOcc > 1 {
		maxOcc = 1
	}
	// The queue is only stable with more agents than erlangs; the cap on
	// occupancy may ask for more.
	least := max(int(math.Floor(a))+1, int(math.Ceil(a/maxOcc-1e-9)))
	// Above a + 10·sqrt(a) + 50 agents nobody waits to any precision a
	// float64 can show, so the loop always ends before the bound.
	bound := least + int(10*math.Sqrt(a)) + 50
	b := 1.0
	for n := 1; n <= bound; n++ {
		b = a * b / (float64(n) + a*b)
		if n < least {
			continue
		}
		if serviceLevel(n, a, erlangCFromB(n, a, b), ahtSec, targetSec) >= slTarget {
			return n
		}
	}
	return bound
}

// RequiredGrossAgents adds shrinkage to a net requirement: the number of
// agents that have to be scheduled so that net of them are on the queue
// when shrinkagePct percent of the paid time is spent elsewhere.
func RequiredGrossAgents(net int, shrinkagePct float64) int {
	if net <= 0 {
		return 0
	}
	if math.IsNaN(shrinkagePct) || shrinkagePct <= 0 {
		return net
	}
	shrinkagePct = math.Min(shrinkagePct, 95)
	return int(math.Ceil(float64(net)/(1-shrinkagePct/100) - 1e-9))
}
