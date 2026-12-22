# Contributing to trafik

Thanks for helping improve trafik. Keep contributions focused on admission
correctness, clear APIs, small dependencies and reproducible evidence.

## Before changing code

- Read the [README](README.md), [validation status](docs/validation.md), and
  [algorithm implementation](algorithm.go).
- For a new feature or public API change, open an issue describing the use case,
  proposed behavior and compatibility impact before a large implementation.
- For a bug, provide a minimal reproducer: algorithm, complete configuration,
  timestamp sequence, weighted costs, observed decisions and expected decisions.
  Remove credentials and identifying user data from traces.
- Follow any current issue or pull request templates under `.github`. If a required
  template is missing, ask the maintainer before finalizing that draft.

## Local setup

Use Go 1.25.5 or newer. The repository contains three modules:

| Directory | Purpose | Dependencies |
| --- | --- | --- |
| `.` | Public library, HTTP middleware, replay CLI | Standard library only |
| `redisstore` | Optional shared Redis backend | go-redis |
| `benchmarks` | Token-bucket comparison | golang.org/x/time/rate |

Each nested module replaces the root dependency with the local checkout for
repository development. Root `go test ./...` does not test nested modules.
Format edits with `gofmt -w path/to/file.go` before checking them.
For full verification, also install `redis-server` and Python 3. The tests start
fresh private Redis processes; a running Redis service is neither required nor used.

```sh
# Fast core checks: formatting, tidy, vet, tests, race detector, clean consumer.
bash scripts/check.sh --core

# Full checks: all modules, Redis integration, adapter consumer, Lua/Go oracle.
bash scripts/check.sh
```

Full checks fail if Redis dependencies cannot download, the server cannot bind its
private socket, or an integration test fails. Do not interpret a partial run as a
pass. `TRAFIK_REDIS_TEST=1` is required when running Redis tests manually:

```sh
(cd redisstore && go mod tidy && go vet ./...)
(cd redisstore && TRAFIK_REDIS_TEST=1 go test ./...)
(cd redisstore && TRAFIK_REDIS_TEST=1 go test -race ./...)
python3 redisstore/testdata/check_lua.py
bash scripts/check-consumer.sh --redis
```

Commit applicable `go.mod` and `go.sum` changes after tidying. The Redis dependency
lockfile is currently a release blocker because dependency downloads were denied
in the implementation sandbox. CI checks module hygiene instead of silently
accepting an uncommitted lockfile generated during its run.

## Implementation expectations

- Implement algorithms here. Do not wrap another rate-limiting library.
- Keep the root module free of third-party runtime dependencies.
- Preserve the distinction between quota denial and storage failure. Denials
  must not consume quota, including weighted requests.
- Validate new configuration and costs before mutation. Define Remaining,
  RetryAfter and ResetAt semantics for any changed behavior.
- Keep checks and mutations synchronized. Never evict active quota state to admit
  another key. Preserve bounded storage and safe cleanup/Close behavior.
- Keep each Redis decision and its state/expiry changes within one Lua script.
  Use server time and retain same-timestamp log events. Do not add blind retries
  for ambiguous mutations.
- Keep middleware fail-closed. Changes to proxy trust or identity handling require
  explicit documentation and tests.
- Add focused deterministic regression tests for changed behavior. Prefer an
  injected clock over sleeps for policy boundaries. Actual Redis expiry tests
  necessarily use server time and isolated processes.
- Write public API comments, examples and documentation in ordinary clear language.
  Avoid unrelated cleanup, personal notes or generated build outputs in a PR.

## Performance changes

Run benchmarks serially, outside the race detector:

```sh
go test -run '^$' -bench BenchmarkMemory -benchmem -benchtime=1s -count=3 .
(cd benchmarks && go test -run '^$' -bench BenchmarkTokenBucket -benchmem -benchtime=1s -count=3)
(cd redisstore && TRAFIK_REDIS_TEST=1 go test -run '^$' -bench BenchmarkRedis -benchmem -benchtime=1s -count=3)
```

Report raw output, hardware, Go/Redis versions, transport, quota/burst settings,
key cardinality, cost, concurrency, and allowed/denied mix. Explain what the timed
loop includes. Compare equivalent workloads, and do not extrapolate one local run
into a universal ranking. See [measured benchmarks](docs/benchmarks.md).

## Pull request checklist

- Explain the concrete bug or use case and the resulting behavior.
- Keep the diff limited to that change and relevant tests/docs.
- List the exact checks run and disclose every skipped or blocked check.
- Update runnable examples and user-facing documentation when behavior changes.
- Include dependency and benchmark evidence when relevant.
- Use the current repository template when one exists. Do not invent test results,
  screenshots or environment details.

Do not point tests at production Redis or flush an existing database. Do not
publish versions, tags or releases as part of an ordinary contribution. Releases
follow the [maintainer checklist](docs/releasing.md).

Contributions are distributed under this repository's [MIT license](LICENSE).
