#!/bin/bash
# What CI's Linux job checks, in one call that prints only what failed: a session pays
# for every line it reads and every call it makes.
#   check.sh         before a pull request is marked ready: every test of the packages changed
#                    since main, and the quick tests (-short) of the others; CI runs them all.
#                    A change to go.mod or go.sum is every package's.
#   check.sh full    every test, as CI: go test ./...
#   check.sh race    the race detector, as a release's dry run: go test -race -count=1 ./...
# Exits 0 when everything passed. The last line is the result, with the commit it was run on.
set -uo pipefail
cd "$(git rev-parse --show-toplevel)"

mode="${1:-changed}"
case "$mode" in changed | full | race) ;; *) echo "check: no such run: $mode (full, race or nothing)"; exit 2 ;; esac

# changed: the packages (as ./dir) with a file changed since main, committed or not. A file in
# no package's folder (testdata, a migration, web/static) is the nearest one's above it.
changed() {
  local base files dirs d
  base="$(git merge-base HEAD origin/main)" || return 1
  files="$(git diff --name-only --no-renames "$base" && git ls-files --others --exclude-standard)" || return 1
  if grep -qxE 'go\.(mod|sum)' <<<"$files"; then echo ./...; return; fi
  dirs="$(go list -f '{{.Dir}}' ./...)" || return 1
  while IFS= read -r d; do
    while d="$(dirname "$d")" && [ "$d" != . ]; do
      if grep -qxF "$PWD/$d" <<<"$dirs"; then echo "./$d"; break; fi
    done
  done <<<"$files" | sort -u
}

# A failing step's whole output is kept, and its path printed: what is shown of it can miss
# the line that mattered (#330).
out="$(mktemp -d "${TMPDIR:-/tmp}/check.XXXXXX")"
failed=()
trap '[ ${#failed[@]} -eq 0 ] && rm -rf "$out"' EXIT

# step <name> <command...>: quiet when it passes, what failed when it doesn't.
step() {
  local name="$1"
  shift
  if "$@" >"$out/$name" 2>&1; then
    echo "ok    $name"
  else
    echo "FAIL  $name, all of it in $out/$name"
    shown "$out/$name" | sed 's/^/      /'
    failed+=("$name")
  fi
}

# shown <file>: each failing test's name and the first lines of each of its messages (those
# from one line of code that follow each other counted, not shown), the first lines of a
# panic, a fatal error or a data race, a package that didn't build, each failing package
# (with its last lines when none of these said why: a test that exited); or, with none of
# those (a vet error), the last lines. A test's own logs can run to many lines, and its error
# can be anywhere among them.
shown() {
  awk '
    function out(s) { print s; said = 1 }
    function flush() { if (same) out(indent "(" same " more from " at ")"); same = 0 }
    /^ *--- FAIL: / { flush(); build = 0; panic = 0; fail = 1; at = ""; out($0); next }
    /^# / { flush(); fail = 0; build = 1; b = 0 }
    build && !/^(FAIL|ok)[ \t]/ { if (b++ < 12) out($0); next }
    /^(FAIL|ok)[ \t]/ {
      flush(); fail = 0; build = 0; panic = 0
      if (/^FAIL/) {
        if (!said) for (i = (nb > 8 ? nb - 8 : 0); i < nb; i++) out(last[i % 8])
        out($0)
      }
      said = 0; nb = 0; next
    }
    /^(panic: |fatal error: |WARNING: DATA RACE)/ { flush(); fail = 0; panic = 1; p = 0 }
    panic { if (p++ < 20) out($0); next }
    fail && /^ +[^ ]+\.go:[0-9]+: / {
      match($0, /[^ ]+\.go:[0-9]+:/)
      here = substr($0, RSTART, RLENGTH)
      if (here == at) { same++; skip = 1; next }
      flush(); at = here; indent = substr($0, 1, RSTART - 1); n = 0; skip = 0; out($0); next
    }
    fail && /^ +/ { if (skip) next; if (n++ < 3) out($0); else if (n == 4) out(indent "    ..."); next }
    { flush(); fail = 0; last[nb++ % 8] = $0 }
  ' "$1" >"$1.shown"
  if [ -s "$1.shown" ]; then
    cat "$1.shown"
  else
    tail -n 60 "$1"
  fi
}

fmt() { local l; l="$(gofmt -l .)" && [ -z "$l" ] || { echo "$l"; return 1; }; }
win() { GOOS=windows "$@"; }
# The packages that passed say nothing.
quiet() { "$@" 2>&1 | grep -v -e '^ok ' -e 'no test files'; return "${PIPESTATUS[0]}"; }
run_tests() {
  local full quick failed=0
  case "$mode" in
    race) quiet go test -race -count=1 ./...; return ;;
    full) quiet go test ./...; return ;;
  esac
  full="$(changed)" || { echo "the packages changed since origin/main couldn't be told: fetch it, or run check.sh full"; return 1; }
  if [ "$full" = ./... ]; then quiet go test ./...; return; fi
  quick="$(go list -f '{{.Dir}}' ./... | sed "s|^$PWD|.|" | grep -vxF -e "${full:-none}")"
  # Unquoted: a package a word.
  [ -z "$full" ] || quiet go test $full || failed=1
  [ -z "$quick" ] || quiet go test -short $quick || failed=1
  return "$failed"
}

step gofmt fmt
step modules bash -c 'go mod verify >/dev/null && go mod tidy -diff'
step vet go vet ./...
step vet-windows win go vet ./...
if command -v staticcheck >/dev/null; then
  step staticcheck staticcheck ./...
  step staticcheck-windows win staticcheck ./...
else
  echo "FAIL  staticcheck: not installed (go install honnef.co/go/tools/cmd/staticcheck@v0.8.2, as CI does)"
  failed+=(staticcheck)
fi
step tests run_tests

at="$(git rev-parse --short HEAD)"
[ -n "$(git status --porcelain)" ] && at="$at with uncommitted changes"
at="$at ($mode)"
if [ ${#failed[@]} -eq 0 ]; then
  echo "check: all passed at $at"
else
  echo "check: FAILED (${failed[*]}) at $at"
  exit 1
fi
