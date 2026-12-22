#!/bin/sh
# nexxo-fp: 4f34970e
# Run one group of checks from the repository root: go, db, ops, web or browser.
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
        tail -n 40 "$log"
    fi
    echo "$verdict $2: exit $code, $passed passed, $skipped skipped"
    [ "$verdict" = ok ]
    exit
fi

# Read "package dependency" lines. Auth and money stay independent, edge knows
# neither, and no internal package reaches the composition root.
if [ "${1:-}" = boundaries ]; then
    awk -v root=nexxo.local/wallet/ '
        function in_module(path, module) { return index(path "/", root module "/") == 1 }
        NF == 2 { edges++ }
        (in_module($1, "internal/auth") && in_module($2, "internal/money")) ||
        (in_module($1, "internal/money") && in_module($2, "internal/auth")) ||
        (in_module($1, "internal/edge") && (in_module($2, "internal/auth") || in_module($2, "internal/money"))) ||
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
    suites scripts/db001/postgres.sh test/auth/postgres.sh test/auth/signup.sh \
        test/evals/postgres.sh test/money/http.sh test/money/postgres.sh
    ;;
ops)
    # Listed by name, so a deleted suite fails. A new one must be added here.
    set --
    for name in breaker gate hold migrate privileges ready restore start stop tls; do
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
*)
    echo "usage: sh scripts/check.sh go|db|ops|web|browser" >&2
    exit 2
    ;;
esac
