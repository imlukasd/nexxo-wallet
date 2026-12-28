#!/bin/sh
# nexxo-fp: 267c1e21
# OPS-C1: the check command turns red for a skipped, empty, failing or missing suite,
# and CI runs every group with pinned actions and a read-only token.
set -eu
fail() { echo "FAIL $*" >&2; exit 1; }
pass() { echo "PASS $*"; }
[ -f scripts/check.sh ] || fail "missing scripts/check.sh: skipped database suites still look green"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir "$tmp/src" "$tmp/bin"
git ls-files -co --exclude-standard | tar -cf - -T - | tar -xf - -C "$tmp/src"
# Stand-ins for the slow suites: only the verdict is under test here.
printf '#!/bin/sh\nexit 0\n' >"$tmp/bin/docker"
cp "$tmp/bin/docker" "$tmp/bin/gofmt"
cat >"$tmp/bin/go" <<'GO'
#!/bin/sh
case "$1" in
list) echo "nexxo.local/wallet/internal/auth nexxo.local/wallet/internal/${GO_IMPORT:-edge}" ;;
test) cat "$GO_OUTPUT" ;;
esac
GO
chmod +x "$tmp/bin/"*
real=$PATH
PATH=$tmp/bin:$PATH
export PATH
good='echo "--- PASS: TestStandIn (0.00s)"; echo "PASS stand-in"'
# The suites are named here, not read from check.sh, so dropping one is noticed.
db='scripts/db001/postgres.sh test/agent/http.sh test/agent/postgres.sh test/auth/postgres.sh test/auth/signup.sh test/hot/postgres.sh test/evals/postgres.sh test/money/http.sh test/money/postgres.sh test/pin/postgres.sh'
browser='scripts/flow001/browser.sh test/evals/browser.sh'
ops='agent batch breaker busy hold migrate privileges ready reconcile restore resume start stop tls'
for file in $db $browser; do [ -f "$file" ] || fail "missing $file"; done
for name in $ops; do [ -f "scripts/ops001/$name.sh" ] || fail "missing scripts/ops001/$name.sh"; done
reset() {
    for file in $db $browser; do echo "$good" >"$tmp/src/$file"; done
    for name in $ops; do echo "$good" >"$tmp/src/scripts/ops001/$name.sh"; done
    echo "$good" >"$tmp/src/scripts/ops001/gate.sh"
}
check() { (cd "$tmp/src" && sh scripts/check.sh "$1") >"$tmp/out" 2>&1; }

reset
for group in db ops browser; do check "$group" || { cat "$tmp/out" >&2; fail "$group is red with passing suites"; }; done
pass "passing suites are green"

for suite in $db $browser $(printf 'scripts/ops001/%s.sh ' $ops); do
    group=db
    case "$suite" in scripts/ops001/*) group=ops ;; */browser.sh) group=browser ;; esac
    reset
    echo 'echo "    --- SKIP: TestHidden/case (0.00s)"' >>"$tmp/src/$suite"
    if check "$group"; then fail "$suite: a skipped test is green"; fi
    grep -q "$suite" "$tmp/out" || fail "$suite: the skip is not attributed"
done
pass "a skip in any suite is red and named"

suite=test/money/postgres.sh
reset
echo 'echo "testing: warning: no tests to run"; echo PASS' >"$tmp/src/$suite"
if check db; then fail "zero tests are green"; fi
reset
echo "$good; exit 3" >"$tmp/src/$suite"
if check db; then fail "a failing suite is green"; fi
for other in $db; do grep -q "$other" "$tmp/out" || fail "$other was not reported beside the failure"; done
reset
rm "$tmp/src/$suite"
if check db; then fail "a missing suite is green"; fi
reset
echo "$good" >"$tmp/src/scripts/ops001/forgotten.sh"
if check ops; then fail "a suite that no group runs is green"; fi
rm "$tmp/src/scripts/ops001/forgotten.sh"
if check nonsense; then fail "an unknown group is green"; fi
pass "empty, failing, missing and unknown are red"

# The go group may skip only the opt-in measurement outside the database packages.
GO_OUTPUT=$tmp/go.txt
export GO_OUTPUT
printf -- '--- PASS: TestBreaker (0.00s)\n--- SKIP: TestHashCapacity (0.00s)\n' >"$GO_OUTPUT"
check go || { cat "$tmp/out" >&2; fail "the go group is red with passing tests"; }
echo '--- SKIP: TestBreaker (0.00s)' >"$GO_OUTPUT"
if check go; then fail "an unexpected Go skip is green"; fi
grep -q 'TestBreaker' "$tmp/out" || fail "the Go skip is not named"
echo 'testing: warning: no tests to run' >"$GO_OUTPUT"
if check go; then fail "a go group without tests is green"; fi
echo '--- PASS: TestBreaker (0.00s)' >"$GO_OUTPUT"
if GO_IMPORT=money check go; then fail "the go group ignores a forbidden import"; fi
wallet=nexxo.local/wallet
edges() { printf '%s\n' "$1" | sh scripts/check.sh boundaries >/dev/null 2>&1; }
edges "$wallet/cmd/wallet $wallet/internal/money" || fail "an allowed import is red"
for edge in "auth $wallet/internal/money" "money $wallet/internal/auth" "edge $wallet/internal/auth" \
    "edge $wallet/internal/money" "auth $wallet/cmd/wallet" "agent $wallet/internal/auth" "agent $wallet/internal/money" \
    "auth $wallet/internal/agent" "money $wallet/internal/agent" "edge $wallet/internal/agent"; do
    if edges "$wallet/internal/$edge"; then fail "a forbidden import is green: $edge"; fi
done
if edges ""; then fail "an empty import graph is green"; fi
pass "unexpected Go skips and forbidden imports are red"

# A validator that accepts everything, rejects everything or crashes proves nothing.
python() { printf '#!/bin/sh\n%s\n' "$1" >"$tmp/bin/python3"; chmod +x "$tmp/bin/python3"; }
python 'for file; do :; done; if grep -n "#/components/missing-" "$file"; then exit 1; fi'
check api || { cat "$tmp/out" >&2; fail "a valid contract is red"; }
for verdict in 'exit 0' 'echo missing-; exit 1' 'for file; do :; done; ! grep -q "#/components/missing-" "$file"'; do
    python "$verdict"
    if check api; then fail "a useless contract validator is green: $verdict"; fi
done
rm "$tmp/bin/python3"
pass "the contract check notices a validator that proves nothing"

# The real scanner, on a repository whose secret was deleted in a later commit.
mkdir -p "$tmp/leak/scripts"
cp scripts/check.sh "$tmp/leak/scripts/"
history() { git -C "$tmp/leak" -c user.name=test -c user.email=test@example.invalid "$@"; }
scan() { (cd "$1" && PATH=$real sh scripts/check.sh secrets) >"$tmp/out" 2>&1; }
history init -q
history add .
history commit -qm clean
scan "$tmp/leak" || { cat "$tmp/out" >&2; fail "a clean history is red"; }
# Built at run time, so this file holds nothing that looks like a secret.
secret=ghp_$(head -c 400 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | cut -c1-36)
echo "token = $secret" >"$tmp/leak/config"
history add .
history commit -qm add
history rm -q config
history commit -qm remove
if scan "$tmp/leak"; then fail "a secret in the history is green"; fi
grep -q 'leaks found' "$tmp/out" || fail "the scan failed for another reason"
if grep -q "$secret" "$tmp/out"; then fail "the scan printed the secret"; fi
git clone -q --depth 1 "file://$tmp/leak" "$tmp/shallow"
if scan "$tmp/shallow"; then fail "a shallow clone hides the history and is green"; fi
pass "a deleted secret is found and never printed"

ci=.github/workflows/ci.yml
[ -f "$ci" ] || fail "missing $ci"
for group in go db ops web browser api secrets; do
    grep -Eq "run: sh scripts/check.sh $group\$" "$ci" || fail "CI does not run $group"
done
if grep -E '^ *-? *uses:' "$ci" | grep -Evq 'uses: actions/[a-z-]+@[0-9a-f]{40} # v[0-9.]+$'; then fail "an action is not pinned to a commit"; fi
grep -A1 '^permissions:' "$ci" | grep -q '^  contents: read$' || fail "the CI token is not read-only"
if grep -Eq 'secrets\.|pull_request_target|: write|continue-on-error|\|\| true' "$ci"; then fail "CI uses a secret, a write scope or hides a failure"; fi
# A branch with an open pull request would otherwise run twice, and a newer push
# to main must never cancel the only run of an earlier commit.
grep -A1 '^  push:' "$ci" | grep -q '^    branches: \[main\]$' || fail "CI runs pushes outside main"
grep -q '^  pull_request:$' "$ci" || fail "CI does not run pull requests"
cancel=$(sed -n 's/^ *cancel-in-progress: //p' "$ci")
[ "$cancel" = "\${{ github.event_name == 'pull_request' }}" ] || fail "CI may cancel a run on main"
pass "CI runs every group, pinned and read-only, once per change"
