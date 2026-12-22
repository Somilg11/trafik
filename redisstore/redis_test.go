package redisstore

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Somilg11/trafik"
	"github.com/redis/go-redis/v9"
)

// Never accept a Redis URL from the environment. Each test/benchmark starts a
// disposable server on a private Unix socket, with TCP and persistence disabled.
func privateRedis(tb testing.TB) (*redis.Client, *redis.Client) {
	tb.Helper()
	if os.Getenv("TRAFIK_REDIS_TEST") != "1" {
		tb.Skip("set TRAFIK_REDIS_TEST=1 to start a private local redis-server")
	}
	binary, err := exec.LookPath("redis-server")
	if err != nil {
		tb.Fatal("redis-server required: ", err)
	}
	dir, err := os.MkdirTemp("", "trafik-redis-")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "redis.sock")
	log, err := os.Create(filepath.Join(dir, "redis.log"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { log.Close() })
	cmd := exec.Command(binary, "--port", "0", "--unixsocket", socket, "--unixsocketperm", "700", "--save", "", "--appendonly", "no", "--maxmemory-policy", "noeviction")
	cmd.Stdout = log
	cmd.Stderr = log
	if err = cmd.Start(); err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	newClient := func() *redis.Client {
		return redis.NewClient(&redis.Options{Network: "unix", Addr: socket, MaxRetries: -1, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second, ContextTimeoutEnabled: true})
	}
	a, b := newClient(), newClient()
	tb.Cleanup(func() { a.Close(); b.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(socket); err == nil {
			if err = a.Ping(context.Background()).Err(); err == nil {
				return a, b
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	tb.Fatal("private Redis did not start")
	return nil, nil
}

func TestValidation(t *testing.T) {
	if _, err := New(nil, "test", trafik.Config{}); err == nil {
		t.Fatal("nil client accepted")
	}
	client := redis.NewClient(&redis.Options{Addr: "invalid.invalid:1"})
	defer client.Close()
	if _, err := New(client, "test", trafik.Config{}); err == nil {
		t.Fatal("retrying client accepted")
	}
}

func TestConstructorValidation(t *testing.T) {
	client := redis.NewClient(&redis.Options{Network: "unix", Addr: filepath.Join(t.TempDir(), "unused.sock"), MaxRetries: -1})
	defer client.Close()
	valid := trafik.Config{Algorithm: trafik.TokenBucket, Limit: 10, Window: time.Second}
	for _, namespace := range []string{"", strings.Repeat("x", 129)} {
		if _, err := New(client, namespace, valid); err == nil {
			t.Fatal("invalid namespace accepted")
		}
	}
	for _, config := range []trafik.Config{
		{},
		{Algorithm: trafik.TokenBucket, Limit: 10, Window: time.Second, MaxKeys: 1},
		{Algorithm: trafik.TokenBucket, Limit: 10, Window: time.Second, Clock: time.Now},
	} {
		if _, err := New(client, "test", config); err == nil {
			t.Fatal("invalid Redis config accepted")
		}
	}
	if _, err := New(client, "test", valid); err != nil {
		t.Fatal(err)
	}
}

func TestTwoClientsQuota(t *testing.T) {
	a, b := privateRedis(t)
	for _, algorithm := range []trafik.Algorithm{trafik.FixedWindow, trafik.SlidingWindowLog, trafik.SlidingWindowCounter, trafik.TokenBucket, trafik.LeakyBucket, trafik.GCRA} {
		t.Run(string(algorithm), func(t *testing.T) {
			config := trafik.Config{Algorithm: algorithm, Limit: 100, Window: time.Hour}
			first, err := New(a, "concurrent-"+string(algorithm), config)
			if err != nil {
				t.Fatal(err)
			}
			second, err := New(b, "concurrent-"+string(algorithm), config)
			if err != nil {
				t.Fatal(err)
			}
			// Aligned counters could reset at a real hour boundary. The test refuses to
			// pretend this is deterministic if run within five seconds of that boundary.
			server, err := a.Time(context.Background()).Result()
			if err != nil {
				t.Fatal(err)
			}
			if time.Hour-server.Sub(server.Truncate(time.Hour)) < 5*time.Second {
				t.Skip("too close to real aligned boundary; deterministic boundary tests cover this")
			}
			var admitted atomic.Int64
			var wg sync.WaitGroup
			for i := 0; i < 200; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					store := first
					if i%2 != 0 {
						store = second
					}
					d, err := store.Allow(context.Background(), "shared")
					if err != nil {
						t.Error(err)
						return
					}
					if d.Allowed {
						admitted.Add(1)
					}
				}(i)
			}
			wg.Wait()
			if admitted.Load() != 100 {
				t.Fatalf("admitted %d", admitted.Load())
			}
			d, err := second.Allow(context.Background(), "independent")
			if err != nil || !d.Allowed {
				t.Fatalf("key isolation %+v %v", d, err)
			}
		})
	}
}

func TestPolicyAndNamespaceIsolation(t *testing.T) {
	client, _ := privateRedis(t)
	ctx := context.Background()
	for _, tc := range []struct {
		namespace string
		limit     int64
	}{{"one", 1}, {"two", 1}, {"one", 2}} {
		store, err := New(client, tc.namespace, trafik.Config{Algorithm: trafik.TokenBucket, Limit: tc.limit, Window: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		d, err := store.AllowN(ctx, "same", tc.limit)
		if err != nil || !d.Allowed {
			t.Fatalf("isolation: %+v %v", d, err)
		}
		d, err = store.Allow(ctx, "same")
		if err != nil || d.Allowed {
			t.Fatalf("exhaustion: %+v %v", d, err)
		}
	}
}

func TestScriptsAgainstMemory(t *testing.T) {
	a, b := privateRedis(t)
	// Only the TIME source is substituted in this test. The admission, storage,
	// pruning and expiry code is exactly the embedded production Lua script.
	// A private real Redis executes all hash/zset operations, with two clients.
	clockLine := "local clock = redis.call('TIME')"
	if strings.Count(source, clockLine) != 1 {
		t.Fatal("clock seam changed")
	}
	deterministic := strings.Replace(source, clockLine, "local clock = {ARGV[6], ARGV[7]}", 1)
	events := []struct {
		at   int64
		key  string
		cost int64
	}{
		{0, "k", 3}, {0, "k", 7}, {0, "k", 1}, {0, "other", 10},
		{999999, "k", 10}, {1000000, "k", 10}, {1000000, "k", 1},
		{1100000, "k", 2}, {1099999, "k", 1}, // rollback on a retained key
		{1500000, "k", 5}, {1999999, "k", 10}, {2000000, "k", 10},
		{4000000, "k", 10}, {4000000, "k", 1},
	}
	for _, algorithm := range []trafik.Algorithm{trafik.FixedWindow, trafik.SlidingWindowLog, trafik.SlidingWindowCounter, trafik.TokenBucket, trafik.LeakyBucket, trafik.GCRA} {
		t.Run(string(algorithm), func(t *testing.T) {
			now := time.Unix(0, 0)
			c := trafik.Config{Algorithm: algorithm, Limit: 10, Window: time.Second, Clock: func() time.Time { return now }}
			memory, err := trafik.New(c)
			if err != nil {
				t.Fatal(err)
			}
			defer memory.Close()
			normalized, _ := c.Normalize()
			// The synthetic trace advances faster than wall time. Delete only this
			// test's known state once ResetAt has elapsed, mirroring server expiration.
			resets := map[string]int64{}
			highWater := int64(0)
			for i, event := range events {
				if event.at > highWater {
					highWater = event.at
				}
				now = time.UnixMicro(event.at)
				keys := []string{fmt.Sprintf("oracle:%s:%s:state", algorithm, event.key), fmt.Sprintf("oracle:%s:%s:events", algorithm, event.key)}
				client := a
				if i%2 != 0 {
					client = b
				}
				if reset, ok := resets[event.key]; ok && reset <= highWater {
					if err := client.Del(context.Background(), keys...).Err(); err != nil {
						t.Fatal(err)
					}
				}
				want, err := memory.AllowN(context.Background(), event.key, event.cost)
				if err != nil {
					t.Fatal(err)
				}
				got, err := client.Eval(context.Background(), deterministic, keys, string(algorithm), 10, 1_000_000, normalized.Burst, event.cost, event.at/1_000_000, event.at%1_000_000).Int64Slice()
				if err != nil {
					t.Fatal(err)
				}
				allowed := int64(0)
				if want.Allowed {
					allowed = 1
				}
				if len(got) != 4 || got[0] != allowed || got[1] != want.Remaining || got[2] != want.RetryAfter.Microseconds() || got[3] != want.ResetAt.UnixMicro() {
					t.Fatalf("event %d: got %v want %+v", i, got, want)
				}
				resets[event.key] = got[3]
				if algorithm == trafik.SlidingWindowLog && i == 1 {
					if n := client.ZCard(context.Background(), keys[1]).Val(); n != 2 {
						t.Fatalf("same-timestamp events overwritten: %d", n)
					}
				}
			}
		})
	}
}

func TestExpiry(t *testing.T) {
	a, b := privateRedis(t)
	for _, algorithm := range []trafik.Algorithm{trafik.FixedWindow, trafik.SlidingWindowLog, trafik.SlidingWindowCounter, trafik.TokenBucket, trafik.LeakyBucket, trafik.GCRA} {
		t.Run(string(algorithm), func(t *testing.T) {
			config := trafik.Config{Algorithm: algorithm, Limit: 1, Window: 20 * time.Millisecond}
			first, err := New(a, "expiry-"+string(algorithm), config)
			if err != nil {
				t.Fatal(err)
			}
			second, err := New(b, "expiry-"+string(algorithm), config)
			if err != nil {
				t.Fatal(err)
			}
			d, err := first.Allow(context.Background(), "k")
			if err != nil || !d.Allowed {
				t.Fatalf("%+v %v", d, err)
			}
			time.Sleep(80 * time.Millisecond)
			keys, err := a.Keys(context.Background(), first.prefix+"*").Result()
			if err != nil || len(keys) != 0 {
				t.Fatalf("expired keys: %v %v", keys, err)
			}
			d, err = second.Allow(context.Background(), "k")
			if err != nil || !d.Allowed {
				t.Fatalf("expired: %+v %v", d, err)
			}
		})
	}
}

func TestUnavailableAndCanceled(t *testing.T) {
	// A private unused Unix socket cannot target production Redis.
	client := redis.NewClient(&redis.Options{Network: "unix", Addr: filepath.Join(t.TempDir(), "missing.sock"), MaxRetries: -1, DialTimeout: 20 * time.Millisecond})
	defer client.Close()
	store, err := New(client, "outage", trafik.Config{Algorithm: trafik.TokenBucket, Limit: 1, Window: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	d, err := store.Allow(context.Background(), "k")
	if err == nil || d.Allowed {
		t.Fatalf("outage granted access: %+v %v", d, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.Allow(ctx, "k"); err == nil {
		t.Fatal("canceled request succeeded")
	}
	if _, err := store.AllowN(context.Background(), "k", 2); err != trafik.ErrInvalidCost {
		t.Fatal(err)
	}
}

func BenchmarkRedis(b *testing.B) {
	a, _ := privateRedis(b)
	for _, algorithm := range []trafik.Algorithm{trafik.FixedWindow, trafik.SlidingWindowLog, trafik.SlidingWindowCounter, trafik.TokenBucket, trafik.LeakyBucket, trafik.GCRA} {
		b.Run(string(algorithm), func(b *testing.B) {
			store, err := New(a, "benchmark-"+string(algorithm), trafik.Config{Algorithm: algorithm, Limit: 1_000_000, Window: time.Second})
			if err != nil {
				b.Fatal(err)
			}
			ctx := context.Background()
			b.ReportAllocs()
			b.ResetTimer()
			admitted := 0
			for i := 0; i < b.N; i++ {
				d, err := store.Allow(ctx, "key")
				if err != nil {
					b.Fatal(err)
				}
				if d.Allowed {
					admitted++
				}
			}
			b.StopTimer()
			b.ReportMetric(100*float64(admitted)/float64(b.N), "allowed-%")
		})
	}
}
