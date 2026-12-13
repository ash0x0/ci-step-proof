# Native distribution

Users run one binary per operating system and CPU (Linux, macOS, and Windows; amd64 and arm64). Builds use Go and cgo is disabled. No installer or language runtime is needed on the target system. An OS certificate store is needed for HTTPS; minimal Linux container images may need CA certificates. macOS may require approval for an unsigned binary.

For maintainers on Linux or macOS:

```sh
mkdir -p dist
for os in linux darwin windows; do
  for arch in amd64 arm64; do
    ext=
    [ "$os" != windows ] || ext=.exe
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags="-s -w" \
      -o "dist/ci-step-proof-$os-$arch$ext" .
  done
done
```

Cross-compilation proves that each target builds; it does not prove it runs on the target. Before a release, run the test suite and the resulting binary on each OS, and check one live PR using the documented JSON invocation.
