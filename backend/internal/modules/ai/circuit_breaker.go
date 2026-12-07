package ai

import (
	"errors"
	"sync"
	"time"
)

// CircuitState represents the current state of a circuit breaker.
type CircuitState int

const (
	CircuitClosed CircuitState = iota
	CircuitOpen
	CircuitHalfOpen
)

func (s CircuitState) String() string {
	switch s {
	case CircuitClosed:
		return "closed"
	case CircuitOpen:
		return "open"
	case CircuitHalfOpen:
		return "half_open"
	default:
		return "unknown"
	}
}

// ErrCircuitOpen is returned when a call is rejected because the circuit is open.
var ErrCircuitOpen = errors.New("ai: circuit breaker is open")

// CircuitBreakerConfig configures a circuit breaker instance.
type CircuitBreakerConfig struct {
	ErrorThreshold int           // number of consecutive failures before opening
	Timeout        time.Duration // how long the circuit stays open before half-open
	HalfOpenMax    int           // max probe calls allowed in half-open state
	FailureWindow  time.Duration // sliding window for counting failures (0 = use Timeout)
}

// DefaultCircuitBreakerConfig returns sensible defaults per contract §16.3.
func DefaultCircuitBreakerConfig() CircuitBreakerConfig {
	return CircuitBreakerConfig{
		ErrorThreshold: 5,
		Timeout:        5 * time.Minute,
		HalfOpenMax:    3,
		FailureWindow:  60 * time.Second,
	}
}

// CircuitBreaker implements a three-state circuit breaker (closed/open/half-open)
// per provider/model. It is safe for concurrent use.
type CircuitBreaker struct {
	mu sync.Mutex

	cfg CircuitBreakerConfig

	state        CircuitState
	failures     int
	lastFailure  time.Time
	openedAt     time.Time
	halfOpenIn   int // number of in-flight probe calls in half-open
	successCount int
}

// NewCircuitBreaker creates a circuit breaker with the given config.
func NewCircuitBreaker(cfg CircuitBreakerConfig) *CircuitBreaker {
	if cfg.ErrorThreshold <= 0 {
		cfg.ErrorThreshold = 5
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Minute
	}
	if cfg.HalfOpenMax <= 0 {
		cfg.HalfOpenMax = 3
	}
	if cfg.FailureWindow <= 0 {
		cfg.FailureWindow = 60 * time.Second
	}
	return &CircuitBreaker{
		cfg:   cfg,
		state: CircuitClosed,
	}
}

// NewCircuitBreakerFromConfig builds a circuit breaker from AIConfig.
func NewCircuitBreakerFromConfig(cfg struct {
	ErrorThreshold int
	Timeout        time.Duration
	HalfOpenMax    int
}) *CircuitBreaker {
	cbc := DefaultCircuitBreakerConfig()
	if cfg.ErrorThreshold > 0 {
		cbc.ErrorThreshold = cfg.ErrorThreshold
	}
	if cfg.Timeout > 0 {
		cbc.Timeout = cfg.Timeout
	}
	if cfg.HalfOpenMax > 0 {
		cbc.HalfOpenMax = cfg.HalfOpenMax
	}
	return NewCircuitBreaker(cbc)
}

// State returns the current circuit state.
func (cb *CircuitBreaker) State() CircuitState {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.maybeTransition()
	return cb.state
}

// Allow reports whether a call may proceed. If allowed in half-open, it
// increments the in-flight probe counter.
func (cb *CircuitBreaker) Allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.maybeTransition()

	switch cb.state {
	case CircuitClosed:
		return true
	case CircuitOpen:
		return false
	case CircuitHalfOpen:
		if cb.halfOpenIn < cb.cfg.HalfOpenMax {
			cb.halfOpenIn++
			return true
		}
		return false
	default:
		return false
	}
}

// RecordSuccess records a successful call. In half-open, enough successes
// close the circuit.
func (cb *CircuitBreaker) RecordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case CircuitHalfOpen:
		cb.successCount++
		if cb.successCount >= cb.cfg.HalfOpenMax {
			cb.reset()
		}
	case CircuitClosed:
		cb.failures = 0
	}
}

// RecordFailure records a failed call. May transition closed→open or
// half-open→open.
func (cb *CircuitBreaker) RecordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	now := time.Now()

	switch cb.state {
	case CircuitClosed:
		// Reset failure count if outside the sliding window.
		if !cb.lastFailure.IsZero() && now.Sub(cb.lastFailure) > cb.cfg.FailureWindow {
			cb.failures = 0
		}
		cb.failures++
		cb.lastFailure = now
		if cb.failures >= cb.cfg.ErrorThreshold {
			cb.open(now)
		}
	case CircuitHalfOpen:
		cb.open(now)
	}
}

// Reset forces the circuit back to closed state.
func (cb *CircuitBreaker) Reset() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.reset()
}

// maybeTransition checks if an open circuit should move to half-open.
// Must be called with lock held.
func (cb *CircuitBreaker) maybeTransition() {
	if cb.state == CircuitOpen && time.Since(cb.openedAt) >= cb.cfg.Timeout {
		cb.state = CircuitHalfOpen
		cb.halfOpenIn = 0
		cb.successCount = 0
	}
}

// open transitions to open state. Must be called with lock held.
func (cb *CircuitBreaker) open(now time.Time) {
	cb.state = CircuitOpen
	cb.openedAt = now
	cb.halfOpenIn = 0
	cb.successCount = 0
}

// reset transitions to closed state. Must be called with lock held.
func (cb *CircuitBreaker) reset() {
	cb.state = CircuitClosed
	cb.failures = 0
	cb.lastFailure = time.Time{}
	cb.openedAt = time.Time{}
	cb.halfOpenIn = 0
	cb.successCount = 0
}

// CircuitBreakerRegistry manages per-provider/model circuit breakers.
type CircuitBreakerRegistry struct {
	mu       sync.RWMutex
	breakers map[string]*CircuitBreaker
	cfg      CircuitBreakerConfig
}

// NewCircuitBreakerRegistry creates a registry with the given default config.
func NewCircuitBreakerRegistry(cfg CircuitBreakerConfig) *CircuitBreakerRegistry {
	if cfg.ErrorThreshold <= 0 {
		cfg = DefaultCircuitBreakerConfig()
	}
	return &CircuitBreakerRegistry{
		breakers: make(map[string]*CircuitBreaker),
		cfg:      cfg,
	}
}

// Get returns the circuit breaker for the given provider/model key,
// creating one if it doesn't exist.
func (r *CircuitBreakerRegistry) Get(key string) *CircuitBreaker {
	r.mu.RLock()
	cb, ok := r.breakers[key]
	r.mu.RUnlock()
	if ok {
		return cb
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	// Double-check after acquiring write lock.
	if cb, ok := r.breakers[key]; ok {
		return cb
	}
	cb = NewCircuitBreaker(r.cfg)
	r.breakers[key] = cb
	return cb
}

// ResetAll resets all circuit breakers in the registry.
func (r *CircuitBreakerRegistry) ResetAll() {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, cb := range r.breakers {
		cb.Reset()
	}
}

// CircuitBreakerKey builds a registry key from provider and model name.
func CircuitBreakerKey(providerKey, modelName string) string {
	return providerKey + ":" + modelName
}

// Execute runs fn through the circuit breaker. Returns ErrCircuitOpen if the
// circuit is open. On success records success; on failure records failure.
func (cb *CircuitBreaker) Execute(fn func() error) error {
	if !cb.Allow() {
		return ErrCircuitOpen
	}
	err := fn()
	if err != nil {
		cb.RecordFailure()
		return err
	}
	cb.RecordSuccess()
	return nil
}
