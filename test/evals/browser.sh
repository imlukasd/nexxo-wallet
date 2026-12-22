#!/bin/sh
# nexxo-fp: a1441c70
# Reuse the reviewed FLOW-001 disposable launcher, changing only its scenarios
# in a temporary copy. Fail if the launcher no longer has this exact hook.
set -eu
launcher=scripts/flow001/browser.sh
hook='"$node" scripts/flow001/payment.mjs "$http" "$db"'
[ "$(grep -Fxc "$hook" "$launcher")" = 1 ] || exit 1
tmp=$(mktemp -d)
trap 'rm -f "$tmp/run.sh"; rmdir "$tmp"' EXIT
sed 's|^"$node" scripts/flow001/payment.mjs "$http" "$db"$|"$node" test/evals/recovery.mjs "$http" "$db"\n"$node" test/evals/isolation.mjs "$http" "$db"|' "$launcher" >"$tmp/run.sh"
for name in recovery isolation; do
    grep -Fxq "\"\$node\" test/evals/$name.mjs \"\$http\" \"\$db\"" "$tmp/run.sh"
done
sh "$tmp/run.sh"
