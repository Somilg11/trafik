<p align="center">
  <a href="https://ascii.rest/banner/?text=trafik">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://ascii.rest/banner/trafik.dark.svg?color=22d3ee,60a5fa&amp;font=slim&amp;shadow=rounded&amp;speed=slow&amp;art=go&amp;size=l">
      <img alt="trafik, rate limiting for Go" src="https://ascii.rest/banner/trafik.svg?color=0284c7,2563eb&amp;font=slim&amp;shadow=rounded&amp;speed=slow&amp;art=go&amp;size=l" width="640">
    </picture>
  </a>
</p>

**Rate limiting for Go, with deterministic traffic replay.**

Add per-user, per-key or per-IP admission control in a few lines. Choose from six
algorithms, keep quota in bounded memory or share it through Redis, and replay
traffic before choosing a policy. The core library has no third-party dependencies.

[How it works](#how-it-works) · [Quick start](#quick-start) ·
[Application guide](#use-trafik-in-your-application) · [Algorithms](#choose-an-algorithm) ·
[HTTP](#http-middleware) · [Redis](#shared-quotas-with-redis) ·
[Replay](#deterministic-traffic-replay) · [Contributing](CONTRIBUTING.md) · [MIT](LICENSE)

## Why trafik?

- **Six policies:** fixed window, exact sliding log, approximate sliding counter,
  token bucket, leaky admission meter and GCRA.
- **A small API:** `New`, `Allow` and weighted `AllowN`, using `context.Context`
  and `time.Duration`.
- **Useful decisions:** admission, whole-unit remaining capacity, cost-specific
  retry delay and full-reset time. Denial and storage failure are different outcomes.
- **Bounded local storage:** goroutine-safe decisions, safe expiration and a
  configurable key cap. Active quota state is never evicted to admit another key.
- **Optional shared storage:** one atomic Redis Lua decision using server time,
  unique same-timestamp log events and isolated namespaces/policies.
- **Deterministic experiments:** a local CLI runs the actual algorithms against
  identical CSV/JSON traffic with an injected clock. No live service or frontend.

trafik is a library. It does not host an API gateway, queue requests, or provide
an administrative service.

## How it works

Your code depends on one `Limiter` interface. Storage can change without changing
handlers. The replay CLI uses the same memory implementation with a controlled clock.

```mermaid
flowchart LR
    Client([Client]) --> MW[HTTP middleware]
    Code[Your Go code] --> API
    MW --> API{{Limiter interface}}
    API --> Mem[Memory store<br/>one process]
    API --> Red[Redis store<br/>shared quota]
    Mem --> Pol[Six policies in Go]
    Red --> Lua[Six policies in one Lua script]
    Lua --> DB[(Redis)]
    Trace[CSV or JSON trace] --> CLI[Replay CLI]
    CLI -->|injected clock| Mem
```

Each HTTP request ends in one of four outcomes:

```mermaid
flowchart TD
    A[Request] --> B{Identity valid?}
    B -->|No| C[400 Bad Request]
    B -->|Yes| D[Allow]
    D --> E{Limiter error?}
    E -->|Yes| F[503 Service Unavailable]
    E -->|No| G{Quota available?}
    G -->|No| H[429 with Retry-After<br/>quota unchanged]
    G -->|Yes| I[Spend quota and call handler]
```

With Redis, several application instances share one quota. Each decision is atomic:

```mermaid
sequenceDiagram
    participant A as App instance A
    participant R as Redis
    participant B as App instance B
    Note over R: One unit left for user 42
    A->>R: EVAL decision.lua
    R->>R: Read time and state, decide, save, set expiry
    R-->>A: allowed, remaining 0
    B->>R: EVAL decision.lua
    R->>R: Read time and state, decide, save, set expiry
    R-->>B: denied, retry delay
```

## Install

Requires **Go 1.25.5 or newer**. The core module is
[`github.com/Somilg11/trafik`](go.mod).

```sh
# In your application module:
go get github.com/Somilg11/trafik@v0.1.0

# Optional replay executable:
go install github.com/Somilg11/trafik/cmd/trafik@v0.1.0
```

From a local checkout, try it immediately:

```sh
go run ./examples/plain
go run ./cmd/trafik -input testdata/boundary-burst.csv -limit 10 -window 1s
```

See the [release checklist](docs/releasing.md) and Go's
[module dependency guide](https://go.dev/doc/modules/managing-dependencies).

## Quick start

```go
package main

import (
    "context"
    "fmt"
    "log"
    "time"

    "github.com/Somilg11/trafik"
)

func main() {
    limiter, err := trafik.New(trafik.Config{
        Algorithm: trafik.TokenBucket,
        Limit:     100,
        Window:    time.Minute,
        Burst:     20,
    })
    if err != nil {
        log.Fatal(err)
    }
    defer limiter.Close()

    decision, err := limiter.Allow(context.Background(), "user:123")
    if err != nil {
        log.Printf("limiter unavailable: %v", err)
        return
    }
    if !decision.Allowed {
        log.Printf("quota exhausted; retry after %s", decision.RetryAfter)
        return
    }
    fmt.Printf("request admitted; %d units remaining\n", decision.Remaining)
}
```

Reuse the limiter across requests. This example starts with 20 units of capacity
and refills at 100 units per minute. `Burst` is total immediate capacity, not an
extra allowance added to `Limit`. Always check the error before using a decision.

For expensive operations, call `AllowN(ctx, "user:123", 5)`. That spends five units
on admission. Costs must be positive and no greater than the policy's immediate
capacity. Impossible costs return `ErrInvalidCost`; they do not wait or spend quota.

Runnable examples: [plain Go](examples/plain/main.go),
[weighted GoDoc example](example_test.go), and [HTTP server](examples/http/main.go).
Read the [public types](trafik.go) or run `go doc github.com/Somilg11/trafik` locally.

## Use trafik in your application

This guide adds three limits to an HTTP API: login attempts per IP, API requests per
user, and a higher cost for an expensive export.

### 1. Add the module

```sh
go get github.com/Somilg11/trafik@v0.1.0
```

### 2. Add limits to your routes

Create each limiter once at startup and reuse it. Creating one per request would
give every request a fresh quota.

<!-- app-guide -->
```go
package main

import (
    "context"
    "errors"
    "log"
    "net/http"
    "strconv"
    "time"

    "github.com/Somilg11/trafik"
    "github.com/Somilg11/trafik/middleware"
)

type userKey struct{}

// authenticate stands in for your real session, JWT or API-key check.
func authenticate(next http.Handler) http.Handler {
    users := map[string]string{"Bearer demo-token": "user:42"}
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        user, ok := users[r.Header.Get("Authorization")]
        if !ok {
            http.Error(w, "unauthorized", http.StatusUnauthorized)
            return
        }
        next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
    })
}

// userID gives the limiter the identity verified by authenticate.
func userID(r *http.Request) (string, error) {
    user, ok := r.Context().Value(userKey{}).(string)
    if !ok {
        return "", errors.New("missing authenticated user")
    }
    return user, nil
}

// export spends 10 units of the user's API quota instead of 1.
func export(limiter trafik.Limiter) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {
        user, err := userID(r)
        if err != nil {
            http.Error(w, "unauthorized", http.StatusUnauthorized)
            return
        }
        decision, err := limiter.AllowN(r.Context(), user, 10)
        if err != nil {
            http.Error(w, "rate limiter unavailable", http.StatusServiceUnavailable)
            return
        }
        if !decision.Allowed {
            seconds := int64((decision.RetryAfter + time.Second - 1) / time.Second)
            w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
            http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
            return
        }
        w.Write([]byte("export ready\n"))
    }
}

func reply(text string) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(text + "\n")) }
}

func main() {
    // 100 units per minute, with at most 20 available at once.
    api, err := trafik.New(trafik.Config{
        Algorithm: trafik.TokenBucket, Limit: 100, Window: time.Minute, Burst: 20,
    })
    if err != nil {
        log.Fatal(err)
    }
    defer api.Close()

    // Never more than 5 attempts in any rolling minute.
    login, err := trafik.New(trafik.Config{
        Algorithm: trafik.SlidingWindowLog, Limit: 5, Window: time.Minute,
    })
    if err != nil {
        log.Fatal(err)
    }
    defer login.Close()

    limitUser := middleware.New(api, userID)
    limitIP := middleware.New(login, middleware.RemoteIP)

    mux := http.NewServeMux()
    mux.Handle("POST /login", limitIP(reply("login checked")))
    mux.Handle("GET /items", authenticate(limitUser(reply("items"))))
    mux.Handle("GET /export", authenticate(export(api)))

    server := &http.Server{Addr: "127.0.0.1:8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
    log.Print(server.ListenAndServe())
}
```

`authenticate` must wrap the limiter so the user is known first. `/export` calls
`AllowN` directly and skips the middleware, which would charge one more unit.

### 3. Try it

```sh
# The first 5 login attempts return 200 and the sixth returns 429.
for i in 1 2 3 4 5 6; do
  curl -s -o /dev/null -w '%{http_code}\n' -X POST http://127.0.0.1:8080/login
done

curl -i -H 'Authorization: Bearer demo-token' http://127.0.0.1:8080/items
curl -i -H 'Authorization: Bearer demo-token' http://127.0.0.1:8080/export
```

### 4. Prepare for production

- **More than one instance:** memory limits apply per process, so three instances
  allow up to three times the quota. Replace `trafik.New` with
  [`redisstore.New`](#shared-quotas-with-redis). Both satisfy `trafik.Limiter`, so
  the handlers stay the same. The caller closes the Redis client.
- **Behind a proxy:** `RemoteIP` sees the proxy's address. Supply a `KeyFunc` that
  reads the client IP only from a proxy you trust.
- **Choosing numbers:** export real traffic to CSV and run the
  [replay CLI](#deterministic-traffic-replay) before enforcing a limit.
- **Outages:** the middleware returns 503 when the limiter fails. To let requests
  through instead, call `Allow` yourself and handle the error.

## Configuration and decision contract

| Config field | Meaning and validation |
| --- | --- |
| `Algorithm` | One of the six constants below. Required. |
| `Limit` | Units per `Window`, from 1 through 1,000,000. |
| `Window` | A whole number of microseconds, from 1 microsecond through 1 hour. |
| `Burst` | Total capacity for token bucket, leaky bucket and GCRA. Zero defaults to `Limit`; maximum 1,000,000. Window policies require zero. |
| `MaxKeys` | Memory key capacity. Zero defaults to 10,000; negative values are invalid. Must be unset for Redis. |
| `Clock` | Optional concurrency-safe clock for tests/replay. Disables real-time memory cleanup; must be unset for Redis. |

`Allow` costs one unit; `AllowN` accepts an `int64` cost. Keys contain 1 to 1024
bytes. Configuration is immutable after construction. Precision is one microsecond;
scaled integer arithmetic avoids accumulating fractional-token rounding errors.

| Decision field | Meaning |
| --- | --- |
| `Allowed` | Work was admitted. A quota denial has `Allowed=false` and a nil error. |
| `Remaining` | Maximum whole cost immediately admissible after this decision. Defined for every policy; approximate for sliding counter. |
| `RetryAfter` | Zero on admission. On denial, the earliest delay for this request's cost, assuming no intervening requests. It is not a reservation. |
| `ResetAt` | When retained debt/history becomes irrelevant if no more requests arrive. This can be later than the next available unit. |

Rejected requests **never consume quota**. They may prune expired history, refill
credit, drain debt or update the rollback watermark. Invalid requests do not touch
quota state. Fixed and sliding counters align to Unix-epoch window boundaries.
The exact rolling log retains events in `(now - Window, now]`, expiring an event
at equality.

Errors are separate from denial: `ErrInvalidConfig`, `ErrInvalidCost`,
`ErrInvalidKey`, `ErrCapacity`, `ErrClosed`, context errors, and wrapped Redis
errors. Use `errors.Is` for sentinel/context errors. A decision returned with an
error must never grant access. A completed admission is not undone by later
context cancellation.

## Choose an algorithm

Let `E` be retained admission events for one key. Costs in the table exclude
synchronization, expiration indexing and network transport.

| Constant | Policy work | State per key | Burst behavior and use case |
| --- | --- | --- | --- |
| `FixedWindow` | O(1) | O(1) | Simple aligned quotas. Nearly `2*Limit` can pass across a boundary. |
| `SlidingWindowLog` | O(E) worst case | O(E) | Exact quota in every rolling window. Useful for strict quotas with modest limits. |
| `SlidingWindowCounter` | O(1) | O(1) | Weights the previous aligned counter by overlap. Small memory footprint, approximate rolling quota. |
| `TokenBucket` | O(1) | O(1) | Starts full and refills at `Limit/Window`. Useful for APIs allowing short bursts. |
| `LeakyBucket` | O(1) | O(1) | Adds work debt and drains it at `Limit/Window`. Immediate admission meter, without a request queue. |
| `GCRA` | O(1) | O(1) | Virtual arrival time with burst tolerance. Compact pacing state. |

The exact log stores one event per accepted request, including its weight, rather
than one event per cost unit. At most `Limit` accepted events remain per key.
The Go implementation scans/compacts its slice; Redis adds O(log E) ordered-set
insert/removal work and up to O(E log E) cleanup. Large exact logs can block Redis
while their script executes.

Sliding counter assumes a uniform distribution in the previous window. Uneven
traffic can make it over-admit or under-admit relative to an exact rolling log.
Its `ResetAt` can be the end of the following window.

Token bucket stores credit, leaky bucket stores debt, and GCRA stores virtual
arrival time. Token and leaky meters have equivalent continuous admission envelopes
for equal settings. GCRA uses `ceil(WindowMicroseconds/Limit)` as its unit interval,
so rounding can lower its realized rate, especially for sub-microsecond unit
intervals. For unit costs its conventional tolerance is `(Burst-1)*interval`.

No policy is universally best or fastest. Pick the admission semantics you need,
then use replay and representative benchmarks to assess the trade-offs.

## Memory storage and lifecycle

`New` returns a goroutine-safe `*trafik.Memory`. One mutex serializes admission,
mutation, cleanup and key-capacity checks. Use one instance per policy/state domain;
separate instances do not share quota.

`MaxKeys` defaults to 10,000. If all slots hold active quota, a new identity returns
`ErrCapacity`. The limiter never silently evicts active state. Exact-log memory
also scales with admissions per key, so choose conservative limits and key caps.

An indexed expiration heap adds O(log K) updates for K retained keys, plus
O(X log K) when expiring X keys. A self-stopping timer also reclaims idle storage,
with roughly one second of cleanup slack under normal scheduling. Call `Close`
when retiring the limiter. It stops cleanup and clears state; later admissions
return `ErrClosed`.

`Prune` explicitly removes expired keys. `Stats` returns retained keys and logical
entries: one per key plus one per retained log event. Entries are not bytes or
Go slice capacity. A custom `Clock` disables the real-time timer; `Allow`, `Prune`
and `Stats` then reclaim state using that clock.

Memory clamps clock rollback to a limiter-wide high watermark, including after
expiration. Redis clamps each retained key to its last observation and cannot
remember expired keys' watermarks. Forward jumps advance policy time. Keep clocks
stable; neither backend supplies a distributed monotonic clock.

## HTTP middleware

Import `github.com/Somilg11/trafik/middleware` and wrap your existing handler:

```go
handler := middleware.New(limiter, middleware.RemoteIP)(yourHandler)
```

[The complete HTTP example](examples/http/main.go) includes server setup. Supply
a `middleware.KeyFunc` to extract an authenticated user ID or API-key identity
instead of an IP. Authentication must run before identity-based limiting.

| Outcome | HTTP behavior |
| --- | --- |
| Admission | Calls the wrapped handler. |
| Quota denial | 429, with `Retry-After` rounded up to whole seconds. |
| Limiter/storage failure | 503, including exhausted memory key capacity. |
| Invalid identity/extractor error | 400, without a storage decision. |

`RemoteIP` uses the canonical direct TCP peer, preserving IPv6 zone IDs. It ignores
`Forwarded` and `X-Forwarded-For`. Behind a proxy, supply an extractor with an explicit
trusted-proxy policy; otherwise clients share the proxy's identity. Never trust
arbitrary forwarded headers, and avoid logging raw secret API keys.

## Shared quotas with Redis

The adapter is a separate module, keeping go-redis out of core-only applications:

```sh
# In your application module:
go get github.com/Somilg11/trafik/redisstore@v0.1.0
```

Use `github.com/redis/go-redis/v9` and `github.com/Somilg11/trafik/redisstore`.
Create a caller-owned client and pass it to `redisstore.New`:

```go
client := redis.NewClient(&redis.Options{
    Addr:                  "127.0.0.1:6379",
    MaxRetries:            -1,
    ContextTimeoutEnabled: true,
    DialTimeout:           time.Second,
    ReadTimeout:           time.Second,
    WriteTimeout:          time.Second,
})
defer client.Close()

limiter, err := redisstore.New(client, "my-app:production", trafik.Config{
    Algorithm: trafik.SlidingWindowLog,
    Limit:     100,
    Window:    time.Minute,
})
if err != nil {
    return err
}
// Use limiter.Allow(ctx, key), checking its error before granting access.
```

`New` validates without contacting Redis. Disable go-redis retries with
`MaxRetries: -1`; the constructor rejects clients configured to retry. Set explicit
timeouts and `ContextTimeoutEnabled: true`. Redis does not accept memory-only
`Clock` or `MaxKeys`. See the [adapter guide](redisstore/README.md) and
[pinned go-redis source](https://github.com/redis/go-redis/tree/v9.17.2).

Every decision reads Redis server time and performs admission, mutation, event
pruning, sequence allocation and expiry in one [Lua EVAL](https://redis.io/docs/latest/commands/eval/).
Sequence members preserve same-timestamp events. Namespace, normalized policy and
identity hashes isolate keys. Identical namespaces/policies intentionally share
quota; changing a policy creates fresh state, so coordinate rollouts.

Use one authoritative Redis deployment shared by application instances. Redis
Cluster and multi-region consistency are not supported or tested. Configure
[`noeviction`](https://redis.io/docs/latest/develop/reference/eviction/): active-key
eviction, manual deletion, lost persistence or stale failover can reset quota.
Lua isolation does not provide durable replication, arbitrary-error rollback or
exactly-once delivery.

Outages return errors. A timeout or cancellation can occur **after a mutation
commits**. Do not blindly retry: a second attempt could charge the same logical
request twice. This version does not provide idempotency keys. HTTP middleware
fails closed with 503 when a Redis decision errors.

## Deterministic traffic replay

Run six isolated memory limiters against one ordered trace, using an injected
clock and the actual algorithm implementations:

```sh
go run ./cmd/trafik -input testdata/boundary-burst.csv -limit 10 -window 1s
go run ./cmd/trafik -input testdata/multi-user.json -limit 10 -window 1s -json
```

The installed executable uses the same flags: `trafik -input trace.csv`.
`trafik -h` lists options. Replay makes no network calls, never sleeps, and never
modifies a production limiter.

| Flag | Default | Meaning |
| --- | --- | --- |
| `-input` | Required | `.csv` or `.json` trace path. |
| `-limit` | `10` | Units per window; also initial capacity for all compared policies. |
| `-window` | `1s` | Quota window, subject to Config precision/range limits. |
| `-json` | `false` | Emit structured results instead of the terminal table. |

CSV uses the exact header `at_us,key,cost`. JSON uses an array of objects with
those fields; timestamps are required, and unknown fields/null traces are rejected.
`at_us` is a microsecond offset from the Unix epoch, between zero and one year.
Timestamps must be ordered; equal timestamps preserve input order. Costs must be
valid for every compared policy. Errors, including the default 10,000 active-key
cap, abort replay instead of being counted as quota denials.

```csv
at_us,key,cost
0,user:123,1
100000,user:123,5
```

```json
[{"at_us":0,"key":"user:123","cost":1},{"at_us":100000,"key":"user:123","cost":5}]
```

Samples: [steady](testdata/steady.csv), [burst](testdata/burst.csv),
[boundary burst](testdata/boundary-burst.csv), and uneven multi-user traffic in
[CSV](testdata/multi-user.csv) or [JSON](testdata/multi-user.json).

Actual boundary-burst output, with 10 requests just before a boundary and 10 at it:

```text
ALGORITHM               ALLOWED  REJECTED  REJECT %  PEAK ENTRIES  MEAN RETRY  MAX RETRY
fixed-window            20       0         0.00      1             0s          0s
sliding-window-log      10       10        50.00     11            999.999ms   999.999ms
sliding-window-counter  10       10        50.00     1             100ms       100ms
token-bucket            10       10        50.00     1             99.999ms    99.999ms
leaky-bucket            10       10        50.00     1             99.999ms    99.999ms
gcra                    10       10        50.00     1             99.999ms    99.999ms
```

All policies use `Limit/Window`; continuous policies use `Burst=Limit` to give
equal initial capacity. Their rolling/boundary semantics intentionally differ.
Counts are requests, not weighted units. Retry statistics include only denials.
Peak entries are retained logical entries sampled after each request, not bytes.
JSON retry delays are integer microseconds. Replay is not a wall-clock speed test.

## Tests, benchmarks and contributing

```sh
# Core checks, including a separate clean consumer with local module replace:
bash scripts/check.sh --core

# All three modules, real Redis integration and both consumer configurations:
bash scripts/check.sh
```

Full checks require dependency access, Python 3 and a local `redis-server` executable
with permission to bind a private Unix socket. Tests start disposable Redis
processes with TCP and persistence disabled. They never accept a production URL,
reuse an existing server or flush a database. Root `./...` excludes nested modules;
full checks cover those explicitly and fail rather than silently skip integration.

[GitHub Actions](.github/workflows/ci.yml) checks formatting, module hygiene, vet,
normal/race tests, consumers and real Redis behavior. The local
[validation report](docs/validation.md) records verified checks, coverage and
remaining release work.

See [measured benchmarks and raw output](docs/benchmarks.md) for all six memory
policies, an equivalent `golang.org/x/time/rate` token-bucket workload, and Redis
decisions over a local Unix socket. Memory and Redis workloads differ and should
not be compared directly.

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) for setup,
correctness expectations, safe Redis tests, performance reporting and PR guidance.
Maintainers can use the [v0.1.0 release checklist](docs/releasing.md).

## Project links

- [Source repository](https://github.com/Somilg11/trafik)
- [Issue tracker](https://github.com/Somilg11/trafik/issues)
- [Core API source and GoDoc](trafik.go)
- [Redis adapter](redisstore/README.md)
- [Examples](examples)
- [Architecture summary](docs/summary.md)
- [Benchmark results](docs/benchmarks.md)
- [Validation status](docs/validation.md)
- [Contributing](CONTRIBUTING.md)
- [MIT license](LICENSE)

Banner by [ascii.rest](https://ascii.rest/docs/readme/).
