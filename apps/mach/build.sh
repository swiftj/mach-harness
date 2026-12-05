#!/bin/sh
# Build mach, MACH as one program. Released for macOS on Apple silicon only:
#   CGO_ENABLED=1, GOARM64=v8.5,lse,crypto, profile-guided (cmd/mach/default.pgo), symbols stripped.
# Usage: VERSION=release sh build.sh [output]      (default output: bin/mach)
#   VERSION=release stamps the release named in the repository's VERSION file; VERSION=<x.y.z> or any other value
#   stamps that value; without VERSION it is "dev", a local build.
# On any other machine it builds a plain binary for that machine; `make mach-linux` and `make mach-windows` cross-build.
#
# The profile, cmd/mach/default.pgo, is recorded from the whole-flow tests, which run tickets through every station
# in-process. To record it again, from apps/mach:
#   go test -count=1 -run 'Flow|Belt|Whole' -cpuprofile /tmp/flow.pprof ./internal/joined/
#   go test -count=1 -cpuprofile /tmp/joined.pprof ./internal/joined/
#   go tool pprof -proto /tmp/flow.pprof /tmp/joined.pprof > cmd/mach/default.pgo
#
# First it fills internal/setup/files from the repository's root with what `mach install` writes (the skill files,
# agents, templates and belt workflow), so the program carries them. That step runs for this machine whatever GOOS and
# GOARCH say, since it is run here, not shipped.
set -eu
cd "$(dirname "$0")"
if [ "${VERSION:-}" = "release" ]; then
  VERSION="$(tr -d '[:space:]' < ../../VERSION)"
  [ -n "$VERSION" ] || { echo "the repository's VERSION file is empty" >&2; exit 1; }
fi
OUT="${1:-bin/mach}"
GOOS= GOARCH= GOARM64= CGO_ENABLED= go run ./internal/setup/fill ../..
PGO="cmd/mach/default.pgo"
if [ -f "$PGO" ]; then PGO_FLAG="-pgo=$PGO"; else PGO_FLAG="-pgo=off"; echo "no profile at $PGO: built without profile-guided optimization" >&2; fi
if [ "${GOOS:-$(go env GOOS)}" = "darwin" ] && [ "${GOARCH:-$(go env GOARCH)}" = "arm64" ]; then
  export CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 GOARM64="v8.5,lse,crypto"
fi
mkdir -p "$(dirname "$OUT")"
go build -trimpath "$PGO_FLAG" -ldflags "-s -w -X main.version=${VERSION:-dev}" -o "$OUT" ./cmd/mach
echo "built $OUT ($(du -k "$OUT" | cut -f1) KiB) for $(go env GOOS)/$(go env GOARCH) ${GOARM64:-}"
