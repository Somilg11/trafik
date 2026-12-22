package trafik

import (
	"container/heap"
	"context"
	"sync"
	"time"
)

// Memory is a goroutine-safe limiter. Close releases its timer and stored keys.
// One mutex serializes decisions, expiration and capacity checks. No active key
// is evicted to admit another key. Use separate instances for separate policies.
type Memory struct {
	mu          sync.Mutex
	config      Config
	clock       func() time.Time
	customClock bool
	last        int64
	states      map[string]*state
	expiry      expiryHeap
	timer       *time.Timer
	closed      bool
}

// New constructs the default in-memory limiter. Call Close when finished.
func New(c Config) (*Memory, error) {
	c, err := c.Normalize()
	if err != nil {
		return nil, err
	}
	clock := c.Clock
	if clock == nil {
		clock = time.Now
	}
	return &Memory{config: c, clock: clock, customClock: c.Clock != nil, states: make(map[string]*state)}, nil
}
func duration(us int64) time.Duration { return time.Duration(us) * time.Microsecond }
func fromMicros(us int64) time.Time   { return time.UnixMicro(us).UTC() }

// Allow is shorthand for AllowN with cost 1.
func (m *Memory) Allow(ctx context.Context, key string) (Decision, error) {
	return m.AllowN(ctx, key, 1)
}

// AllowN atomically admits a weighted request or returns a quota denial. Context
// cancellation is checked before mutation; a completed admission is not undone.
func (m *Memory) AllowN(ctx context.Context, key string, cost int64) (Decision, error) {
	if err := ctx.Err(); err != nil {
		return Decision{}, err
	}
	if err := ValidateRequest(m.config, key, cost); err != nil {
		return Decision{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Decision{}, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return Decision{}, err
	}
	now := m.now()
	m.prune(now)
	s := m.states[key]
	if s == nil {
		if len(m.states) >= m.config.MaxKeys {
			return Decision{}, ErrCapacity
		}
		s = &state{key: key, start: now / m.config.Window.Microseconds() * m.config.Window.Microseconds(), last: now, index: -1}
		s.credit = m.config.Burst * m.config.Window.Microseconds()
		m.states[key] = s
	}
	d := evaluate(m.config, s, now, cost)
	if s.index < 0 {
		heap.Push(&m.expiry, s)
	} else {
		heap.Fix(&m.expiry, s.index)
	}
	m.schedule()
	return d, nil
}

// Stats reports currently retained keys and logical state entries. Each key
// counts as one entry; each retained sliding-log event adds another entry. Capacity
// bounds keys; sliding-log storage additionally scales with Limit per key.
type Stats struct {
	Keys    int `json:"keys"`
	Entries int `json:"entries"`
}

// Stats prunes expired keys and returns a synchronized storage snapshot.
func (m *Memory) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune(m.now())
	result := Stats{Keys: len(m.states), Entries: len(m.states)}
	for _, s := range m.states {
		result.Entries += len(s.events)
	}
	return result
}

// Prune releases safely expired state, including when using a custom clock.
func (m *Memory) Prune() { m.mu.Lock(); defer m.mu.Unlock(); m.prune(m.now()) }

// Close is idempotent and stops automatic cleanup. Future decisions return ErrClosed.
func (m *Memory) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.states = nil
	m.expiry = nil
	return nil
}
func (m *Memory) now() int64 {
	now := m.clock().UnixMicro()
	// Unix times before the epoch are clamped to the epoch. A global high-water
	// mark prevents rollback from resurrecting expired state on any key.
	if now < m.last {
		return m.last
	}
	m.last = now
	return now
}
func (m *Memory) prune(now int64) {
	for len(m.expiry) > 0 && m.expiry[0].expires <= now {
		s := heap.Pop(&m.expiry).(*state)
		delete(m.states, s.key)
	}
}
func (m *Memory) schedule() {
	if m.customClock || m.timer != nil || len(m.expiry) == 0 || m.closed {
		return
	}
	// A single timer is active only while state exists. At most one callback is
	// waiting for the mutex. There is no permanently running cleanup goroutine.
	delay := duration(m.expiry[0].expires - m.last)
	if delay > time.Second {
		delay = time.Second
	}
	if delay < time.Millisecond {
		delay = time.Millisecond
	}
	m.timer = time.AfterFunc(delay, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.timer = nil
		if m.closed {
			return
		}
		m.prune(m.now())
		m.schedule()
	})
}

type expiryHeap []*state

func (h expiryHeap) Len() int           { return len(h) }
func (h expiryHeap) Less(i, j int) bool { return h[i].expires < h[j].expires }
func (h expiryHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i]; h[i].index = i; h[j].index = j }
func (h *expiryHeap) Push(x any)        { s := x.(*state); s.index = len(*h); *h = append(*h, s) }
func (h *expiryHeap) Pop() any {
	old := *h
	n := len(old)
	s := old[n-1]
	old[n-1] = nil
	*h = old[:n-1]
	s.index = -1
	return s
}
