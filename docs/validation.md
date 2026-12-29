# Validation status

Last full local run: 2026-12-29, Go 1.25.5, darwin/arm64, Redis 8.6.3.
`bash scripts/check.sh` finished with `PASS: all checks completed`.

## Checks

- **All modules:** formatting, `go mod tidy`, vet, normal tests and race tests pass
  for the core, `redisstore` and `benchmarks`.
- **Consumers:** separate temporary modules build against the core and the Redis
  adapter using local replaces.
- **Redis:** 2,808 Lua/Go oracle decisions match. Identical timestamps, two-client
  concurrent admission and real-time expiry also pass on private Redis processes.
- **Replay CLI:** all five sample traces give byte-identical JSON across repeated
  runs. `-h` exits 0 and invalid input exits 1.
- **HTTP example:** a live server admitted 100 requests, then returned 429 with
  `Retry-After`.
- **Application guide:** the README program compiles in a separate module, and its
  login, user and weighted export limits were exercised over HTTP.

| Package | Statement coverage |
| --- | ---: |
| Core | 95.5% |
| Middleware | 94.6% |
| Replay | 92.6% |
| CLI | 88.2% |

## What the tests establish

- All six policies: exact boundaries, weighted costs, independent keys, impossible
  costs, refill, expiration, clock rollback and capacity preservation.
- Retry contract: 400 seeded decisions per policy. Each denial stays denied one
  microsecond before RetryAfter and admits at RetryAfter.
- The exact sliding log matches a brute-force rolling history over 800 requests.
- 1,000 goroutines with cost 2 admit exactly 100 units for each policy. Concurrent
  new keys never exceed the key cap.
- Middleware ignores forged forwarded headers, normalizes peer IPs and fails closed.

## Remaining release checks

- Confirm GitHub Actions passes on the exact release commit.
- Publish the tags, then verify library and CLI installation from them. See the
  [release checklist](releasing.md).

Redis Cluster, multi-region consistency, failover and durability are outside the
tested scope.

## Reproduce

```sh
bash scripts/check.sh --core
bash scripts/check.sh

# Run benchmarks separately and serially, without the race detector:
go test -run '^$' -bench BenchmarkMemory -benchmem -benchtime=1s -count=3 .
(cd benchmarks && go test -run '^$' -bench BenchmarkTokenBucket -benchmem -benchtime=1s -count=3)
(cd redisstore && TRAFIK_REDIS_TEST=1 go test -run '^$' -bench BenchmarkRedis -benchmem -benchtime=1s -count=3)
```

Full verification requires dependency downloads, Python 3, a redis-server executable
and permission to bind its isolated Unix socket. Redis tests use two independent
clients and fresh private processes with TCP/persistence disabled. They never
accept a production URL, reuse an existing service, or flush databases.

The Redis oracle's deterministic cases substitute only the clock source and
exercise real hash/ordered-set operations; separate expiry tests use server TIME.
It supplements the go-redis suite and does not replace client integration checks.
