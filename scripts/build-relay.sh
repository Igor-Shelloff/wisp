#!/bin/sh

set -eu
cd "$(dirname "$0")/.."
for arch in amd64 arm64; do
  out="internal/relayassets/bin/wisp-relay-linux-$arch"
  echo "Building for linux/$arch ..."
  GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$out" ./cmd/wisp-relay
  gzip -9 -f "$out"
  echo "Done: $out.gz"
done
echo "Now rebuild Wisp (wails build)."
