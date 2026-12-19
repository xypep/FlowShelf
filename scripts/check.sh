#!/usr/bin/env bash
# Regenerate, format, vet and test: the check that has to be green before a
# roadmap task is ticked or anything is committed (see CLAUDE.md).
# Prints only failures and a one-line summary; exit code 0 means green.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

go tool templ generate >/dev/null 2>&1 || { echo "templ generate failed"; go tool templ generate 2>&1 | tail -20; exit 1; }
if command -v sqlc >/dev/null 2>&1; then
  sqlc generate || exit 1
else
  echo "note: sqlc is not installed; skipped 'sqlc generate' (CI runs it, see .github/workflows/ci.yml)"
fi
# Generated templ files are formatted by templ itself.
gofmt -w $(git ls-files -co --exclude-standard '*.go' | grep -v '_templ.go$')
go vet ./... || exit 1

out=$(go test ./... 2>&1)
status=$?
echo "$out" | grep -v -E 'no test files|^ok ' | head -"${LINES_MAX:-60}"
echo "tests: $(echo "$out" | grep -c '^ok ') packages ok, exit=$status"
exit $status
