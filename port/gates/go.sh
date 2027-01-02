#!/usr/bin/env bash
# Gate for Go work: build, vet and test. Optional argument: a package directory inside api-go to test alone.
export PATH="$HOME/sdk/go/bin:$HOME/sdk/node/bin:$HOME/go/bin:$HOME/.laravel/bin:$PATH"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
docker compose -f "$ROOT/port/compose.yml" up -d --wait >/dev/null 2>&1
cd "$ROOT/api-go" || { echo "api-go does not exist"; exit 1; }
go build ./... || exit 1
go vet ./... || exit 1
if [ -n "${1:-}" ]; then
  [ -d "$1" ] || { echo "package directory api-go/$1 does not exist"; exit 1; }
  find "$1" -name '*_test.go' | grep -q . || { echo "api-go/$1 has no tests"; exit 1; }
  go test -timeout 40m "./$1/..."
else
  # The full suite runs every package at once; under that load identity alone passed 90 minutes (2027-01-02).
  go test -timeout 150m ./...
fi
