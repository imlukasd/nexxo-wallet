#!/bin/sh
# nexxo-fp: a1441c70
# Reuse the reviewed FLOW-001 disposable launcher, changing only its scenario
# in a temporary copy. Fail if the launcher no longer has this exact hook.
set -eu
launcher=scripts/flow001/browser.sh
hook='"$node" scripts/flow001/payment.mjs "$http" "$db"'
[ "$(grep -Fxc "$hook" "$launcher")" = 1 ] || exit 1
tmp=$(mktemp -d)
trap 'rm -f "$tmp/run.sh"; rmdir "$tmp"' EXIT
sed 's|^"$node" scripts/flow001/payment.mjs "$http" "$db"$|"$node" test/evals/recovery.mjs "$http" "$db"|' "$launcher" >"$tmp/run.sh"
grep -Fxq '"$node" test/evals/recovery.mjs "$http" "$db"' "$tmp/run.sh"
sh "$tmp/run.sh"
