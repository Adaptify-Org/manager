#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
# The agent runs on the Docker kernel, not necessarily the task image's
# architecture. Static executables do not need the target image's libc.
export CGO_ENABLED=0 GOOS=linux
for arch in arm64 amd64; do
    out=benchmarks/bin/linux-$arch
    mkdir -p "$out"
    GOARCH=$arch go build -mod=readonly -trimpath -o "$out/manager" ./cmd/manager
    GOARCH=$arch go build -mod=readonly -trimpath -o "$out/relay" ./benchmarks/relay
done
