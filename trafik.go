// Package trafik implements six rate-limiting policies with a bounded, concurrent
// in-memory store. Denials never consume quota. See Config for precision limits.
package trafik

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Algorithm selects the admission policy.
type Algorithm string

const (
	// FixedWindow enforces a quota in Unix-epoch-aligned windows.
	FixedWindow Algorithm = "fixed-window"
	// SlidingWindowLog enforces an exact rolling-window quota.
	SlidingWindowLog Algorithm = "sliding-window-log"
	// SlidingWindowCounter estimates a rolling quota using two counters.
	SlidingWindowCounter Algorithm = "sliding-window-counter"
	// TokenBucket refills credit continuously up to Burst.
	TokenBucket Algorithm = "token-bucket"
	// LeakyBucket admits work while draining debt, without a request queue.
	LeakyBucket Algorithm = "leaky-bucket"
	// GCRA uses a virtual arrival time with Burst units of immediate capacity.
	GCRA Algorithm = "gcra"
)

var (
	// ErrInvalidConfig indicates an unsupported or unsafe policy.
	ErrInvalidConfig = errors.New("trafik: invalid configuration")
	// ErrInvalidCost indicates a nonpositive cost or a cost above policy capacity.
	ErrInvalidCost = errors.New("trafik: invalid cost")
	// ErrCapacity means all memory key slots hold active quota state.
	ErrCapacity = errors.New("trafik: key capacity reached")
	// ErrClosed means the in-memory limiter has been closed.
	ErrClosed = errors.New("trafik: limiter closed")
	// ErrInvalidKey indicates an empty key or a key exceeding 1024 bytes.
	ErrInvalidKey = errors.New("trafik: key must contain 1 to 1024 bytes")
)

// Config defines an immutable policy. Limit is the quota per Window. Window must
// be a whole number of microseconds, between one microsecond and one hour.
// Limit and Burst may not exceed 1,000,000. These bounds keep integer arithmetic
// exact in Go and Redis Lua. Burst is the total instantaneous capacity for the
// token bucket, leaky bucket and GCRA (zero defaults to Limit); window policies
// require Burst == 0. MaxKeys bounds the in-memory store (zero means 10,000).
// Clock is optional, must be concurrency-safe, and is intended for replay/tests.
// A custom Clock disables the real-time reaper: Allow, Stats and Prune reclaim
// expired state. Real-time limiters reclaim idle state automatically.
type Config struct {
	Algorithm Algorithm
	Limit     int64
	Window    time.Duration
	Burst     int64
	MaxKeys   int
	Clock     func() time.Time
}

// Normalize validates a configuration and supplies defaults. Adapters should use
// the returned value so capacity, precision and burst semantics remain identical.
func (c Config) Normalize() (Config, error) {
	switch c.Algorithm {
	case FixedWindow, SlidingWindowLog, SlidingWindowCounter:
		if c.Burst != 0 {
			return c, fmt.Errorf("%w: window policies do not use Burst", ErrInvalidConfig)
		}
	case TokenBucket, LeakyBucket, GCRA:
		if c.Burst == 0 {
			c.Burst = c.Limit
		}
	default:
		return c, fmt.Errorf("%w: unknown algorithm %q", ErrInvalidConfig, c.Algorithm)
	}
	if c.Limit < 1 || c.Limit > 1_000_000 || c.Burst < 0 || c.Burst > 1_000_000 || c.Window < time.Microsecond || c.Window > time.Hour || c.Window%time.Microsecond != 0 || c.MaxKeys < 0 {
		return c, ErrInvalidConfig
	}
	if c.MaxKeys == 0 {
		c.MaxKeys = 10_000
	}
	return c, nil
}

// Capacity returns the maximum valid cost for one request, after normalization.
func (c Config) Capacity() int64 {
	if c.Algorithm == TokenBucket || c.Algorithm == LeakyBucket || c.Algorithm == GCRA {
		if c.Burst == 0 {
			return c.Limit
		}
		return c.Burst
	}
	return c.Limit
}

// Decision is a successful storage operation, including a quota denial.
// Remaining is the maximum whole cost immediately admissible after this decision.
// RetryAfter is zero on admission; on denial it is the earliest delay for this
// request's cost assuming no intervening requests. ResetAt is when all retained
// debt/history becomes irrelevant if no more requests arrive, not the next
// admission time. Times use microsecond precision. Clock rollback is clamped.
// On errors the decision is unspecified and must not be used to grant access.
type Decision struct {
	Allowed    bool          `json:"allowed"`
	Remaining  int64         `json:"remaining"`
	RetryAfter time.Duration `json:"retry_after"`
	ResetAt    time.Time     `json:"reset_at"`
}

// Limiter is implemented by the memory limiter and the optional Redis adapter.
// Implementations must distinguish denial (nil error) from storage failure.
type Limiter interface {
	Allow(context.Context, string) (Decision, error)
	AllowN(context.Context, string, int64) (Decision, error)
}

// ValidateRequest validates a key and weighted cost without mutating storage.
// The configuration must first be validated with Normalize.
func ValidateRequest(c Config, key string, cost int64) error {
	if len(key) == 0 || len(key) > 1024 {
		return ErrInvalidKey
	}
	if cost < 1 || cost > c.Capacity() {
		return ErrInvalidCost
	}
	return nil
}

func ceil(a, b int64) int64 { return (a + b - 1) / b }
