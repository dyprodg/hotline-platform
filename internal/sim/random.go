package sim

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"time"
)

// Random wraps a seeded PCG generator with the distributions the
// simulation needs. The same seed always gives the same sequence.
type Random struct{ r *rand.Rand }

// NewRandom returns a generator for seed.
func NewRandom(seed uint64) *Random {
	return &Random{r: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

// Float returns a value in [0, 1).
func (r *Random) Float() float64 { return r.r.Float64() }

// Chance returns true with probability p.
func (r *Random) Chance(p float64) bool { return r.r.Float64() < p }

// IntN returns a value in [0, n).
func (r *Random) IntN(n int) int { return r.r.IntN(n) }

// Exp returns an exponentially distributed duration with the given mean.
func (r *Random) Exp(mean time.Duration) time.Duration {
	return time.Duration(r.r.ExpFloat64() * float64(mean))
}

// LogNormal returns a log-normally distributed duration with the given mean
// and coefficient of variation. Handle times in contact centers are well
// described by this shape: most are near the mean, a few are very long.
func (r *Random) LogNormal(mean time.Duration, cv float64) time.Duration {
	if mean <= 0 {
		return 0
	}
	sigma2 := math.Log(1 + cv*cv)
	mu := math.Log(float64(mean)) - sigma2/2
	return time.Duration(math.Exp(mu + math.Sqrt(sigma2)*r.r.NormFloat64()))
}

// Uniform returns a duration in [lo, hi).
func (r *Random) Uniform(lo, hi time.Duration) time.Duration {
	if hi <= lo {
		return lo
	}
	return lo + time.Duration(r.r.Int64N(int64(hi-lo)))
}

// Normal returns a normally distributed value.
func (r *Random) Normal(mean, sd float64) float64 { return mean + sd*r.r.NormFloat64() }

// UUID returns a version 4 UUID drawn from the generator, so ids are
// reproducible for a given seed.
func (r *Random) UUID() string {
	a, b := r.r.Uint64(), r.r.Uint64()
	a = (a &^ (0xf << 12)) | (0x4 << 12) // version 4
	b = (b &^ (0x3 << 62)) | (0x2 << 62) // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		a>>32, (a>>16)&0xffff, a&0xffff, b>>48, b&0xffffffffffff)
}

// Weighted picks keys by weight. Keys are sorted so the result does not
// depend on map iteration order.
type Weighted struct {
	keys []string
	cum  []float64
}

// NewWeighted builds a picker from a weight map.
func NewWeighted(weights map[string]float64) Weighted {
	keys := make([]string, 0, len(weights))
	for k := range weights {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	w := Weighted{keys: keys, cum: make([]float64, len(keys))}
	var sum float64
	for i, k := range keys {
		sum += weights[k]
		w.cum[i] = sum
	}
	return w
}

// Pick returns a key.
func (w Weighted) Pick(r *Random) string {
	if len(w.keys) == 0 {
		return ""
	}
	x := r.Float() * w.cum[len(w.cum)-1]
	i := sort.SearchFloat64s(w.cum, x)
	if i >= len(w.keys) {
		i = len(w.keys) - 1
	}
	return w.keys[i]
}
