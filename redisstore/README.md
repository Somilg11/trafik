# trafik Redis adapter

Optional Go module: `github.com/Somilg11/trafik/redisstore`. The root module stays
dependency-free. The adapter uses `github.com/redis/go-redis/v9` v9.17.2.

Construct a caller-owned `*redis.Client` with `MaxRetries: -1` and explicit dial,
read and write timeouts. Set `ContextTimeoutEnabled: true` to propagate context
deadlines into socket timeouts. Then call `New(client, namespace, config)`.
The constructor validates configuration without contacting Redis. Every `AllowN`
validates key and cost before sending one `EVAL`. No automatic script-load fallback
or application-level retries are used. All quota state lives in Redis, not the client.

`Clock` and `MaxKeys` are rejected: server time and Redis capacity management replace
them. Applications must configure `noeviction` and monitor memory. An eviction,
manual key modification, stale replica promotion or data loss can reset quota.
A changed namespace or policy intentionally creates a different state domain.

Key format is `trafik:<namespace-sha256>:<policy-sha256>:<identity-sha256>:state`
with an `:events` sibling for exact log. Version, algorithm, limit, microsecond
window and normalized burst define the policy fingerprint. Hashing bounds key
length and avoids delimiter collisions; it is not secret storage or encryption.
Only this adapter should write these keys. Both keys get the same safe expiry.

`TIME` is obtained inside the script. All timestamps and debt computations use
integer microseconds. Weighted log admissions use a server-side integer sequence
stored in the state hash, so identical timestamps never overwrite earlier admissions.
Costs occupy one sorted-set entry each. Expiry rounds up to milliseconds, and the
script independently prunes exact microsecond boundaries before deciding.

An ordinary denial returns a nil error. Network, authentication, script, context
and Redis errors propagate and must fail closed. A lost response can hide a
successful mutation. Context cancellation is not a rollback. Do not blindly retry
an ambiguous request. There is no exactly-once or idempotency-key API in this MVP.
Lua script isolation does not promise transaction rollback for arbitrary runtime
errors, persistence, or synchronously replicated state.

Only a single deployment with one authoritative primary is in scope. Multiple
independent app clients share its quota. Redis Cluster and multi-region operation
are not supported. Large exact logs can block other Redis operations while their
script scans and prunes events, so choose conservative quotas.

## Tests

From this directory:

```sh
go mod tidy
go vet ./...
TRAFIK_REDIS_TEST=1 go test ./...
TRAFIK_REDIS_TEST=1 go test -race ./...
TRAFIK_REDIS_TEST=1 go test -run '^$' -bench BenchmarkRedis -benchmem
```

Install a local `redis-server` first. Tests start a fresh process on a private Unix
socket with no TCP listener, no persistence and `noeviction`. They never accept a
Redis URL from the environment and never call `FLUSHDB` or `FLUSHALL`. Two independent
clients exercise shared admission state. Deterministic boundary tests substitute
only the script's clock source; all storage operations run on real Redis. Separate
expiry tests exercise the unmodified `TIME` script.

From the root, `python3 redisstore/testdata/check_lua.py` provides a second real-Redis
Lua/Go comparison without downloading go-redis. It still needs permission to bind
a private socket. The maintainer's full local check run passed on Redis 8.6.3,
including integration/race tests, both consumer checks, and 2,808 Lua/Go oracle
decisions. See [validation evidence](../docs/validation.md). A clean CI rerun and
Redis benchmark measurements are still required before publishing v0.1.0.

`replace github.com/Somilg11/trafik => ..` is for repository development. Consumers
ignore dependency replace directives and resolve the required released root version.
Release the root v0.1.0 before publishing `redisstore/v0.1.0`. See
[release instructions](../docs/releasing.md).
