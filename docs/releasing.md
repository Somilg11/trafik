# Releasing v0.1.0

The intended repository is `git@github-personal:Somilg11/trafik.git`. The public Go
module path is `github.com/Somilg11/trafik`, without the local SSH host alias.

## Before release

1. Run `bash scripts/check.sh` and review [validation.md](validation.md). Confirm the
   README install instructions match the version being tagged.
2. Confirm ownership and public accessibility of `github.com/Somilg11/trafik`.
   Installation commands work only after the tags are published.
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

After CI passes on the release commit, tag that commit and publish in this order:

```sh
git tag -a v0.1.0 -m "trafik v0.1.0"
git push origin v0.1.0
GOPROXY=https://proxy.golang.org go list -m github.com/Somilg11/trafik@v0.1.0

git tag -a redisstore/v0.1.0 -m "trafik redisstore v0.1.0"
git push origin redisstore/v0.1.0
```

Publishing a tag makes its content effectively immutable for consumers. Fix a bad
release with a new version instead of moving the tag.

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
