package integrations

import (
	"errors"
	"sync"
	"time"
)

// Default circuit breaker settings per the v4 spec.
const (
	DefaultBreakerThreshold    = 5
	DefaultBreakerResetTimeout = 30 * time.Second
)

// ErrCircuitOpen is returned when an integration's circuit breaker is open.
var ErrCircuitOpen = errors.New("integrations: circuit breaker open")

// BreakerState represents the current state of a CircuitBreaker.
type BreakerState string

// Supported circuit breaker states.
const (
	BreakerClosed   BreakerState = "closed"
	BreakerOpen     BreakerState = "open"
	BreakerHalfOpen BreakerState = "half_open"
)

// CircuitBreaker protects an integration by opening after Threshold consecutive
// failures and allowing a single recovery probe after ResetTimeout.
type CircuitBreaker struct {
	mu           sync.Mutex
	state        BreakerState
	failures     int
	openedAt     time.Time
	threshold    int
	resetTimeout time.Duration
	now          func() time.Time
}

// NewCircuitBreaker returns a closed CircuitBreaker with sensible defaults.
func NewCircuitBreaker(threshold int, resetTimeout time.Duration, now func() time.Time) *CircuitBreaker {
	if threshold <= 0 {
		threshold = DefaultBreakerThreshold
	}
	if resetTimeout <= 0 {
		resetTimeout = DefaultBreakerResetTimeout
	}
	if now == nil {
		now = time.Now
	}
	return &CircuitBreaker{
		state:        BreakerClosed,
		threshold:    threshold,
		resetTimeout: resetTimeout,
		now:          now,
	}
}

// Allow reports whether a request may proceed, transitioning from open to
// half-open once ResetTimeout has elapsed.
func (cb *CircuitBreaker) Allow() error {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case BreakerClosed:
		return nil
	case BreakerOpen:
		if cb.now().Sub(cb.openedAt) >= cb.resetTimeout {
			cb.state = BreakerHalfOpen
			return nil
		}
		return ErrCircuitOpen
	case BreakerHalfOpen:
		// Only one probe request is allowed while half-open.
		return ErrCircuitOpen
	default:
		return nil
	}
}

// RecordSuccess resets the breaker to closed.
func (cb *CircuitBreaker) RecordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.failures = 0
	cb.state = BreakerClosed
	cb.openedAt = time.Time{}
}

// RecordFailure increments the failure count and opens the breaker when the
// threshold is reached (or immediately when a half-open probe fails).
func (cb *CircuitBreaker) RecordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.state == BreakerHalfOpen {
		cb.state = BreakerOpen
		cb.openedAt = cb.now()
		return
	}
	cb.failures++
	if cb.failures >= cb.threshold {
		cb.state = BreakerOpen
		cb.openedAt = cb.now()
	}
}

// State returns the current breaker state (updating open->half-open if elapsed).
func (cb *CircuitBreaker) State() BreakerState {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.state == BreakerOpen && cb.now().Sub(cb.openedAt) >= cb.resetTimeout {
		return BreakerHalfOpen
	}
	return cb.state
}

// CircuitBreakerRegistry maintains one CircuitBreaker per integration ID.
type CircuitBreakerRegistry struct {
	mu           sync.Mutex
	breakers     map[string]*CircuitBreaker
	threshold    int
	resetTimeout time.Duration
	now          func() time.Time
}

// NewCircuitBreakerRegistry creates a registry with shared breaker settings.
func NewCircuitBreakerRegistry(threshold int, resetTimeout time.Duration, now func() time.Time) *CircuitBreakerRegistry {
	if threshold <= 0 {
		threshold = DefaultBreakerThreshold
	}
	if resetTimeout <= 0 {
		resetTimeout = DefaultBreakerResetTimeout
	}
	if now == nil {
		now = time.Now
	}
	return &CircuitBreakerRegistry{
		breakers:     make(map[string]*CircuitBreaker),
		threshold:    threshold,
		resetTimeout: resetTimeout,
		now:          now,
	}
}

// For returns the CircuitBreaker associated with integrationID.
func (r *CircuitBreakerRegistry) For(integrationID string) *CircuitBreaker {
	r.mu.Lock()
	defer r.mu.Unlock()

	cb, ok := r.breakers[integrationID]
	if !ok {
		cb = NewCircuitBreaker(r.threshold, r.resetTimeout, r.now)
		r.breakers[integrationID] = cb
	}
	return cb
}
