# Architecture and interview preparation

## Architecture

The root `trafik` package exposes Config, Decision, a two-method Limiter interface,
and the concrete bounded Memory implementation. It has no runtime dependencies.
`middleware` depends on that interface, not on a storage implementation.
`redisstore` is a separate optional module using go-redis; `benchmarks` isolates the
x/time/rate development dependency. `internal/replay` invokes the same real Memory
implementation with an injected clock, and `cmd/trafik` handles input/output only.

A policy is immutable after construction. Namespace and policy fingerprints isolate
Redis state, so changing a policy starts a fresh quota domain. This prevents mixed
encodings but requires coordinated configuration rollouts. Each memory instance is
already one policy domain. Multiple memory instances do not share quota.

## Algorithm reasoning

Fixed window stores an aligned start and current count. It resets at equality and
is cheap, but a boundary allows two whole quotas almost back-to-back.

Exact sliding log retains accepted `(timestamp, cost)` events in `(now-W, now]`.
It removes costs at timestamps `<= now-W` and admits only if the sum plus the new
cost is within Limit. Weighted requests remain one event, and rejected requests do
not create events. RetryAfter expires enough weighted events, not just the oldest.
Go slice compaction has O(E) worst-case work. Redis ordered-set work can be more
expensive. A strict log is a poor choice for huge per-key quotas.

Sliding counter keeps previous and current aligned counts. Its estimated used
quota is `current + previous*(1-elapsed/W)`. Integer scaled arithmetic avoids drift.
The estimate assumes a uniform previous window. Traffic concentrated near either
edge can make it over-admit or under-admit compared with an exact log. A retry may
occur in this window or require waiting for the next counter to decay.

Token bucket stores credit in `cost * WindowMicroseconds` units, capped at
`Burst * WindowMicroseconds`. Elapsed microseconds add `elapsed * Limit` credit.
Leaky bucket stores the dual work debt and drains it at the same rate. Both return
immediate admission or rejection; the leaky meter does not schedule a queue.
They have identical admission envelopes under equal settings, despite different
state representations and interpretations.

GCRA stores theoretical arrival time. Let `I=ceil(W/Limit)`, and
`debt=max(0,TAT-now)`. A cost n is allowed if `debt+n*I <= Burst*I`; accepted TAT
becomes `now+debt+n*I`. Relative-debt comparison avoids a large absolute timestamp
intermediate in Redis Lua. Microsecond rounding can lower the configured rate.
For unit costs the conventional tolerance is `(Burst-1)*I`, giving exactly Burst
initial admissions, not Burst+1.

All policies reject impossible costs before storage. Denials never charge quota.
Remaining is a post-decision whole-cost capacity. RetryAfter is cost-specific and
assumes no competitors. ResetAt describes fully irrelevant state, not a reservation.

## Synchronization and cleanup pitfalls

Memory holds a single mutex across clock clamping, pruning, lookup, capacity check,
admission, state update and heap update. Separating check from mutation would allow
over-admission. Independent key maps without a capacity lock could exceed MaxKeys.
A single mutex is easy to prove correct but limits throughput across independent keys.

An indexed min-heap stores one expiry record per key. Heap updates avoid accumulating
stale expiry records on a hot key. Removing a key before its quota/debt is irrelevant
would silently grant quota. Capacity exhaustion therefore returns an error rather
than evicting active entries. Exact-log space additionally depends on Limit.

Cleanup occurs on access and through a self-stopping timer. A one-second maximum
timer delay bounds cleanup slack when a newly inserted key expires earlier than an
already scheduled timer. Close and callbacks share the mutex, so retired limiters
do not rearm timers. A custom clock disables real-time callbacks to make replay
reproducible; explicit access and pruning then control cleanup.

Memory uses a limiter-wide high watermark to prevent wall-clock rollback from
reviving expired state. Redis can only clamp the last observation stored with each
live key; expired keys lose their watermark. Neither backend promises a global
distributed monotonic time source. Forward clock jumps advance rate-limit time.

## Redis atomicity and failure modes

One EVAL reads server TIME, loads policy state, prunes events, computes admission,
mutates accepted state and applies expiry. A read-modify-write pipeline or client-side
transaction without retries would not provide the same decision isolation.

A sequence counter stored as a Redis integer creates unique log members even when
many admissions share a microsecond. Reading the sequence as a string avoids Lua
floating-point conversion for event identifiers. Expiry rounds upward to Redis
milliseconds. The script still enforces exact microsecond rolling boundaries.

Config bounds keep scaled quota/debt arithmetic below Lua's exact integer range.
The script compares relative GCRA debt before adding absolute wall time, especially
for large rejected weighted costs. Active state cannot be safely evicted. Use
noeviction, exclusive ownership of namespaced keys, adequate memory and monitoring.

A Redis timeout may mean no mutation, or a successful mutation with a lost reply.
A second call is another admission attempt and may charge twice. Constructor checks
disable go-redis automatic retries, but callers also need a deliberate recovery
policy. Exactly-once admission would need stable request IDs and retained outcomes.
Context cancellation is not proof that a script did not commit.

Lua isolation is not persistence, cross-region consistency, or arbitrary-error
rollback. Primary failure, asynchronous replication loss, manual deletions and
namespace/config changes can all change effective quota. Cluster support would
also require tested key-slot strategy and client behavior; this MVP does not claim it.

HTTP middleware treats quota denial as 429 and storage errors as 503. It rounds
Retry-After upward. Identity extraction is caller-owned. Trusting arbitrary forwarded
headers would let clients rotate identities, so the default only uses the direct peer.

## Validation and honest limits

Deterministic tests cover boundaries, weighted retry, independent keys, invalid
arguments, rollback, cleanup and burst refill. Concurrent tests freeze policy time
so the accepted total has a precise expected value. Replay compares identical traces,
not wall-clock algorithm speed. Its retained-entry metric is not allocated bytes.

The x/time comparison uses the same rate, capacity, synthetic timestamps and cost,
but trafik includes a keyed store and expiration heap. It does not isolate arithmetic
speed. Benchmarks report allocations and measured elapsed time without universal
rankings. Redis benchmarks include socket and script costs and must be reported
separately. Redis integration and race tests passed in the maintainer's normal
terminal, including 2,808 Lua/Go oracle comparisons. Redis benchmark measurements
and a clean remote CI rerun are still pending. The agent sandbox restricts socket
binding, so distinguish that environment limitation from the successful local run.

## Questions to practice

1. Why can fixed windows admit nearly twice the quota around a boundary?
2. What distribution assumption makes sliding counter approximate?
3. How does weighted retry differ from waiting for the oldest log event?
4. Why are token bucket and leaky admission meter envelopes equivalent?
5. What does a GCRA burst of B mean, and where does the B-1 tolerance arise?
6. Why use scaled integers instead of fractional token balances?
7. Which timestamp additions risk losing integer precision in Lua?
8. Why must check, mutation, expiry and capacity checks be synchronized together?
9. Why is LRU eviction unsafe for active quota state?
10. How can a cleanup timer retain a retired limiter, and how is it stopped?
11. Why does a response timeout create an ambiguous mutation outcome?
12. How would request IDs support idempotent admission, and what space would they cost?
13. What can a single-primary Lua script guarantee during failover?
14. Why are forwarded headers unsafe without an explicit proxy trust model?
15. How would you shard memory locking without breaking global key capacity?
16. How would you test a microsecond boundary without relying on scheduler timing?
17. What does each benchmark include, and what conclusions would exceed its evidence?
