package trafik_test

import (
	"context"
	"fmt"
	"time"

	"github.com/Somilg11/trafik"
)

func ExampleNew() {
	limiter, err := trafik.New(trafik.Config{Algorithm: trafik.TokenBucket, Limit: 100, Window: time.Minute, Burst: 20})
	if err != nil {
		panic(err)
	}
	defer limiter.Close()
	decision, err := limiter.Allow(context.Background(), "user:123")
	if err != nil {
		panic(err)
	}
	fmt.Println(decision.Allowed, decision.Remaining)
	// Output: true 19
}

func ExampleMemory_AllowN() {
	limiter, err := trafik.New(trafik.Config{Algorithm: trafik.FixedWindow, Limit: 10, Window: time.Minute, Clock: func() time.Time { return time.Unix(0, 0) }})
	if err != nil {
		panic(err)
	}
	defer limiter.Close()
	first, _ := limiter.AllowN(context.Background(), "export:123", 7)
	second, _ := limiter.AllowN(context.Background(), "export:123", 4)
	fmt.Println(first.Allowed, second.Allowed, second.Remaining)
	// Output: true false 3
}
