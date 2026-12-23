#!/bin/sh
# Builds mur as a release is built, for GOOS and GOARCH:
#
#   GOOS=windows GOARCH=amd64 sh scripts/build-release.sh dist/mur.exe -ldflags "-X main.version=1.2.3"
#
# Everything after the output's name goes to `go build`. `sh scripts/build-release.sh --overlay <dir>`
# builds nothing: it writes the overlay below into <dir> and prints its path, for `go test -overlay`.
#
# What differs from a plain `go build` is one file of Go's own. crypto/internal/fips140/drbg keeps a
# 32 MB buffer as a package variable, for FIPS 140-3 mode only. Windows charges a process for its
# whole writable image as it starts, so every mur.exe reserved 32 MB it never touched, about two
# thirds of what `mur mcp` reserves. scripts/go-patches/entropy_fips140.patch allocates the buffer
# at its first use instead, and `go build -overlay` compiles the patched copy without changing the
# Go installation (docs/releasing.md).
#
# The build fails, rather than going out with a stale patch or none:
#   - when Go's file isn't the one the patch was made from. Read what Go changed: if the buffer is
#     gone, delete the patch; if not, make it again and put the new file's sha256 below.
#   - when the binary still has a writable variable over 1 MB, this one or another.
set -eu

file=src/crypto/internal/fips140/drbg/entropy_fips140.go
sum=bd3c834a29e31c93e56d81da54d4a874561814a86550de1456c8d6d40a9c5fda # go1.27.3 to go1.27.5
patch=$(cd "$(dirname "$0")" && pwd)/go-patches/entropy_fips140.patch

fail() {
  echo "build-release.sh: $*" >&2
  exit 1
}

# overlay writes the patched file and the overlay that names it into $1, and prints the overlay's path.
overlay() {
  dir=$(cd "$1" && pwd)
  root=$(go env GOROOT)
  # Go on Windows reads C:/x, not Git Bash's /c/x, and its GOROOT has backslashes.
  if command -v cygpath >/dev/null 2>&1; then
    dir=$(cygpath -m "$dir")
    root=$(cygpath -m "$root")
  fi
  [ -f "$root/$file" ] || fail "this Go has no $file, so the patch for it is stale (see the top of this script)"
  if command -v sha256sum >/dev/null 2>&1; then got=$(sha256sum <"$root/$file"); else got=$(shasum -a 256 <"$root/$file"); fi
  got=${got%% *}
  [ "$got" = "$sum" ] || fail "Go's $file has changed (sha256 $got), so the patch for it may be stale (see the top of this script)"
  patch -s -o "$dir/entropy_fips140.go" "$root/$file" "$patch" >&2 || fail "the patch for $file doesn't apply"
  printf '{"Replace":{"%s":"%s"}}\n' "$root/$file" "$dir/entropy_fips140.go" >"$dir/overlay.json"
  echo "$dir/overlay.json"
}

if [ "${1:-}" = --overlay ]; then
  [ $# = 2 ] || fail "usage: build-release.sh --overlay <dir>"
  mkdir -p "$2"
  overlay "$2"
  exit
fi

[ $# -ge 1 ] || fail "usage: build-release.sh <output> [go build flags]"
out=$1
shift
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
json=$(overlay "$tmp")
CGO_ENABLED=0 go build -trimpath -overlay "$json" "$@" -o "$out" ./cmd/mur

go tool nm -size "$out" >"$tmp/nm"
[ -s "$tmp/nm" ] || fail "can't read $out's symbols, so the size of its variables is unchecked"
big=$(awk '$3 ~ /^[bBdD]$/ && $2 > 1048576 { print $4, $2 }' "$tmp/nm")
[ -z "$big" ] || fail "$out has a writable variable over 1 MB, which every process on Windows pays for: $big"
