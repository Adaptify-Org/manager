#!/bin/sh
# Build from the repository root. Only the staged files enter the archive.
set -eu

out=${1:-bin/dist}
version=${VERSION:-dev}
os=$(go env GOOS)
arch=$(go env GOARCH)
case "$os/$arch" in
    darwin/arm64|darwin/amd64|linux/arm64|linux/amd64) ;;
    *) echo "Unsupported target: $os/$arch" >&2; exit 1 ;;
esac
case "$version" in
    *[!A-Za-z0-9._+-]*) echo "Invalid VERSION" >&2; exit 1 ;;
esac

name=manager-$version-$os-$arch
mkdir -p "$out"
stage=$(mktemp -d "$out/.package.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
base=$stage/$name
mkdir -p "$base/examples/team" "$base/examples/tasks" "$base/examples/messages" "$base/examples/providers"

CGO_ENABLED=0 go build -mod=readonly -trimpath -buildvcs=false \
    -ldflags "-X manager/internal/cli.version=$version" -o "$base/manager" ./cmd/manager
cp LICENSE packaging/THIRD_PARTY_NOTICES packaging/release/INSTALL.md "$base/"
cp examples/team/Agentfile examples/team/compose.yaml examples/team/catalog.compose.yaml \
    examples/team/review.compose.yaml "$base/examples/team/"
cp examples/tasks/Agentfile examples/tasks/compose.yaml examples/tasks/request.json \
    examples/tasks/connections.example.yaml "$base/examples/tasks/"
cp examples/messages/Agentfile examples/messages/compose.yaml "$base/examples/messages/"
mkdir -p "$base/examples/volumes"
mkdir -p "$base/examples/shell"
cp examples/shell/Agentfile examples/shell/compose.yaml examples/shell/connections.example.yaml examples/shell/Dockerfile "$base/examples/shell/"
cp examples/volumes/Agentfile examples/volumes/compose.yaml examples/volumes/connections.example.yaml "$base/examples/volumes/"
cp examples/providers/Agentfile.codex examples/providers/Agentfile.claude examples/providers/Agentfile.mcp \
    examples/providers/compose.yaml examples/providers/connections.example.yaml "$base/examples/providers/"

archive=$name.tar.gz
(
    cd "$stage"
    COPYFILE_DISABLE=1 tar -czf "$archive" "$name"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$archive"
    else
        shasum -a 256 "$archive"
    fi > "$archive.sha256"
)
mv "$stage/$archive" "$stage/$archive.sha256" "$out/"
printf '%s\n' "$out/$archive" "$out/$archive.sha256"
