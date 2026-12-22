# Releasing v0.1.0

The intended repository is `git@github-personal:Somilg11/trafik.git`. The public Go
module path is `github.com/Somilg11/trafik`, without the local SSH host alias.
The initial implementation is committed as `e8641e7`. The latest Redis dependency
updates and CI diagnostics must be included in the next reviewed commit. No release
tag or deployment is recorded by this checklist.

## Before release

1. Review the successful full local run in [validation.md](validation.md). Include
   the generated Redis go.sum and tidy go.mod changes in the release content,
   rerun CI on that exact content, and collect real Redis benchmark measurements.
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
`bash scripts/check-consumer.sh --redis` also verifies the optional adapter API.
Both consumer configurations passed locally. These checks do not verify a remote
published release.
