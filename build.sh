#!/bin/sh
# Builds every release file into dist/. Usage: ./build.sh v0.1.0
set -eu
cd "$(dirname "$0")"
mkdir -p dist
for t in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
  CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go build -trimpath -ldflags "-s -w -X main.version=$1" -o "dist/guardrope-${t%/*}-${t#*/}" ./cmd/guardrope
done
cd dist
(sha256sum guardrope-* 2>/dev/null || shasum -a 256 guardrope-*) > checksums.txt
