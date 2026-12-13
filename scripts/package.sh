#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"
mkdir -p dist
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export CGO_ENABLED=0

for os in linux darwin windows; do
  for arch in amd64 arm64; do
    name="ci-step-proof-$os-$arch"
    ext=""
    if [[ "$os" == windows ]]; then ext=".exe"; fi
    stage="$work/$name"
    mkdir -p "$stage"
    GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$stage/ci-step-proof$ext" .
    install -m 644 LICENSE "$stage/LICENSE"
    if [[ "$os" == windows ]]; then
      (cd "$stage" && zip -q "$work/$name.zip" ci-step-proof.exe LICENSE)
      mv "$work/$name.zip" "dist/$name.zip"
    else
      tar -czf "$work/$name.tar.gz" -C "$stage" ci-step-proof LICENSE
      mv "$work/$name.tar.gz" "dist/$name.tar.gz"
    fi
  done
done

(
  cd dist
  files=(ci-step-proof-{linux,darwin}-{amd64,arm64}.tar.gz ci-step-proof-windows-{amd64,arm64}.zip)
  if command -v sha256sum >/dev/null; then
    sha256sum "${files[@]}" > SHA256SUMS
  else
    shasum -a 256 "${files[@]}" > SHA256SUMS
  fi
)
