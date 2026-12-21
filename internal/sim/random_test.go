package sim

import (
	"math"
	"regexp"
	"testing"
	"time"
)

func TestRandomIsDeterministic(t *testing.T) {
	a, b := NewRandom(7), NewRandom(7)
	for i := 0; i < 100; i++ {
		if a.UUID() != b.UUID() {
			t.Fatal("same seed must give the same sequence")
		}
	}
}

func TestUUIDFormat(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	r := NewRandom(1)
	for i := 0; i < 1000; i++ {
		if id := r.UUID(); !re.MatchString(id) {
			t.Fatalf("invalid uuid %q", id)
		}
	}
}

func TestLogNormalMean(t *testing.T) {
	r := NewRandom(3)
	const n = 200000
	var sum float64
	for i := 0; i < n; i++ {
		sum += float64(r.LogNormal(300*time.Second, 0.6))
	}
	got := time.Duration(sum / n)
	if math.Abs(got.Seconds()-300) > 3 {
		t.Fatalf("mean = %v, want about 300s", got)
	}
}

func TestWeightedShares(t *testing.T) {
	r := NewRandom(5)
	w := NewWeighted(map[string]float64{"a": 0.7, "b": 0.2, "c": 0.1})
	counts := map[string]int{}
	const n = 100000
	for i := 0; i < n; i++ {
		counts[w.Pick(r)]++
	}
	for k, want := range map[string]float64{"a": 0.7, "b": 0.2, "c": 0.1} {
		if got := float64(counts[k]) / n; math.Abs(got-want) > 0.01 {
			t.Fatalf("share of %s = %.3f, want %.2f", k, got, want)
		}
	}
}
