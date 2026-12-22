#!/usr/bin/env bash
# Run repository checks. Full mode never silently skips Redis integration tests.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo"
mode=all
case "${1:-}" in
  '') ;;
  --core) mode=core ;;
  *) printf 'Usage: bash scripts/check.sh [--core]\n' >&2; exit 2 ;;
esac
if [ "$#" -gt 1 ]; then
  printf 'Usage: bash scripts/check.sh [--core]\n' >&2
  exit 2
fi
unformatted=$(find . -name '*.go' -not -path './.git/*' -print0 | xargs -0 gofmt -l)
if [ -n "$unformatted" ]; then
  printf 'Run gofmt on these files:\n%s\n' "$unformatted" >&2
  exit 1
fi
modules=(.)
if [ "$mode" = all ]; then modules+=(benchmarks redisstore); fi
for module in "${modules[@]}"; do
  printf 'Checking module: %s\n' "$module"
  (
    cd "$module"
    go mod tidy
    go vet ./...
    if [ "$module" = redisstore ]; then
      command -v redis-server >/dev/null || { printf 'Install redis-server for isolated integration tests.\n' >&2; exit 1; }
      export TRAFIK_REDIS_TEST=1
    fi
    go test ./...
    go test -race ./...
  )
done
bash scripts/check-consumer.sh
if [ "$mode" = all ]; then
  bash scripts/check-consumer.sh --redis
  python3 redisstore/testdata/check_lua.py
fi
printf 'PASS: %s checks completed\n' "$mode"
