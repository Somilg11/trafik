// This example admits weighted work for one user.
package main

import (
	"context"
	"log"
	"time"

	"github.com/Somilg11/trafik"
)

func main() {
	limiter, err := trafik.New(trafik.Config{Algorithm: trafik.TokenBucket, Limit: 100, Window: time.Minute, Burst: 20})
	if err != nil {
		log.Fatal(err)
	}
	defer limiter.Close()
	decision, err := limiter.AllowN(context.Background(), "user:123", 5)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("allowed=%t remaining=%d retry_after=%s reset_at=%s", decision.Allowed, decision.Remaining, decision.RetryAfter, decision.ResetAt.Format(time.RFC3339Nano))
}
