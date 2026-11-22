#!/bin/sh
set -eu
cd "$(dirname "$0")"
out="$PWD/dist"
mkdir -p "$out"
stage=$(mktemp -d)
trap 'rm -r "$stage"' EXIT
for os in linux windows; do
  for arch in amd64 arm64; do
    target="service-dock-$os-$arch"
    folder="$stage/$target"
    mkdir -p "$folder/licenses"
    bin=service-dock
    [ "$os" != windows ] || bin=service-dock.exe
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags='-s -w' -o "$folder/$bin" .
    cp README.md "$folder/"
    cp service-dock/web/vendor/*-LICENSE.txt "$folder/licenses/"
    if [ "$os" = windows ]; then
      cp "$(go list -m -f '{{.Dir}}' golang.org/x/sys)/LICENSE" "$folder/licenses/x-sys.txt"
    fi
    cp "$(go env GOROOT)/LICENSE" "$folder/licenses/Go.txt"
    (cd "$stage" && zip -qr "$target.zip" "$target")
    mv "$stage/$target.zip" "$out/"
  done
done
(cd "$out" && sha256sum service-dock-*.zip > SHA256SUMS)
