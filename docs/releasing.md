# Releasing v0.1.0

The intended repository is `git@github-personal:Somilg11/trafik.git`. The public Go
module path is `github.com/Somilg11/trafik`, without the local SSH host alias.
The checkout initially had no Git metadata or Go module. The first sandbox
attempt to initialize Git was denied. Later inspection found Git initialized
and verified origin points to the supplied URL. No commit, tag, push, remote
repository creation or deployment was performed by this implementation task.

## Before release

1. Finish the blocked checks in [validation.md](validation.md). In particular,
   download and tidy the Redis module, retain its generated go.sum, compile/vet it,
   and run both real Redis integration suites and the Redis benchmarks. Do not
   describe the Redis adapter as release-validated before these succeed.
2. Confirm ownership and public accessibility of `github.com/Somilg11/trafik`.
   Installation commands below are prospective until the tags are published.
3. Verify the configured origin with `git remote -v`. This checkout already points
   at `git@github-personal:Somilg11/trafik.git`. If preparing another empty checkout,
   initialize Git and add that origin before publishing.
4. Review the API, package documentation, MIT license, examples and module paths.
   Confirm all contribution and repository templates before drafting a PR.
5. Run formatting, tidy, vet, normal tests, race tests, benchmarks and the clean
   consumer check for all modules. Root `./...` excludes nested modules.
6. Require passing CI on the exact release content. Review real measured benchmark
   output, Go/Redis versions, hardware, workload and any benchmark limitations.

## Module versions

- Root: `github.com/Somilg11/trafik`, tag `v0.1.0`.
- Optional adapter: `github.com/Somilg11/trafik/redisstore`, tag `redisstore/v0.1.0`.
- `benchmarks` is a local development module and needs no release tag.

The adapter requires root v0.1.0 and uses a local `replace` for repository tests.
Consumer builds ignore that dependency's replace directive, so root v0.1.0 must
be available before the adapter is released. Keep the adapter license inside its
module directory for distribution. Changes to either module can be versioned
independently after this initial release.

With explicit publication approval, a maintainer can commit reviewed content,
publish the root `v0.1.0` tag, verify its resolution with the Go module proxy, and
then publish `redisstore/v0.1.0`. Publishing a tag makes its content effectively
immutable for consumers. No publication commands were run during implementation.

## Verify published installation

Use a new directory without local replace directives:

```sh
go mod init example.com/trafik-check
go get github.com/Somilg11/trafik@v0.1.0
go get github.com/Somilg11/trafik/redisstore@v0.1.0
go install github.com/Somilg11/trafik/cmd/trafik@v0.1.0
```

Import the library as `github.com/Somilg11/trafik`. Import the adapter separately
as `github.com/Somilg11/trafik/redisstore`. Run the installed CLI against a local
trace: `trafik -input trace.csv -limit 10 -window 1s`. Core-only consumers need
neither the adapter nor go-redis. Install the library with go get and the CLI with
go install; the library is not an executable service.

Before publishing, `bash scripts/check-consumer.sh` verifies local module use
from a clean temporary consumer using an absolute local replace. That consumer
also imports HTTP middleware and checks an admitted request followed by HTTP 429.
It does not claim to verify a remote release or the blocked Redis module.
