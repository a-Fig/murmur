#!/usr/bin/env bash
# Records the home page's What you see clips (#928, #1483) from real use of mur ui, on Linux (an
# agent-box box): bash site/src/record-ui/run.sh [out-dir]
#
# It builds mur from this checkout, makes a throwaway repo, acme-shop, with a bare remote and three
# clones, one each for Alice, Bob and Carol, each with its own home and daemon, as three laptops
# would be. record.mjs then starts five sessions through `mur mcp`, runs each moment, records the
# page in headless Chromium and writes the clips and stills to out-dir (default /tmp/record-ui/out).
# Nothing reaches GitHub: the remote is a folder. A take is about 3 minutes. Session names are the
# registry's random picks, so each take has new ones; `node site/src/record-ui/apply.mjs <out-dir>`
# puts a take into site/ with its names. THEME=day records Murmur Day instead of Night;
# THEMES=team=dim,talk=dim,recent=night,you=night picks one per moment.
set -euo pipefail
step() { echo "== $(date +%T) $*"; }
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../.." && pwd)
W=${W:-/tmp/record-ui}
OUT=${1:-$W/out}
# stop stops the teammates' daemons, which would otherwise outlive this script.
stop() {
  for p in alice bob carol; do
    [ -d "$W/$p/acme-shop" ] && HOME="$W/$p/home" XDG_CONFIG_HOME="$W/$p/home/.config" "$W/bin/mur" stop -C "$W/$p/acme-shop" >/dev/null 2>&1 || true
  done
}
stop
trap stop EXIT
rm -rf "$W/alice" "$W/bob" "$W/carol" "$W/acme/acme-shop.git" "$W/seed" "$OUT"
mkdir -p "$W/bin" "$OUT"

step build
(cd "$repo" && go build -o "$W/bin/mur" ./cmd/mur)
export PATH="$W/bin:$PATH" MURMUR_NO_UPDATE=1
unset CLAUDECODE CLAUDE_CODE_SESSION_ID CLAUDE_PID CODEX_THREAD_ID T3CODE_CLI_PATH T3CODE_THREAD_ID

# as runs a command as one teammate, on their laptop.
as() {
  local p=$1 name
  shift
  name=$(echo "${p:0:1}" | tr a-z A-Z)${p:1}
  env HOME="$W/$p/home" XDG_CONFIG_HOME="$W/$p/home/.config" CLAUDE_CONFIG_DIR="$W/$p/home/.claude" \
    CODEX_HOME="$W/$p/home/.codex" MURMUR_SESSIONS_DIR="$W/$p/sessions" MURMUR_CLONES_DIR="$W/$p/clones" \
    GIT_AUTHOR_NAME="$name" GIT_AUTHOR_EMAIL="$p@acme.example" GIT_COMMITTER_NAME="$name" \
    GIT_COMMITTER_EMAIL="$p@acme.example" "$@"
}

# The shop: a little of everything the agents talk about.
git init -q --bare --initial-branch=main "$W/acme/acme-shop.git"
git init -q --initial-branch=main "$W/seed"
(
  cd "$W/seed"
  mkdir -p src/api src/auth test .github/workflows
  printf '# acme-shop\n\nThe Acme storefront: catalog, cart and checkout.\n' >README.md
  printf '{\n  "name": "acme-shop",\n  "scripts": { "test": "node --test" }\n}\n' >package.json
  printf 'export function cart(req, res) {\n  res.json(req.session.cart ?? []);\n}\n' >src/api/cart.js
  printf 'export function requireUser(req, res, next) {\n  if (!req.session.user) return res.status(401).end();\n  next();\n}\n' >src/auth/middleware.js
  printf 'import test from "node:test";\n\ntest("checkout totals the cart", () => {});\n' >test/checkout.test.js
  printf 'name: ci\non: [push, pull_request]\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v4\n      - run: npm ci && npm test\n' >.github/workflows/ci.yml
  git add -A
  as alice git commit -qm "Start the shop"
  git push -q "$W/acme/acme-shop.git" HEAD:refs/heads/main
)

for p in alice bob carol; do
  mkdir -p "$W/$p/home/.claude" "$W/$p/home/.codex" "$W/$p/home/.config/murmur/app"
  # Murmur Night, the page's current design.
  echo "${THEME:-night}" >"$W/$p/home/.config/murmur/app/theme"
  as "$p" git clone -q "$W/acme/acme-shop.git" "$W/$p/acme-shop"
done

step init
as alice timeout 120 mur init -C "$W/alice/acme-shop" >/dev/null
as alice git -C "$W/alice/acme-shop" pull -q
for p in alice bob carol; do
  as "$p" git -C "$W/$p/acme-shop" pull -q
  step "join $p"
  as "$p" timeout 180 mur join -C "$W/$p/acme-shop" </dev/null
  as "$p" timeout 60 mur nickname -C "$W/$p/acme-shop" "$p-laptop" >/dev/null
done

# Each session works in a worktree of its own branch, as agents do.
wt() {
  local p=$1 branch=$2
  as "$p" git -C "$W/$p/acme-shop" worktree add -q -b "$branch" "$W/$p/wt/$branch" main
}
wt alice feat/cookie-sessions
wt alice docs/cart-api
wt carol fix/ci-cache
wt bob feat/admin-guard
wt bob test/checkout

step worktrees done
cd "$here"
[ -d node_modules/playwright-core ] && [ -d node_modules/sharp ] || npm install --no-save --silent playwright-core@1.56.1 sharp@0.34.4 >/dev/null
# Chrome for Testing's headless shell: Playwright's own download stalled on agent-box (2026-12-08).
CHROME=${CHROME:-$W/chrome-headless-shell-linux64/chrome-headless-shell}
if [ ! -x "$CHROME" ]; then
  step chrome
  curl -fsS -o "$W/chrome.zip" https://storage.googleapis.com/chrome-for-testing-public/142.0.7444.175/linux64/chrome-headless-shell-linux64.zip
  python3 -m zipfile -e "$W/chrome.zip" "$W" && chmod -R u+x "$(dirname "$CHROME")" && rm "$W/chrome.zip"
fi
FFMPEG=${FFMPEG:-$(uv run --quiet --no-project --with imageio-ffmpeg python -c 'import imageio_ffmpeg; print(imageio_ffmpeg.get_ffmpeg_exe())')}
export FFMPEG W OUT CHROME
step record
timeout 1200 node record.mjs
