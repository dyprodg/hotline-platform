package wfm

import (
	"math"
	"testing"
)

// erlangCDirect is the textbook formula with explicit sums. It only works
// for small numbers and serves as the reference for the recursion.
func erlangCDirect(n int, a float64) float64 {
	term, sum := 1.0, 0.0
	for k := 0; k < n; k++ {
		sum += term
		term *= a / float64(k+1)
	}
	top := term * float64(n) / (float64(n) - a)
	return top / (sum + top)
}

func TestProbabilityOfWaitMatchesTextbookFormula(t *testing.T) {
	for _, c := range []struct {
		n int
		a float64
	}{{1, 0.5}, {3, 2}, {5, 2.5}, {12, 10}, {14, 10}, {25, 20}, {60, 52.5}} {
		got, want := ProbabilityOfWait(c.n, c.a), erlangCDirect(c.n, c.a)
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("ProbabilityOfWait(%d, %v) = %v, want %v", c.n, c.a, got, want)
		}
	}
	// A value every Erlang C table lists: 10 erlangs on 11 agents.
	if got := ProbabilityOfWait(11, 10); math.Abs(got-0.6821) > 5e-4 {
		t.Errorf("ProbabilityOfWait(11, 10) = %v, want about 0.6821", got)
	}
}

func TestErlangEdgeCases(t *testing.T) {
	// No volume: nobody waits, nobody is needed.
	if ProbabilityOfWait(5, 0) != 0 || ServiceLevel(5, 0, 300, 900, 20) != 1 || ASA(5, 0, 300, 900) != 0 {
		t.Error("zero volume must give no wait, full service level and zero ASA")
	}
	if ServiceLevel(0, 0, 300, 900, 20) != 1 || RequiredNetAgents(0, 300, 900, 0.8, 20, 0.85) != 0 {
		t.Error("zero volume needs no agents, even with none scheduled")
	}
	// No agents.
	if ProbabilityOfWait(0, 3) != 1 || ServiceLevel(0, 30, 300, 900, 20) != 0 || !math.IsInf(ASA(0, 30, 300, 900), 1) {
		t.Error("zero agents with volume must give certain wait, zero service level and infinite ASA")
	}
	// Utilisation of exactly 1 and above: 30 contacts of 300 s in 900 s are 10 erlangs.
	for _, n := range []int{9, 10} {
		if ProbabilityOfWait(n, 10) != 1 || ServiceLevel(n, 30, 300, 900, 20) != 0 || !math.IsInf(ASA(n, 30, 300, 900), 1) {
			t.Errorf("%d agents for 10 erlangs must be reported as overloaded", n)
		}
		if Occupancy(n, 30, 300, 900) != 1 {
			t.Errorf("occupancy with %d agents for 10 erlangs must be capped at 1", n)
		}
	}
	// Nonsense input never leaks NaN.
	for _, v := range []float64{
		ProbabilityOfWait(5, math.NaN()), ServiceLevel(5, math.NaN(), 300, 900, 20),
		ServiceLevel(5, 10, 0, 900, 20), ServiceLevel(5, 10, 300, 0, 20), ASA(5, -3, 300, 900),
		ServiceLevel(5, 10, 300, 900, -20),
	} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			t.Errorf("nonsense input gave %v", v)
		}
	}
	if RequiredNetAgents(math.NaN(), 300, 900, 0.8, 20, 0.85) != 0 || RequiredNetAgents(-5, 300, 900, 0.8, 20, 0.85) != 0 {
		t.Error("nonsense volume must need no agents")
	}
}

func TestErlangStaysStableAtHighTraffic(t *testing.T) {
	for _, a := range []float64{200, 250, 1000, 5000} {
		prev := 1.0
		for _, extra := range []int{1, 5, 20, 60, 200} {
			n := int(a) + extra
			pw := ProbabilityOfWait(n, a)
			if math.IsNaN(pw) || pw < 0 || pw > 1 {
				t.Fatalf("ProbabilityOfWait(%d, %v) = %v", n, a, pw)
			}
			if pw > prev {
				t.Fatalf("ProbabilityOfWait(%d, %v) = %v rises with more agents (before %v)", n, a, pw, prev)
			}
			prev = pw
		}
		if pw := ProbabilityOfWait(int(a)+1, a); pw < 0.5 {
			t.Errorf("one agent above %v erlangs should almost always wait, got %v", a, pw)
		}
		// offered contacts of 300 s per 900 s interval that give a erlangs.
		offered := a * 3
		n := RequiredNetAgents(offered, 300, 900, 0.8, 20, 0.9)
		if float64(n) <= a || float64(n) > a/0.9+a*0.1+5 {
			t.Errorf("RequiredNetAgents for %v erlangs = %d, implausible", a, n)
		}
		if sl := ServiceLevel(n, offered, 300, 900, 20); sl < 0.8 || sl > 1 {
			t.Errorf("service level with %d agents for %v erlangs = %v", n, a, sl)
		}
	}
}

func TestServiceLevelAndASAImproveWithAgents(t *testing.T) {
	prevSL, prevASA := -1.0, math.Inf(1)
	for n := 11; n <= 30; n++ {
		sl, asa := ServiceLevel(n, 30, 300, 900, 20), ASA(n, 30, 300, 900)
		if sl < prevSL || asa > prevASA || sl < 0 || sl > 1 || asa < 0 {
			t.Fatalf("with %d agents: service level %v (before %v), ASA %v (before %v)", n, sl, prevSL, asa, prevASA)
		}
		prevSL, prevASA = sl, asa
	}
	// A longer threshold can only help.
	if ServiceLevel(12, 30, 300, 900, 60) < ServiceLevel(12, 30, 300, 900, 20) {
		t.Error("service level must not fall with a longer threshold")
	}
	// 10 erlangs on 12 agents: ASA = Pw · AHT / (n − a).
	want := erlangCDirect(12, 10) * 300 / 2
	if got := ASA(12, 30, 300, 900); math.Abs(got-want) > 1e-6 {
		t.Errorf("ASA = %v, want %v", got, want)
	}
}

func TestRequiredNetAgentsIsTheSmallestThatMeetsTheTargets(t *testing.T) {
	for _, c := range []struct{ offered, aht, sl, sec, occ float64 }{
		{0.3, 390, 0.8, 20, 0.88}, {4, 480, 0.88, 15, 0.85}, {30, 300, 0.8, 20, 0.85},
		{26, 410, 0.8, 20, 0.88}, {7, 420, 0.95, 14400, 0.9}, {120, 330, 0.9, 15, 1}, {30, 300, 0.8, 20, 0},
	} {
		n := RequiredNetAgents(c.offered, c.aht, 900, c.sl, c.sec, c.occ)
		a := Traffic(c.offered, c.aht, 900)
		occ := c.occ
		if occ <= 0 {
			occ = 1
		}
		meets := func(n int) bool {
			return float64(n) > a && a/float64(n) <= occ+1e-9 && ServiceLevel(n, c.offered, c.aht, 900, c.sec) >= c.sl
		}
		if !meets(n) {
			t.Errorf("%+v: %d agents do not meet the targets", c, n)
		}
		if n > 1 && meets(n-1) {
			t.Errorf("%+v: %d agents would already be enough, got %d", c, n-1, n)
		}
	}
	// A target of 100 % cannot be met exactly; the answer still has to be finite.
	if n := RequiredNetAgents(30, 300, 900, 1, 20, 0.85); n < 12 || n > 200 {
		t.Errorf("RequiredNetAgents with a 100 %% target = %d", n)
	}
	// A written queue with a four-hour threshold is sized by occupancy alone.
	if n := RequiredNetAgents(7, 420, 900, 0.95, 14400, 0.9); n != 4 {
		t.Errorf("written queue with 3.27 erlangs at 90 %% occupancy needs 4 agents, got %d", n)
	}
}

func TestRequiredGrossAgents(t *testing.T) {
	for _, c := range []struct {
		net       int
		shrinkage float64
		want      int
	}{{0, 28, 0}, {-3, 28, 0}, {10, 0, 10}, {10, -5, 10}, {10, 28, 14}, {18, 25, 24}, {9, 22, 12}, {3, 50, 6}, {1, 100, 20}} {
		if got := RequiredGrossAgents(c.net, c.shrinkage); got != c.want {
			t.Errorf("RequiredGrossAgents(%d, %v) = %d, want %d", c.net, c.shrinkage, got, c.want)
		}
	}
	if RequiredGrossAgents(10, math.NaN()) != 10 {
		t.Error("NaN shrinkage must be ignored")
	}
}
