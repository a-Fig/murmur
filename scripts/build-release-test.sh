#!/bin/sh
# Checks that scripts/build-release.sh refuses a Go whose file isn't the one its patch was made
# from, and one without the file. `go` is a stub, so this needs no Go and builds nothing.
set -eu
unset CDPATH
script="$(cd "$(dirname "$0")" && pwd)/build-release.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/root"
cat >"$tmp/bin/go" <<EOF
#!/bin/sh
if [ "\$*" = "env GOROOT" ]; then echo "$tmp/root"; exit; fi
echo ran >>"$tmp/built"
EOF
chmod +x "$tmp/bin/go"

fails=0
# refused <what the message says> <case>
refused() {
  if PATH="$tmp/bin:$PATH" sh "$script" "$tmp/mur" >"$tmp/out" 2>&1; then
    echo "FAIL: built with $2"
    fails=$((fails + 1))
  elif ! grep -q "$1" "$tmp/out"; then
    echo "FAIL: with $2, it said: $(cat "$tmp/out")"
    fails=$((fails + 1))
  fi
  if [ -e "$tmp/built" ]; then
    echo "FAIL: ran go build with $2"
    rm "$tmp/built"
    fails=$((fails + 1))
  fi
}

refused "this Go has no" "Go's file missing"
mkdir -p "$tmp/root/src/crypto/internal/fips140/drbg"
echo 'package drbg' >"$tmp/root/src/crypto/internal/fips140/drbg/entropy_fips140.go"
refused "has changed" "Go's file changed"

if [ "$fails" != 0 ]; then exit 1; fi
echo "build-release.sh refuses a Go its patch wasn't made from"
