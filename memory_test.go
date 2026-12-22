package trafik

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var algorithms = []Algorithm{FixedWindow, SlidingWindowLog, SlidingWindowCounter, TokenBucket, LeakyBucket, GCRA}

func fixture(t *testing.T, a Algorithm, limit int64, window time.Duration) (*Memory, *time.Time) {
	t.Helper()
	now := time.Unix(0, 0).UTC()
	l, err := New(Config{Algorithm: a, Limit: limit, Window: window, Clock: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l, &now
}
func request(t *testing.T, l Limiter, key string, cost int64) Decision {
	t.Helper()
	d, err := l.AllowN(context.Background(), key, cost)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestAlgorithms(t *testing.T) {
	for _, a := range algorithms {
		t.Run(string(a), func(t *testing.T) {
			l, now := fixture(t, a, 10, time.Second)
			d := request(t, l, "alice", 7)
			if !d.Allowed || d.Remaining != 3 {
				t.Fatalf("first: %+v", d)
			}
			if d = request(t, l, "alice", 4); d.Allowed || d.Remaining != 3 || d.RetryAfter <= 0 {
				t.Fatalf("denied: %+v", d)
			}
			if d = request(t, l, "alice", 3); !d.Allowed || d.Remaining != 0 {
				t.Fatalf("denial consumed quota: %+v", d)
			}
			if d = request(t, l, "bob", 10); !d.Allowed {
				t.Fatal("keys interfere")
			}
			*now = now.Add(time.Second - time.Microsecond)
			d = request(t, l, "alice", 10)
			if d.Allowed {
				t.Fatalf("early reset: %+v", d)
			}
			*now = now.Add(time.Microsecond)
			d = request(t, l, "alice", 10)
			if a == SlidingWindowCounter {
				if d.Allowed || d.RetryAfter != time.Second {
					t.Fatalf("weighted previous window: %+v", d)
				}
				*now = now.Add(time.Second)
				d = request(t, l, "alice", 10)
			}
			if !d.Allowed {
				t.Fatalf("exact reset: %+v", d)
			}
			*now = now.Add(3 * time.Second)
			l.Prune()
			if l.Stats().Keys != 0 {
				t.Fatal("expired keys retained")
			}
		})
	}
}

func TestRefillAndBurst(t *testing.T) {
	for _, a := range []Algorithm{TokenBucket, LeakyBucket, GCRA} {
		t.Run(string(a), func(t *testing.T) {
			now := time.Unix(0, 0)
			l, err := New(Config{Algorithm: a, Limit: 10, Window: time.Second, Burst: 3, Clock: func() time.Time { return now }})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if !request(t, l, "k", 3).Allowed {
				t.Fatal("initial capacity")
			}
			d := request(t, l, "k", 1)
			if d.Allowed || d.RetryAfter != 100*time.Millisecond {
				t.Fatalf("exhaustion %+v", d)
			}
			now = now.Add(100*time.Millisecond - time.Microsecond)
			if request(t, l, "k", 1).Allowed {
				t.Fatal("early refill")
			}
			now = now.Add(time.Microsecond)
			if !request(t, l, "k", 1).Allowed {
				t.Fatal("exact refill")
			}
			now = now.Add(time.Hour)
			if !request(t, l, "k", 3).Allowed {
				t.Fatal("idle refill")
			}
			if _, err = l.AllowN(context.Background(), "k", 4); !errors.Is(err, ErrInvalidCost) {
				t.Fatalf("impossible cost: %v", err)
			}
		})
	}
}

func TestExactLogAndApproximation(t *testing.T) {
	for _, a := range []Algorithm{SlidingWindowLog, SlidingWindowCounter} {
		t.Run(string(a), func(t *testing.T) {
			l, now := fixture(t, a, 10, time.Second)
			*now = now.Add(900 * time.Millisecond)
			request(t, l, "k", 10)
			*now = now.Add(200 * time.Millisecond)
			d := request(t, l, "k", 1)
			if a == SlidingWindowLog && (d.Allowed || d.RetryAfter != 800*time.Millisecond) {
				t.Fatalf("exact log: %+v", d)
			}
			if a == SlidingWindowCounter && !d.Allowed {
				t.Fatalf("approximation should admit: %+v", d)
			}
		})
	}
}

func TestLogWeightedRetry(t *testing.T) {
	l, now := fixture(t, SlidingWindowLog, 10, time.Second)
	request(t, l, "k", 3)
	*now = now.Add(100 * time.Millisecond)
	request(t, l, "k", 7)
	d := request(t, l, "k", 8)
	if d.RetryAfter != time.Second || d.ResetAt != now.Add(time.Second) {
		t.Fatalf("must expire both weighted events: %+v", d)
	}
}

func TestRetryIsEarliest(t *testing.T) {
	// Every denial must remain denied one microsecond before RetryAfter, then
	// admit at RetryAfter when there is no intervening accepted request.
	for _, a := range algorithms {
		for _, offset := range []time.Duration{0, 500 * time.Millisecond, 1100 * time.Millisecond} {
			t.Run(string(a)+offset.String(), func(t *testing.T) {
				l, now := fixture(t, a, 10, time.Second)
				request(t, l, "k", 10)
				*now = now.Add(offset)
				d := request(t, l, "k", 8)
				if d.Allowed {
					return
				}
				*now = now.Add(d.RetryAfter - time.Microsecond)
				if request(t, l, "k", 8).Allowed {
					t.Fatal("admitted before advertised retry")
				}
				*now = now.Add(time.Microsecond)
				if !request(t, l, "k", 8).Allowed {
					t.Fatal("denied at advertised retry")
				}
			})
		}
	}
}

func TestClockRollback(t *testing.T) {
	for _, a := range algorithms {
		t.Run(string(a), func(t *testing.T) {
			l, now := fixture(t, a, 10, time.Second)
			*now = now.Add(2 * time.Second)
			request(t, l, "k", 10)
			*now = now.Add(-time.Second)
			if request(t, l, "k", 1).Allowed {
				t.Fatal("rollback granted quota")
			}
			*now = time.Unix(4, 0)
			l.Prune()
			*now = time.Unix(0, 0)
			if !request(t, l, "k", 10).Allowed {
				t.Fatal("expired state should stay expired")
			}
			if request(t, l, "k", 1).Allowed {
				t.Fatal("rollback resurrected quota")
			}
		})
	}
}

func TestValidation(t *testing.T) {
	for _, c := range []Config{
		{}, {Algorithm: "bogus", Limit: 1, Window: time.Second},
		{Algorithm: TokenBucket, Limit: 0, Window: time.Second},
		{Algorithm: TokenBucket, Limit: 1_000_001, Window: time.Second},
		{Algorithm: TokenBucket, Limit: 1, Window: time.Nanosecond},
		{Algorithm: TokenBucket, Limit: 1, Window: time.Microsecond + time.Nanosecond},
		{Algorithm: TokenBucket, Limit: 1, Window: 2 * time.Hour},
		{Algorithm: TokenBucket, Limit: 1, Window: time.Second, Burst: -1},
		{Algorithm: TokenBucket, Limit: 1, Window: time.Second, Burst: 1_000_001},
		{Algorithm: FixedWindow, Limit: 1, Window: time.Second, Burst: 1},
		{Algorithm: FixedWindow, Limit: 1, Window: time.Second, MaxKeys: -1},
	} {
		if _, err := New(c); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	for _, a := range algorithms {
		l, _ := fixture(t, a, 10, time.Second)
		for _, n := range []int64{-1, 0, 11} {
			if _, err := l.AllowN(context.Background(), "k", n); !errors.Is(err, ErrInvalidCost) {
				t.Fatalf("%s cost %d: %v", a, n, err)
			}
		}
		if _, err := l.Allow(context.Background(), ""); !errors.Is(err, ErrInvalidKey) {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := l.Allow(ctx, "k"); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if l.Stats().Keys != 0 {
			t.Fatal("invalid requests mutated state")
		}
	}
}

func TestCapacityAndCleanup(t *testing.T) {
	now := time.Unix(0, 0)
	l, err := New(Config{Algorithm: FixedWindow, Limit: 1, Window: time.Second, MaxKeys: 1, Clock: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	request(t, l, "a", 1)
	if _, err = l.Allow(context.Background(), "b"); !errors.Is(err, ErrCapacity) {
		t.Fatal(err)
	}
	if request(t, l, "a", 1).Allowed {
		t.Fatal("active state evicted")
	}
	now = now.Add(time.Second)
	if !request(t, l, "b", 1).Allowed {
		t.Fatal("expired slot not reclaimed")
	}
	l.Close()
	l.Close()
	if _, err = l.Allow(context.Background(), "a"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestAutomaticIdleCleanup(t *testing.T) {
	l, err := New(Config{Algorithm: TokenBucket, Limit: 1, Window: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	request(t, l, "k", 1)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		empty := len(l.states) == 0 && l.timer == nil
		l.mu.Unlock()
		if empty {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timer did not release idle state and stop")
}

func TestConcurrentQuota(t *testing.T) {
	for _, a := range algorithms {
		t.Run(string(a), func(t *testing.T) {
			l, _ := fixture(t, a, 100, time.Second)
			var accepted atomic.Int64
			var wg sync.WaitGroup
			for i := 0; i < 1000; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					d, err := l.AllowN(context.Background(), "shared", 2)
					if err != nil {
						t.Error(err)
						return
					}
					if d.Allowed {
						accepted.Add(2)
					}
				}()
			}
			wg.Wait()
			if accepted.Load() != 100 {
				t.Fatalf("allowed units=%d", accepted.Load())
			}
		})
	}
}

func TestGCRARounding(t *testing.T) {
	l, now := fixture(t, GCRA, 3, time.Second)
	request(t, l, "k", 3)
	d := request(t, l, "k", 1)
	if d.RetryAfter != 333334*time.Microsecond {
		t.Fatal(d)
	}
	*now = now.Add(d.RetryAfter)
	if !request(t, l, "k", 1).Allowed {
		t.Fatal("rounded interval")
	}
}

func BenchmarkMemory(b *testing.B) {
	for _, a := range algorithms {
		b.Run(string(a), func(b *testing.B) {
			now := time.Unix(0, 0)
			l, err := New(Config{Algorithm: a, Limit: 100, Window: time.Second, Clock: func() time.Time { return now }})
			if err != nil {
				b.Fatal(err)
			}
			defer l.Close()
			b.ReportAllocs()
			ctx := context.Background()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				now = now.Add(10 * time.Millisecond)
				if _, err := l.Allow(ctx, "key"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestLargeBurstArithmetic(t *testing.T) {
	for _, a := range []Algorithm{TokenBucket, LeakyBucket, GCRA} {
		t.Run(string(a), func(t *testing.T) {
			now := time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)
			l, err := New(Config{Algorithm: a, Limit: 1, Window: time.Hour, Burst: 1_000_000, Clock: func() time.Time { return now }})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			first := request(t, l, "k", 1_000_000)
			d := request(t, l, "k", 1_000_000)
			if !first.Allowed || d.Allowed || d.RetryAfter != 1_000_000*time.Hour || d.ResetAt != now.Add(1_000_000*time.Hour) {
				t.Fatalf("large arithmetic: %+v", d)
			}
		})
	}
}

func TestSlidingCounterRetryAcrossNextWindow(t *testing.T) {
	l, now := fixture(t, SlidingWindowCounter, 10, time.Second)
	request(t, l, "k", 8)
	*now = now.Add(1500 * time.Millisecond)
	request(t, l, "k", 6)
	d := request(t, l, "k", 8)
	if d.Allowed || d.RetryAfter != 1166667*time.Microsecond {
		t.Fatalf("next-window weighted decay: %+v", d)
	}
	*now = now.Add(d.RetryAfter - time.Microsecond)
	if request(t, l, "k", 8).Allowed {
		t.Fatal("early approximate retry")
	}
	*now = now.Add(time.Microsecond)
	if !request(t, l, "k", 8).Allowed {
		t.Fatal("advertised approximate retry")
	}
}

func TestSeededRetryContract(t *testing.T) {
	for _, algorithm := range algorithms {
		t.Run(string(algorithm), func(t *testing.T) {
			random := rand.New(rand.NewSource(20261223))
			now := time.UnixMicro(250)
			config := Config{Algorithm: algorithm, Limit: 7, Window: 5 * time.Millisecond, Clock: func() time.Time { return now }}
			if algorithm == TokenBucket || algorithm == LeakyBucket || algorithm == GCRA {
				config.Burst = 4
			}
			limiter, err := New(config)
			if err != nil {
				t.Fatal(err)
			}
			defer limiter.Close()
			normalized, _ := config.Normalize()
			for i := 0; i < 400; i++ {
				now = now.Add(time.Duration(random.Intn(1700)) * time.Microsecond)
				cost := 1 + random.Int63n(normalized.Capacity())
				decision := request(t, limiter, "key", cost)
				if decision.Remaining < 0 || decision.Remaining > normalized.Capacity() || decision.ResetAt.Before(now) {
					t.Fatalf("invalid metadata at step %d: %+v", i, decision)
				}
				if decision.Allowed {
					if decision.RetryAfter != 0 {
						t.Fatal("admission has retry delay")
					}
					continue
				}
				if decision.RetryAfter <= 0 {
					t.Fatal("denial has no retry delay")
				}
				now = now.Add(decision.RetryAfter - time.Microsecond)
				if request(t, limiter, "key", cost).Allowed {
					t.Fatalf("step %d admitted before RetryAfter", i)
				}
				now = now.Add(time.Microsecond)
				if !request(t, limiter, "key", cost).Allowed {
					t.Fatalf("step %d denied at RetryAfter", i)
				}
			}
		})
	}
}

func TestLogAgainstNaiveRollingQuota(t *testing.T) {
	limiter, now := fixture(t, SlidingWindowLog, 10, time.Second)
	type accepted struct {
		at   time.Time
		cost int64
	}
	history := map[string][]accepted{}
	random := rand.New(rand.NewSource(41))
	for i := 0; i < 800; i++ {
		*now = now.Add(time.Duration(random.Intn(100000)) * time.Microsecond)
		key := []string{"a", "b", "c"}[random.Intn(3)]
		cost := int64(1 + random.Intn(10))
		used := int64(0)
		for _, event := range history[key] {
			if event.at.After(now.Add(-time.Second)) {
				used += event.cost
			}
		}
		want := used+cost <= 10
		decision := request(t, limiter, key, cost)
		if want {
			history[key] = append(history[key], accepted{*now, cost})
			used += cost
		}
		if decision.Allowed != want || decision.Remaining != 10-used {
			t.Fatalf("step %d: got %+v, used=%d want=%t", i, decision, used, want)
		}
	}
}

func TestConcurrentKeyCapacity(t *testing.T) {
	now := time.Unix(0, 0)
	limiter, err := New(Config{Algorithm: TokenBucket, Limit: 1, Window: time.Second, MaxKeys: 8, Clock: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer limiter.Close()
	var admitted atomic.Int64
	var capacityErrors atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("key:%d", i)
			decision, err := limiter.Allow(context.Background(), key)
			if errors.Is(err, ErrCapacity) {
				capacityErrors.Add(1)
				return
			}
			if err != nil || !decision.Allowed {
				t.Errorf("unexpected decision: %+v %v", decision, err)
				return
			}
			admitted.Add(1)
			decision, err = limiter.Allow(context.Background(), key)
			if err != nil || decision.Allowed {
				t.Errorf("active state evicted: %+v %v", decision, err)
			}
		}(i)
	}
	wg.Wait()
	if admitted.Load() != 8 || capacityErrors.Load() != 24 || limiter.Stats().Keys != 8 {
		t.Fatalf("admitted=%d capacity_errors=%d keys=%d", admitted.Load(), capacityErrors.Load(), limiter.Stats().Keys)
	}
}
