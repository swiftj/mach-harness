#!/bin/sh
# Build mach, MACH's stations as one native program. Released for macOS on Apple silicon only:
#   CGO_ENABLED=1, GOARM64=v8.5,lse,crypto, profile-guided (cmd/mach/default.pgo), symbols stripped.
# Usage: VERSION=0.50.0 sh build.sh [output]      (default output: bin/mach)
# On any other machine it builds a plain binary for that machine, for development and tests only.
set -eu
cd "$(dirname "$0")"
OUT="${1:-bin/mach}"
PGO="cmd/mach/default.pgo"
if [ -f "$PGO" ]; then PGO_FLAG="-pgo=$PGO"; else PGO_FLAG="-pgo=off"; echo "no profile at $PGO: built without profile-guided optimization" >&2; fi
if [ "${GOOS:-$(go env GOOS)}" = "darwin" ] && [ "${GOARCH:-$(go env GOARCH)}" = "arm64" ]; then
  export CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 GOARM64="v8.5,lse,crypto"
fi
mkdir -p "$(dirname "$OUT")"
go build -trimpath "$PGO_FLAG" -ldflags "-s -w -X main.version=${VERSION:-dev}" -o "$OUT" ./cmd/mach
echo "built $OUT ($(du -k "$OUT" | cut -f1) KiB) for $(go env GOOS)/$(go env GOARCH) ${GOARM64:-}"
