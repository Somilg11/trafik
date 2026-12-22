# Validation status

Rechecked on 2026-12-23. Core functionality and local integrations passed. The
optional Redis module still has explicitly blocked verification, so this is not
a claim that the entire unreleased MVP is ready for production or publication.

## Passed in the second review

- `bash scripts/check.sh --core`: formatting for all Go source files, root
  `go mod tidy`, vet, normal/race tests, and a separate clean consumer using a
  local module replace.
- The full checker also completed tidy, vet, normal/race test compilation for the
  comparison module before stopping at the Redis dependency download failure.
- Core statement coverage: **95.5%**. CLI: **88.2%**. Replay: **92.6%**.
  Middleware: **94.6%**. Examples compile; the plain Go
  example also ran successfully. The example HTTP listener was not started.
- All six policies: exact boundaries, weighted costs/retry times, independent
  keys, impossible costs, burst refill/exhaustion, expiration, rollback,
  capacity preservation and context validation.
- Seeded retry-contract tests: 400 decisions per policy, varied weights and
  timestamps, including smaller bursts for continuous policies. Each denial
  stays denied one microsecond before RetryAfter and admits at RetryAfter when
  no accepted traffic intervenes.
- Exact sliding log compared with an independent brute-force rolling history
  across 800 generated requests and three identities.
- Shared-key concurrency: 1,000 goroutines and cost 2 admit exactly 100 quota
  units for each policy. Concurrent capacity checks admit exactly eight distinct
  keys and return 24 capacity errors, without resetting accepted keys.
- Automatic idle cleanup observes the raw state and timer without triggering
  cleanup through Stats. Large-burst and next-window retry regressions pass.
- Real memory limiter through HTTP middleware: admission, denial, Retry-After,
  independent peers, refill, ignored forged forwarded headers, and fail-closed
  behavior after backend Close. Canonical IPv6, mapped IPv4 and zone IDs pass.
- Typed-nil dependencies fail at construction; maximum-duration Retry-After
  rounding avoids overflow. Invalid HTTP identities return 400 without quota use.
- Built the actual CLI binary and exercised all five supplied CSV/JSON files.
  Each file produced byte-identical JSON across repeated process runs.
- Verified binary exit codes: `-h` succeeds and invalid JSON fails. Null traces,
  missing/null timestamps, unknown JSON fields, ordering violations, impossible
  costs and output-write errors have regression coverage.
- The README's complete Go quick start compiled and ran from another clean
  temporary module using local replace. Its documented terminal replay output
  matched the executable's output exactly.
- Checked 54 local Markdown links/anchors. The personal learning walkthrough is
  ignored by Git and is not linked from the public README.
- Re-ran all six memory benchmarks and the x/time/rate comparison as serial
  100ms smoke checks. Published measurements remain the earlier three-sample,
  one-second runs with raw output in [benchmarks.md](benchmarks.md).
- Redis Lua syntax compiled with LuaJIT. This checks syntax, not Redis behavior.

## Fixes and workflow changes

- CLI help now exits successfully.
- Replay requires a JSON array and explicit timestamps, and validates events
  even when called directly rather than through its reader.
- HTTP normalizes peer IPs, accepts IPv6 zone IDs, rejects typed-nil dependencies
  early, and safely rounds very large retry delays.
- Added core/full verification commands. Full mode enables real Redis tests
  explicitly and stops on failures instead of silently presenting skipped
  integration tests as a pass.
- CI now checks the nested comparison module more fully, verifies an adapter
  consumer, and checks optional-module dependency-file hygiene.

## Still blocked or unrun

- **Redis Go compilation and tests:** `go mod tidy` cannot download go-redis
  v9.17.2 because `proxy.golang.org` DNS/network access is denied. The optional
  module's go.sum and transitive entries still need to be generated and reviewed.
  Redis vet, unit/integration/race tests, the Redis consumer, and Redis benchmarks
  therefore remain unverified. The full check command correctly exits nonzero.
- **Real Redis execution:** re-attempted the Lua/Go oracle harness with installed
  Redis 8.6.3. Its private Unix-socket bind fails with `Operation not permitted`.
  No successful real-Redis run is claimed. Dependency access alone will not remove
  this separate socket-permission blocker.
- **Docker:** CLI 29.10.1 is installed, but Docker Desktop's daemon socket is absent.
  Docker integration cannot run. CI uses disposable local redis-server processes.
- **Remote checks:** GitHub Actions, published-module installs, remote release
  resolution, Redis Cluster, multi-region consistency, failover and durability
  guarantees were not verified. Cluster/multi-region support is outside scope.

Origin is verified as `git@github-personal:Somilg11/trafik.git`. No commit, tag,
push, remote repository creation or deployment was performed. The personal
walkthrough stays local and uncommitted.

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

The comparison dependency is x/time v0.8.0, available from a cached Go proxy locally.
Temporary writable Go build/module caches were used because the default host cache
is outside sandbox write permissions. The core itself needs no third-party modules.
