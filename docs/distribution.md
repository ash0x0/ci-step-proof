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

## GitHub Releases and Go modules

Native CI tests and runs the binary on Linux, macOS, and Windows. The separate
**Package binaries** workflow creates six OS/CPU archives and SHA-256 checksums.
Run it manually with the version field blank for an Actions artifact without
creating a release. To release from the browser, go to
[Actions → Package binaries](https://github.com/ash0x0/ci-step-proof/actions/workflows/package.yml),
choose **Run workflow**, select `main`, and enter the exact version, such as
`v0.2.0`. It checks that the tag agrees with `ci-step-proof --version`,
builds and verifies the assets, then creates the tag and release. It refuses
to release from another branch or to replace an existing release.

Alternatively, push a stable version tag from Git. Normal pull request
and branch CI does not publish releases.

After reviewing a tested commit on main and confirming the tag is unused:

```sh
git tag -a v0.2.0 -m "CI Step Proof 0.2.0"
git push origin v0.2.0
```

There is no npm-equivalent upload for the module. The public Git repository
and version tag make it installable with Go:

```sh
go install github.com/ash0x0/ci-step-proof@v0.2.0
```

The Go module proxy can index the public tagged module. Go installation
builds from source; GitHub Release downloads are the route for users who do not
have Go installed.
