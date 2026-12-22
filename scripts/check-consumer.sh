#!/usr/bin/env bash
# Verify public APIs from a clean consumer. --redis also resolves optional dependencies.
set -euo pipefail
with_redis=false
case "${1:-}" in
  '') ;;
  --redis) with_redis=true ;;
  *) printf 'Usage: bash scripts/check-consumer.sh [--redis]\n' >&2; exit 2 ;;
esac
if [ "$#" -gt 1 ]; then
  printf 'Usage: bash scripts/check-consumer.sh [--redis]\n' >&2
  exit 2
fi
repo=$(cd "$(dirname "$0")/.." && pwd)
consumer=$(mktemp -d "${TMPDIR:-/tmp}/trafik-consumer.XXXXXX")
trap 'rm -rf "$consumer"' EXIT
cd "$consumer"
go mod init example.com/trafik-consumer
go mod edit -require=github.com/Somilg11/trafik@v0.1.0
go mod edit "-replace=github.com/Somilg11/trafik=$repo"
cat > main.go <<'GO'
package main

import (
    "context"
    "net/http"
    "net/http/httptest"
    "time"

    "github.com/Somilg11/trafik"
    "github.com/Somilg11/trafik/middleware"
)

func main() {
    fixed := time.Unix(0, 0)
    limiter, err := trafik.New(trafik.Config{
        Algorithm: trafik.TokenBucket, Limit: 1, Window: time.Second,
        Clock: func() time.Time { return fixed },
    })
    if err != nil { panic(err) }
    defer limiter.Close()
    first, err := limiter.Allow(context.Background(), "consumer")
    if err != nil || !first.Allowed { panic("first request failed") }
    handler := middleware.New(limiter, func(*http.Request) (string, error) {
        return "consumer", nil
    })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        w.WriteHeader(http.StatusOK)
    }))
    response := httptest.NewRecorder()
    handler.ServeHTTP(response, httptest.NewRequest("GET", "/", nil))
    if response.Code != http.StatusTooManyRequests || response.Header().Get("Retry-After") != "1" {
        panic("consumer did not observe quota denial")
    }
}
GO
if [ "$with_redis" = true ]; then
  go mod edit -require=github.com/Somilg11/trafik/redisstore@v0.1.0
  go mod edit "-replace=github.com/Somilg11/trafik/redisstore=$repo/redisstore"
  cat > redis.go <<'GO'
package main

import (
    "context"
    "errors"
    "time"

    "github.com/Somilg11/trafik"
    "github.com/Somilg11/trafik/redisstore"
    "github.com/redis/go-redis/v9"
)

var _ trafik.Limiter = (*redisstore.Store)(nil)

func init() {
    client := redis.NewClient(&redis.Options{Network: "unix", Addr: "unused.sock", MaxRetries: -1})
    defer client.Close()
    limiter, err := redisstore.New(client, "consumer", trafik.Config{
        Algorithm: trafik.TokenBucket, Limit: 1, Window: time.Second,
    })
    if err != nil { panic(err) }
    if _, err := limiter.AllowN(context.Background(), "k", 2); !errors.Is(err, trafik.ErrInvalidCost) {
        panic("Redis adapter did not reject impossible cost before connecting")
    }
    ctx, cancel := context.WithCancel(context.Background())
    cancel()
    if _, err := limiter.Allow(ctx, "k"); !errors.Is(err, context.Canceled) {
        panic("Redis adapter did not reject canceled context before connecting")
    }
}
GO
fi
go mod tidy
go run .
if [ "$with_redis" = true ]; then
  printf 'PASS: separate consumer imports and constructs the optional Redis adapter\n'
fi
echo 'PASS: separate consumer imports trafik and middleware, admits once, then returns HTTP 429'
