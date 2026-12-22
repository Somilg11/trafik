package benchmarks

import (
	"context"
	"testing"
	"time"

	"github.com/Somilg11/trafik"
	"golang.org/x/time/rate"
)

// Both implementations admit 100 units/sec with capacity 20. Each iteration
// advances a synthetic clock 10ms and makes a unit-cost request to one identity.
// trafik includes keyed-store, expiration-heap and context overhead; x/time/rate
// is a single unkeyed bucket. This compares integration costs, not just arithmetic.
func BenchmarkTokenBucket(b *testing.B) {
	b.Run("trafik", func(b *testing.B) {
		now := time.Unix(0, 0)
		l, err := trafik.New(trafik.Config{Algorithm: trafik.TokenBucket, Limit: 100, Window: time.Second, Burst: 20, Clock: func() time.Time { return now }})
		if err != nil {
			b.Fatal(err)
		}
		defer l.Close()
		ctx := context.Background()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			now = now.Add(10 * time.Millisecond)
			d, err := l.Allow(ctx, "key")
			if err != nil || !d.Allowed {
				b.Fatalf("%+v %v", d, err)
			}
		}
	})
	b.Run("x-time-rate", func(b *testing.B) {
		now := time.Unix(0, 0)
		l := rate.NewLimiter(100, 20)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			now = now.Add(10 * time.Millisecond)
			if !l.AllowN(now, 1) {
				b.Fatal("unexpected denial")
			}
		}
	})
}
