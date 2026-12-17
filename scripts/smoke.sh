#!/usr/bin/env bash
# Smoke test of the built binary: two fresh instances, driven with curl
# alone. First run setup, category, upload (tus), entry, download with a
# content check, entry export as ZIP; then the ZIP is imported into a
# second instance and the file downloaded there again.
#
#   scripts/smoke.sh                 # builds bin/flowshelf if it is missing
#   FLOWSHELF_BIN=/path/to/flowshelf SMOKE_PORT=18431 scripts/smoke.sh
#
# Exit code 0 means every step passed. Needs bash, curl, cmp, base64.
set -euo pipefail
cd "$(dirname "$0")/.."

BIN=${FLOWSHELF_BIN:-bin/flowshelf}
PORT=${SMOKE_PORT:-18431}
PASSWORD="smoke-test-password-1"
WORK=$(mktemp -d)
PIDS=()
STEP="start"

cleanup() {
  status=$?
  for pid in "${PIDS[@]}"; do kill "$pid" 2>/dev/null || true; done
  wait 2>/dev/null || true
  if [ "$status" -ne 0 ]; then
    echo "smoke: FAILED at step: $STEP" >&2
    for log in "$WORK"/*.log; do
      [ -f "$log" ] && { echo "--- $(basename "$log") (last lines)" >&2; tail -n 15 "$log" >&2; }
    done
  fi
  rm -rf "$WORK"
  exit "$status"
}
trap cleanup EXIT

step() { STEP="$1"; echo "smoke: $1"; }
fail() { echo "smoke: $*" >&2; exit 1; }

if [ ! -x "$BIN" ]; then
  step "build"
  make build >/dev/null
fi

# curl for one instance: own cookie jar, never through a proxy, no redirects.
# Prints the response body; the status line goes to $WORK/status.
req() {
  local name=$1; shift
  curl --silent --show-error --noproxy '*' --max-time 120 \
    --user-agent "flowshelf-smoke" \
    --cookie "$WORK/$name.cookies" --cookie-jar "$WORK/$name.cookies" \
    --dump-header "$WORK/headers" --write-out '%{http_code}' --output "$WORK/body" "$@" >"$WORK/status"
  cat "$WORK/body"
}
status() { cat "$WORK/status"; }
header() { awk -v name="$1" 'tolower($0) ~ "^" tolower(name) ":" { sub(/^[^:]*: */, ""); sub(/\r$/, ""); value = $0 } END { print value }' "$WORK/headers"; }
expect() { [ "$(status)" = "$1" ] || fail "$STEP: status $(status), want $1"; }
# token prints the CSRF token of the last page; first() the first match of a pattern in it.
token() { first 'name="csrf_token" value="[^"]*"' | cut -d'"' -f4; }
first() { awk -v re="$1" 'match($0, re) { print substr($0, RSTART, RLENGTH); exit }' "$WORK/body"; }
b64() { printf '%s' "$1" | base64 | tr -d '\n'; }

# start NAME PORT starts an instance with a fresh data directory.
start() {
  local name=$1 port=$2
  FLOWSHELF_DATA_DIR="$WORK/$name-data" FLOWSHELF_LISTEN_ADDR="127.0.0.1:$port" \
    FLOWSHELF_BASE_URL="http://127.0.0.1:$port" FLOWSHELF_YOUTUBE_THUMBNAILS=false \
    "$BIN" serve >"$WORK/$name.log" 2>&1 &
  local pid=$!
  PIDS+=("$pid")
  for _ in $(seq 1 100); do
    if curl --silent --noproxy '*' --max-time 1 "http://127.0.0.1:$port/healthz" >/dev/null 2>&1; then return 0; fi
    kill -0 "$pid" 2>/dev/null || fail "instance $name exited at start"
    sleep 0.1
  done
  fail "instance $name did not answer /healthz"
}

# setup NAME URL creates the admin account, which is then signed in.
setup() {
  local name=$1 url=$2 csrf
  req "$name" "$url/setup" >/dev/null
  csrf=$(token)
  [ -n "$csrf" ] || fail "no CSRF token on the setup page"
  req "$name" "$url/setup" --data-urlencode "csrf_token=$csrf" --data-urlencode "username=admin" \
    --data-urlencode "password=$PASSWORD" --data-urlencode "password_confirm=$PASSWORD" >/dev/null
  expect 303
}

# category NAME URL TITLE creates a top-level category and prints its ID.
category() {
  local name=$1 url=$2 title=$3 csrf
  req "$name" "$url/settings/categories" >/dev/null
  csrf=$(token)
  req "$name" "$url/settings/categories" --data-urlencode "csrf_token=$csrf" --data-urlencode "name=$title" \
    --data-urlencode "parent=" --data-urlencode "visibility=inherit" >/dev/null
  expect 303
  req "$name" "$url/settings/categories" >/dev/null
  first '/settings/categories/[0-9]+' | cut -d/ -f4
}

# download NAME URL ENTRY_PATH saves the first file of an entry to $WORK/got.
download() {
  local name=$1 url=$2 entry=$3 link
  req "$name" "$url$entry" >/dev/null
  link=$(first "$entry/files/[0-9]+/[^\"]+")
  [ -n "$link" ] || fail "$STEP: the entry page has no download link"
  req "$name" "$url$link" >"$WORK/got"
  expect 200
  case "$(header Content-Disposition)" in attachment*) ;; *) fail "$STEP: download is not an attachment" ;; esac
}

A="http://127.0.0.1:$PORT"
B="http://127.0.0.1:$((PORT + 1))"

step "start instance A"
start a "$PORT"
step "setup A"
setup a "$A"
step "create a category on A"
CAT_A=$(category a "$A" "Games")
[ -n "$CAT_A" ] || fail "no category ID"

step "upload a file (tus)"
head -c 300000 /dev/urandom >"$WORK/original.bin"
printf 'FlowShelf smoke test\n' >>"$WORK/original.bin"
SIZE=$(wc -c <"$WORK/original.bin" | tr -d ' ')
req a "$A/entries/new?category=$CAT_A" >/dev/null
CSRF=$(token)
req a "$A/uploads" -X POST -H "Tus-Resumable: 1.0.0" -H "Upload-Length: $SIZE" -H "X-CSRF-Token: $CSRF" \
  -H "Upload-Metadata: filename $(b64 smoke-build.bin),category $(b64 "$CAT_A")" >/dev/null
expect 201
UPLOAD=$(header Location)
UPLOAD_ID=${UPLOAD##*/}
[ -n "$UPLOAD_ID" ] || fail "no upload address"
# Two pieces, as a client resuming an upload would send them.
FIRST=100000
head -c "$FIRST" "$WORK/original.bin" >"$WORK/part1"
tail -c "+$((FIRST + 1))" "$WORK/original.bin" >"$WORK/part2"
req a "$A$UPLOAD" -X PATCH -H "Tus-Resumable: 1.0.0" -H "Upload-Offset: 0" -H "X-CSRF-Token: $CSRF" \
  -H "Content-Type: application/offset+octet-stream" --data-binary "@$WORK/part1" >/dev/null
expect 204
[ "$(header Upload-Offset)" = "$FIRST" ] || fail "upload offset after the first piece: $(header Upload-Offset)"
req a "$A$UPLOAD" -X PATCH -H "Tus-Resumable: 1.0.0" -H "Upload-Offset: $FIRST" -H "X-CSRF-Token: $CSRF" \
  -H "Content-Type: application/offset+octet-stream" --data-binary "@$WORK/part2" >/dev/null
expect 204
[ "$(header Upload-Offset)" = "$SIZE" ] || fail "upload offset at the end: $(header Upload-Offset)"

step "create an entry with the file"
req a "$A/entries" --data-urlencode "csrf_token=$CSRF" --data-urlencode "category=$CAT_A" \
  --data-urlencode "title=Smoke test build" --data-urlencode "description=Made by scripts/smoke.sh." \
  --data-urlencode "visibility=public" --data-urlencode "upload=$UPLOAD_ID" --data-urlencode "action=publish" >/dev/null
expect 303
ENTRY_A=$(header Location)
case "$ENTRY_A" in /e/[0-9]*) ;; *) fail "entry address: $ENTRY_A" ;; esac

step "download the file and compare"
download a "$A" "$ENTRY_A"
cmp -s "$WORK/original.bin" "$WORK/got" || fail "downloaded file differs from the upload"

step "export the entry as ZIP"
req a "$A$ENTRY_A/export" >"$WORK/export.zip"
expect 200
[ "$(head -c 2 "$WORK/export.zip")" = "PK" ] || fail "export is not a ZIP file"
grep -aq 'flowshelf.json' "$WORK/export.zip" || fail "export has no flowshelf.json"

step "start instance B"
start b "$((PORT + 1))"
step "setup B"
setup b "$B"
step "create a category on B"
CAT_B=$(category b "$B" "Imported")

step "import the ZIP into B"
req b "$B/entries/new/zip" >/dev/null
CSRF=$(token)
# The token has to be the first field: the form is read as a stream.
req b "$B/entries/new/zip" -F "csrf_token=$CSRF" -F "category=$CAT_B" \
  -F "file=@$WORK/export.zip;type=application/zip" >/dev/null
case "$(status)" in
  303) ENTRY_B=$(header Location) ;;
  200) ENTRY_B=$(first '/e/[0-9]+')
       grep -q 'Entry imported' "$WORK/body" || fail "import page does not report success" ;;
  *) fail "import: status $(status)" ;;
esac
case "$ENTRY_B" in /e/[0-9]*) ;; *) fail "imported entry address: $ENTRY_B" ;; esac

step "download the imported file and compare"
req b "$B$ENTRY_B" >/dev/null
grep -q 'Smoke test build' "$WORK/body" || fail "imported entry has another title"
download b "$B" "$ENTRY_B"
cmp -s "$WORK/original.bin" "$WORK/got" || fail "file in the second instance differs from the upload"

STEP="done"
echo "smoke: ok"
