#!/bin/bash
# A scratch copy of everything the app needs to be tried by hand or by a script: a HOME holding
# a fake ComfyUI install, which first run finds, and a data folder.
#   seed.sh <dir>               the library of about 55 small model files, first run done
#   seed.sh <dir> --first-run   the same files, and no data folder yet: the app opens on first run
#   seed.sh <dir> --large       the generated library of 20,000 models, scanned (minutes;
#                               performance.md, "Measuring"), in place of the small one
# <dir> must be empty or not there. What is made (seed.cjs says what the files are):
#   <dir>/home           HOME for the app: ComfyUI/models, a workflow, output pictures
#   <dir>/data           the data folder: the install added as the main folder and scanned, one
#                        model missing, the output folder set, the daily update checks off
#   <dir>/served         what `node scripts/seed.cjs serve <dir>` serves, with ranges
#   <dir>/modelgrimoire  the app, built from this tree
# The last lines say how to start the app on it. Nothing here changes a rule of the app: the
# library folder is added as first run adds one, by the install's id, with the page's token.
set -euo pipefail
cd "$(dirname "$0")/.."

dir="" mode=small
for a in "$@"; do
  case "$a" in
    --first-run) mode=first ;;
    --large) mode=large ;;
    -*) echo "seed: unknown flag $a" >&2; exit 2 ;;
    *) dir="$a" ;;
  esac
done
[ -n "$dir" ] || { echo "usage: seed.sh <dir> [--first-run | --large]" >&2; exit 2; }
mkdir -p "$dir"
dir="$(cd "$dir" && pwd)"
[ -z "$(ls -A "$dir")" ] || { echo "seed: $dir isn't empty" >&2; exit 2; }

if [ "$mode" = large ]; then
  # The budget test makes the library and scans it, and MG_KEEP leaves both: library/ and data/.
  MG_BUDGETS=1 MG_LARGE=1 MG_KEEP="$dir" go test ./web -run '^TestTheAppBudget$' -count=1 -timeout 60m >"$dir/seed.log" 2>&1 ||
    { tail -n 30 "$dir/seed.log" >&2; exit 1; }
  mkdir -p "$dir/home"
  # No daily checks of services from a scratch app, as in the small one.
  node -e 'const fs = require("node:fs"); const s = JSON.parse(fs.readFileSync(process.argv[1]));
    s.background.checkModelUpdates = false; s.background.checkAppUpdates = false;
    fs.writeFileSync(process.argv[1], JSON.stringify(s, null, 1));' "$dir/data/settings.json"
  rm -f "$dir/data/instance.json" "$dir/data/instance.lock"
else
  node scripts/seed.cjs files "$dir"
fi
go build -o "$dir/modelgrimoire" ./cmd/modelgrimoire

if [ "$mode" = small ]; then
  mkdir -p "$dir/data"
  # Settings the page can't set without the window's folder dialog, and no daily checks of
  # services from a scratch app.
  cat >"$dir/data/settings.json" <<JSON
{"version": 1,
 "pictures": {"fetchSamples": true, "coverAdult": true, "outputFolders": ["$dir/home/ComfyUI/output"], "workflowsFolder": ""},
 "background": {"checkModelUpdates": false, "identifyNew": false, "hardLinkDupes": false, "leftoverDays": 0, "checkAppUpdates": false}}
JSON

  HOME="$dir/home" XDG_CONFIG_HOME="" XDG_DATA_HOME="" "$dir/modelgrimoire" -no-gui -port 0 -data "$dir/data" >"$dir/seed.log" 2>&1 &
  app=$!
  trap 'kill "$app" 2>/dev/null || true' EXIT
  address=""
  for _ in $(seq 100); do
    address="$(grep -o 'running at http://127\.0\.0\.1:[0-9]*' "$dir/seed.log" | head -n 1 || true)"
    [ -n "$address" ] && break
    sleep 0.1
  done
  [ -n "$address" ] || { echo "seed: the app didn't start; see $dir/seed.log" >&2; exit 1; }
  # The log is a file, so the address in it has no token: instance.json has it.
  base="${address#running at }" token="$(sed -n 's/.*"token": *"\([^"]*\)".*/\1/p' "$dir/data/instance.json")"
  [ -n "$token" ] || { echo "seed: no token in $dir/data/instance.json" >&2; exit 1; }
  api() { # api <method> <path> [body]
    curl -sS --fail-with-body --noproxy '*' -X "$1" -H "X-Grimoire-Token: $token" -H 'Content-Type: application/json' ${3:+-d "$3"} "$base$2"
  }
  idle() { # until no job waits or runs
    for _ in $(seq 600); do
      api GET '/api/jobs?limit=50' | grep -q '"state":"\(queued\|running\)"' || return 0
      sleep 0.2
    done
    echo "seed: the jobs didn't end; see $dir/seed.log" >&2
    exit 1
  }
  install="$(api GET /api/comfy/installs | grep -o '"id":"i[0-9a-f]*"' | head -n 1 | cut -d'"' -f4)"
  [ -n "$install" ] || { echo "seed: the app found no install in $dir/home" >&2; exit 1; }
  api POST /api/roots "{\"install\": \"$install\"}" >/dev/null
  sleep 0.5
  idle
  # A model whose file went away: missing.
  rm "$dir/home/ComfyUI/models/loras/Flux/neon_city_flux.safetensors"
  api POST /api/library/scan '{}' >/dev/null
  sleep 0.5
  idle
  total="$(api GET '/api/models?limit=0' | grep -o '"total":[0-9]*' | head -n 1)"
  kill "$app"
  wait "$app" 2>/dev/null || true
  trap - EXIT
  echo "seed: the library holds ${total#*:} models"
fi

cat <<SAY
seed: $dir is ready ($mode). Start the app from the repository's folder (-dev reads web/static there):
  HOME=$dir/home XDG_CONFIG_HOME= XDG_DATA_HOME= $dir/modelgrimoire -no-gui -dev -port 0 -data $dir/data
In a terminal it prints its address with the token. Files to download, typed or pasted in the add box:
  node scripts/seed.cjs serve $dir 8791    # http://127.0.0.1:8791/files/tiny_lora.safetensors
SAY
