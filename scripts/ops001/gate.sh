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
chmod +x "$tmp/bin/docker"
PATH=$tmp/bin:$PATH
export PATH
good='echo "--- PASS: TestStandIn (0.00s)"; echo "PASS stand-in"'
# The suites are named here, not read from check.sh, so dropping one is noticed.
db='scripts/db001/postgres.sh test/auth/postgres.sh test/auth/signup.sh test/evals/postgres.sh test/money/http.sh test/money/postgres.sh'
ops='breaker hold migrate privileges ready restore start stop tls'
reset() {
    for file in $db; do echo "$good" >"$tmp/src/$file"; done
    for name in $ops; do echo "$good" >"$tmp/src/scripts/ops001/$name.sh"; done
    echo "$good" >"$tmp/src/scripts/ops001/gate.sh"
}
check() { (cd "$tmp/src" && sh scripts/check.sh "$1") >"$tmp/out" 2>&1; }

reset
for group in db ops; do check "$group" || { cat "$tmp/out" >&2; fail "$group is red with passing suites"; }; done
pass "passing suites are green"

for suite in $db scripts/ops001/tls.sh; do
    group=db
    case "$suite" in scripts/ops001/*) group=ops ;; esac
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
if check nonsense; then fail "an unknown group is green"; fi
pass "empty, failing, missing and unknown are red"

ci=.github/workflows/ci.yml
[ -f "$ci" ] || fail "missing $ci"
for group in go db ops web browser; do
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
