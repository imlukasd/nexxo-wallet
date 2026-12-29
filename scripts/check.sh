#!/bin/sh
# nexxo-fp: 4f34970e
# Run one group of checks from the repository root: go, db, ops, web, browser, api or secrets.
# "go test ./..." reports ok while every database test is skipped, so a suite
# counts only if it exits 0, reports at least one pass and skips nothing.
set -eu
jobs=${CHECK_JOBS:-3}

if [ "${1:-}" = suite ]; then
    log=$(mktemp)
    trap 'rm -f "$log"' EXIT
    code=0
    sh "$2" >"$log" 2>&1 || code=$?
    passed=$(grep -cE '^ *--- PASS: |^PASS ' "$log" || :)
    skipped=$(grep -c -- '--- SKIP: ' "$log" || :)
    verdict=ok
    if [ "$code" -ne 0 ] || [ "$passed" -eq 0 ] || [ "$skipped" -ne 0 ]; then
        verdict=FAILED
        # The end of the log alone can miss the test that failed.
        grep -E -B 8 '^ *--- FAIL: |^FAIL |^panic: ' "$log" | head -n 80 || :
        echo "--- end of the log:"
        tail -n 40 "$log"
    fi
    echo "$verdict $2: exit $code, $passed passed, $skipped skipped"
    [ "$verdict" = ok ]
    exit
fi

# Read "package dependency" lines. Auth, money and agent stay independent, edge
# knows none of them, and no internal package reaches the composition root.
if [ "${1:-}" = boundaries ]; then
    awk -v root=nexxo.local/wallet/ '
        function in_module(path, module) { return index(path "/", root module "/") == 1 }
        NF == 2 { edges++ }
        function part(path) {
            return in_module(path, "internal/auth") ? "auth" : in_module(path, "internal/money") ? "money" :
                in_module(path, "internal/agent") ? "agent" : in_module(path, "internal/edge") ? "edge" : ""
        }
        (part($1) != "" && part($2) != "" && part($2) != "edge" && part($1) != part($2)) ||
        (in_module($1, "internal") && in_module($2, "cmd")) { print "forbidden import: " $0; bad = 1 }
        END { if (!edges) print "empty import graph"; exit bad || !edges }
    '
    exit
fi

# Every suite runs even when another fails. xargs then exits nonzero.
suites() { printf '%s\n' "$@" | xargs -P "$jobs" -I{} sh scripts/check.sh suite {}; }

case "${1:-}" in
go)
    unformatted=$(gofmt -l cmd internal scripts test)
    [ -z "$unformatted" ] || { echo "gofmt: $unformatted" >&2; exit 1; }
    go vet ./...
    log=$(mktemp)
    trap 'rm -f "$log"' EXIT
    go list -f '{{$p := .ImportPath}}{{range .Deps}}{{$p}} {{.}}{{"\n"}}{{end}}' ./cmd/... ./internal/... >"$log"
    sh scripts/check.sh boundaries <"$log"
    code=0
    go test -race -count=1 -v ./cmd/... ./internal/... >"$log" 2>&1 || code=$?
    skipped=$(grep -- '--- SKIP: ' "$log" | grep -v ' TestHashCapacity ' || :)
    passed=$(grep -c '^--- PASS: ' "$log" || :)
    if [ "$code" -ne 0 ] || [ -n "$skipped" ] || [ "$passed" -eq 0 ]; then
        # The whole log: a race report may not come back on a second run.
        cat "$log"
        echo "FAILED cmd and internal: exit $code, $passed passed, unexpected skips: ${skipped:-none}"
        exit 1
    fi
    echo "ok cmd and internal: $passed passed, only the opt-in measurement skipped"
    # Database tests skip here by design. The db group runs them.
    go test -race -count=1 ./scripts/... ./test/...
    ;;
db)
    suites scripts/db001/postgres.sh test/agent/http.sh test/agent/postgres.sh test/auth/postgres.sh test/auth/signup.sh test/hot/postgres.sh \
        test/evals/postgres.sh test/money/http.sh test/money/postgres.sh test/pin/postgres.sh
    ;;
ops)
    # Listed by name, so a deleted suite fails. A new one must be added here.
    set --
    for name in agent batch breaker busy gate hold migrate privileges ready reconcile restore resume start stop tls; do
        set -- "$@" "scripts/ops001/$name.sh"
    done
    for file in scripts/ops001/*.sh; do
        case " scripts/ops001/lib.sh $* " in *" $file "*) ;; *) echo "FAILED $file: in no group" >&2; exit 1 ;; esac
    done
    # Build once so parallel suites reuse the layers.
    docker compose -p wallet-check build
    suites "$@"
    ;;
web)
    cd web
    npm run typecheck
    npm run lint
    npm test
    npm run build
    npm run test:browser
    ;;
browser)
    # One at a time: both build the web bundle in the same directory.
    jobs=1
    suites scripts/flow001/browser.sh test/evals/browser.sh
    ;;
api)
    # Needs the packages locked in scripts/api/requirements.txt.
    python3 -m openapi_spec_validator api/openapi.yaml
    broken=$(mktemp)
    trap 'rm -f "$broken"' EXIT
    # The control: the same contract with one reference that leads nowhere.
    sed '0,/#\/components\//s//#\/components\/missing-/' api/openapi.yaml >"$broken"
    if reason=$(python3 -m openapi_spec_validator "$broken" 2>&1); then
        echo "FAILED api: a broken reference was accepted" >&2
        exit 1
    fi
    case "$reason" in
    */components/missing-*) echo "ok api: valid, and a broken reference is rejected" ;;
    *) echo "FAILED api: the control failed for another reason" >&2; exit 1 ;;
    esac
    ;;
secrets)
    # Every commit of every branch, so a secret deleted later is still found.
    [ "$(git rev-parse --is-shallow-repository)" = false ] || { echo "FAILED secrets: needs the full history" >&2; exit 1; }
    log=$(mktemp)
    trap 'rm -f "$log"' EXIT
    code=0
    docker run --rm --network none -v "$PWD:/repo:ro" \
        zricethezav/gitleaks@sha256:e1b35e12a8c6fa8901f060459cfb6b2fc4c484d3afbe3b029733a3bbfab07055 \
        git /repo --redact --verbose --no-banner --no-color >"$log" 2>&1 || code=$?
    cat "$log"
    # A scan that could not read the repository reports no leaks either.
    grep -Eq ' [1-9][0-9]* commits scanned' "$log" || { echo "FAILED secrets: nothing was scanned" >&2; exit 1; }
    exit "$code"
    ;;
*)
    echo "usage: sh scripts/check.sh go|db|ops|web|browser|api|secrets" >&2
    exit 2
    ;;
esac
