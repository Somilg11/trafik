# Measured benchmarks

Measured locally on 2026-12-23 with Go 1.25.5, darwin/arm64, Apple M3,
GOMAXPROCS=8 (the default shown by Go's benchmark suffix). OS: Darwin 27.2.0.
RAM information was unavailable under sandbox permissions. Benchmark processes
ran serially, without the race detector. The developer machine was not CPU-pinned
or isolated from background activity, so these are illustrative local measurements.

All numbers below are actual medians of three one-second benchmark samples.
Raw samples, iteration counts and elapsed test times are retained in
[memory.txt](benchmarks/memory.txt) and [comparison.txt](benchmarks/comparison.txt).
Rounded allocation counts can conceal infrequent allocation; B/op is included.

## In-memory policies

One key, cost 1, quota 100 units/second, initial capacity 100, synthetic arrivals
10ms apart, no goroutine contention. Custom-clock cleanup is deterministic and
there is no background timer. The measured loop includes time advancement,
context handling, keyed lookup, locking, policy arithmetic, expiration and heap
updates. Constructor and Close are outside the timed region.

| Policy | Median ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| Fixed window | 95.63 | 1 | 0 |
| Sliding window log | 185.0 | 0 | 0 |
| Sliding window counter | 96.33 | 0 | 0 |
| Token bucket | 259.9 | 112 | 1 |
| Leaky bucket | 238.1 | 112 | 1 |
| GCRA | 248.5 | 112 | 1 |

The continuous-rate policies fully recover between arrivals in this workload.
Expiration removes their key state at each exact recovery time, so the following
request allocates a new state. This explains the per-operation allocation here.
These figures do not represent high-cardinality or contended production workloads.
The six-policy benchmark command took 26.143 seconds in total, including calibration.

```sh
go test -run '^$' -bench BenchmarkMemory -benchmem -benchtime=1s -count=3 .
```

## Equivalent token-bucket workload

100 units/second, capacity 20, one identity, unit cost, synthetic 10ms arrival
intervals. Both implementations admit every request. Comparison dependency:
`golang.org/x/time` v0.8.0. This cached version was available locally; it is not
claimed to be the latest version.

| Implementation | Median ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| trafik | 260.1 | 112 | 1 |
| golang.org/x/time/rate | 73.90 | 0 | 0 |

trafik includes a keyed store and expiration heap; x/time/rate is one unkeyed
bucket. This compares integration costs for the stated workload, not only the
algorithms' arithmetic. It is not evidence that one policy is universally better
or faster. The comparison command took 8.526 seconds including calibration.

```sh
cd benchmarks
go mod tidy
go test -run '^$' -bench BenchmarkTokenBucket -benchmem -benchtime=1s -count=3
```

## Redis

No Redis throughput or allocation results are published. The full local test
suite now passes against Redis 8.6.3, including race tests and the Lua/Go oracle.
That test run does not execute benchmarks. Redis benchmark code compiles, but its
measurements still need to be collected separately in a socket-enabled terminal.
The agent sandbox continues to deny private socket binding; Docker's daemon was
also unavailable during its checks.

The benchmark uses one private Redis server, a Unix socket, one key, cost 1 and
quota 1,000,000/second for each of six policies. It includes one EVAL round trip
and Lua script execution per iteration. Policy-time arrivals use actual Redis
server time, so throughput determines traffic timing. Inspect allowed/denied mix
before comparing runs; this is not equivalent to the synthetic memory workload.

Run independently, with a local redis-server executable and socket permissions:

```sh
cd redisstore
go mod tidy
TRAFIK_REDIS_TEST=1 go test -run '^$' -bench BenchmarkRedis -benchmem -benchtime=1s -count=3
```

Before publishing those results, record hardware, Go version, Redis version,
transport, cardinality, rate, cost, concurrency, allowed/denied mix and raw output.
Never substitute invented results or extrapolate these local timings to a networked service.
