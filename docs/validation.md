# Validation status

Rechecked on 2026-12-23. The maintainer's normal-terminal screenshot confirms
`PASS: all checks completed` from the full checker, including real Redis
integration/race tests and the Lua/Go oracle. Earlier sandbox restrictions are
historical environment limits, not outstanding local test failures.

## Full Redis verification

- The supplied terminal screenshot shows normal and race test passes for the
  core, comparison and Redis modules, both clean-consumer configurations, and
  the final successful full-check result.
- Redis 8.6.3 executed 2,808 Lua/Go oracle decisions, identical-timestamp event
  checks, two-client concurrent admission and real-time expiry checks.
- `redisstore/go.mod` now includes its indirect dependencies, and the generated
  `redisstore/go.sum` is present. Both must be included in the next commit to
  resolve the earlier GitHub dependency-hygiene failure.
- With those dependencies available in the host cache, the agent independently
  reran Redis `go mod tidy -diff`, vet, non-integration tests, race tests and the
  Redis consumer successfully. The agent's tests without `TRAFIK_REDIS_TEST=1`
  skip live Redis cases; the successful live cases come from the maintainer's
  full-run screenshot, not an agent-sandbox claim.

## Passed in the second review

- `bash scripts/check.sh --core`: formatting for all Go source files, root
  `go mod tidy`, vet, normal/race tests, and a separate clean consumer using a
  local module replace.
- The earlier sandbox run completed comparison-module tidy, vet and normal/race
  test compilation. The later full normal-terminal run also completed Redis.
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

## Remaining release checks

- **CI rerun:** the earlier GitHub run passed core and failed Redis's silent
  post-tidy file check. Commit the generated dependency files and updated workflow,
  then require a clean CI run on that content. CI now uses `go mod tidy -diff`
  so any dependency-file mismatch is shown directly.
- **Redis benchmarks:** the full check script runs correctness tests, not the
  Redis benchmark. No Redis performance measurements have been recorded yet.
- **Published installs:** remote version resolution and library/CLI installation
  from released tags have not been verified. No release tags were created here.
- **Operational limits:** Cluster, multi-region consistency, failover and durability
  guarantees remain outside tested scope. Docker's daemon was unavailable; the
  successful local integration suite used private native Redis processes.
- **Banner preview:** README markup uses the documented ascii.rest SVG service
  with separate light/dark sources. The browser preview host was unavailable,
  so a live visual preview could not be performed by the agent.

Origin is verified as `git@github-personal:Somilg11/trafik.git`. The initial
implementation is committed as `e8641e7`; current dependency, documentation and CI
updates are pending commit. The agent performed no push, tag or deployment. The
personal walkthrough stays local and Git-ignored.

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
