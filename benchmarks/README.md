# Token-bucket workload comparison

This development-only module keeps x/time/rate out of the core module graph.
Both buckets use 100 units/second, capacity 20, one key, unit cost and synthetic
10ms arrival intervals. All requests should be admitted. trafik includes context,
key lookup, mutex, expiration heap and state allocation; x/time/rate is a single
unkeyed limiter. These costs are intentionally stated rather than presented as an
isolated algorithm comparison.

```sh
go mod tidy
go test -run '^$' -bench BenchmarkTokenBucket -benchmem -benchtime=1s -count=3
```

See [measured results](../docs/benchmarks.md). Run benchmarks serially, outside the
race detector. Redis has a separate benchmark in the optional adapter module and
must not be conflated with in-process timing.
