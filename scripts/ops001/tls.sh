#!/bin/sh
# nexxo-fp: df565848
# OPS-B1: the release image in live mode trusts only the right certificate and host name.
# PROXY-06: it limits the client the ingress saw, not the ingress.
. scripts/ops001/lib.sh
mkdir "$tmp/pki"
(
    cd "$tmp/pki"
    for ca in good other; do
        openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=synthetic $ca CA" \
            -keyout "$ca.key" -out "$ca.crt"
    done
    openssl req -newkey rsa:2048 -nodes -subj /CN=synthetic -keyout server.key -out server.csr
    echo 'subjectAltName=DNS:db.wallet.test' >san
    openssl x509 -req -in server.csr -CA good.crt -CAkey good.key -CAcreateserial -days 2 -extfile san -out server.crt
) >/dev/null 2>&1 || fail "certificate setup"
chmod 755 "$tmp" "$tmp/pki"
chmod 644 "$tmp"/pki/*.crt "$tmp/pki/server.key"

# Both names reach the same server. Only the first is in its certificate.
cat >"$tmp/live.yaml" <<'YAML'
services:
  db:
    entrypoint:
      - sh
      - -ec
      - |
        install -o postgres -g postgres -m 600 /pki/server.key /tmp/server.key
        exec docker-entrypoint.sh postgres -c ssl=${DB_SSL} -c ssl_cert_file=/pki/server.crt -c ssl_key_file=/tmp/server.key
    volumes: ["${PKI}:/pki:ro"]
    networks:
      default:
        aliases: [db.wallet.test, imposter.wallet.test]
  bootstrap:
    environment:
      WALLET_APP_PASSWORD: ${LIVE_PASSWORD}
      WALLET_AGENT_PASSWORD: ${LIVE_AGENT_PASSWORD}
  app:
    environment:
      WALLET_MODE: live
      WALLET_ORIGIN: https://wallet.test
      WALLET_TRUSTED_PROXIES: ${LIVE_PROXIES}
      WALLET_CLIENT_HEADER: ${LIVE_HEADER}
      PGHOST: ${LIVE_DB}
      PGPASSWORD: ${LIVE_PASSWORD}
      WALLET_AGENT_PASSWORD: ${LIVE_AGENT_PASSWORD}
      PGSSLMODE: verify-full
      PGSSLROOTCERT: /ca.crt
    volumes: ["${PKI}/${LIVE_CA}.crt:/ca.crt:ro"]
YAML
export PKI="$tmp/pki" DB_SSL=on LIVE_CA=good LIVE_DB=db.wallet.test
# This script plays the ingress. Docker forwards it from a private gateway address.
export LIVE_PROXIES=10.0.0.0/8,172.16.0.0/12,192.168.0.0/16 LIVE_HEADER=
LIVE_PASSWORD=$(openssl rand -hex 24)
LIVE_AGENT_PASSWORD=$(openssl rand -hex 24)
export LIVE_PASSWORD LIVE_AGENT_PASSWORD
dc() { docker compose -p "$project" -f "$tmp/src/compose.yaml" -f "$tmp/live.yaml" "$@"; }

up || { tail -20 "$tmp/up.log" >&2; fail "compose up in live mode"; }
await /readyz 200
same "encrypted application connections" "true" \
    "$(sql "SELECT bool_and(ssl) FROM pg_stat_ssl JOIN pg_stat_activity USING (pid) WHERE usename = 'wallet_app'" | sed 's/^t$/true/')"
pass "verified TLS connection"

# The ingress ends HTTPS and forwards HTTP. The browser origin stays HTTPS.
live() {
    curl --noproxy '*' -s --max-time 10 -D "$tmp/headers" -o "$tmp/body" -w '%{http_code}' \
        -H "Origin: $1" -H 'X-Wallet-Request: 1' -H 'Content-Type: application/json' \
        -H 'X-Forwarded-For: 203.0.113.1' -d '{"handle":"alice","password":"synthetic demo passphrase"}' "$origin/v1/signup"
}
same "HTTP origin" 403 "$(live http://wallet.test)"
same "local origin" 403 "$(live "$origin")"
same "live signup" 201 "$(live https://wallet.test)"
cookie=$(tr -d '\r' <"$tmp/headers" | sed -n 's/^[Ss]et-[Cc]ookie: //p')
case "$cookie" in __Host-wallet=*) ;; *) fail "live cookie name" ;; esac
for flag in 'Path=/' 'Max-Age=43200' HttpOnly Secure 'SameSite=Lax'; do
    printf '%s;' "$cookie" | grep -Fq "; $flag;" || fail "live cookie lacks $flag"
done
if printf '%s' "$cookie" | grep -iq domain; then fail "live cookie has a domain"; fi
me=$(curl --noproxy '*' -s --max-time 5 -o /dev/null -w '%{http_code}' -H "Cookie: ${cookie%%;*}" "$origin/v1/me")
same "live session" 200 "$me"
pass "HTTPS origin and __Host- cookie"

# knock [X-Forwarded-For] sends an empty object: 400 means the limit admitted it.
knock() {
    curl --noproxy '*' -s --max-time 10 -o /dev/null -w '%{http_code}' \
        -H 'Origin: https://wallet.test' -H 'X-Wallet-Request: 1' -H 'Content-Type: application/json' \
        ${1:+-H "X-Forwarded-For: $1"} -d '{}' "$origin/v1/signup"
}
for i in 1 2 3 4 5 6 7 8 9 10; do
    same "client A, attempt $i" 400 "$(knock "198.51.100.$i, 203.0.113.9")"
done
same "client A, attempt 11 with a new forged address" 429 "$(knock '198.51.100.99, 203.0.113.9')"
same "client B" 400 "$(knock 203.0.113.10)"
same "no forwarded address" 503 "$(knock)"
pass "limits per forwarded client"

LIVE_PROXIES=192.0.2.0/24
dc up -d --no-deps app >/dev/null 2>&1 || fail "app start with another proxy range"
await /readyz 200
same "peer outside the proxy range" 503 "$(knock 203.0.113.11)"
dc logs --no-color --no-log-prefix app | grep -q '"outcome":"untrusted_peer"' || fail "no untrusted peer log"
LIVE_PROXIES=10.0.0.0/8,172.16.0.0/12,192.168.0.0/16
pass "untrusted peer refused"

# PROXY-11: a host that reports the client in X-Real-IP, behind a changing CDN hop.
knock_real() {
    curl --noproxy '*' -s --max-time 10 -o /dev/null -w '%{http_code}' \
        -H 'Origin: https://wallet.test' -H 'X-Wallet-Request: 1' -H 'Content-Type: application/json' \
        -H "X-Forwarded-For: $2, 192.0.2.98" ${1:+-H "X-Real-IP: $1"} -d '{}' "$origin/v1/signup"
}
LIVE_HEADER=X-Real-IP
dc up -d --no-deps app >/dev/null 2>&1 || fail "app start with X-Real-IP"
await /readyz 200
for i in 1 2 3 4 5 6 7 8 9 10; do
    same "real client A, attempt $i" 400 "$(knock_real 203.0.113.9 203.0.113.9)"
done
same "real client B through the same hop" 400 "$(knock_real 203.0.113.10 203.0.113.10)"
same "real client A with a forged X-Forwarded-For" 429 "$(knock_real 203.0.113.9 198.51.100.77)"
same "no X-Real-IP" 503 "$(knock_real '' 203.0.113.9)"
LIVE_HEADER=
pass "limits per client in X-Real-IP"

# refused <name>: the process lives, serves nothing and logs why.
refused() {
    dc up -d --no-deps app >/dev/null 2>&1 || fail "$1: app start"
    await /healthz 200
    same "$1: readiness" 503 "$(status /readyz)"
    same "$1: signup" 503 "$(live https://wallet.test)"
    same "$1: application connections" 0 "$(sql "SELECT count(*) FROM pg_stat_activity WHERE usename = 'wallet_app'")"
    dc logs --no-color --no-log-prefix app | grep -q '"outcome":"database_unavailable"' || fail "$1: no log"
    pass "$1 refused"
}
LIVE_CA=other
refused "unknown certificate authority"
LIVE_CA=good LIVE_DB=imposter.wallet.test
# Control: the wrong name works when nobody checks it, so only the check refuses it.
same "unchecked imposter" 1 "$(dc exec -T -e PGPASSWORD="$LIVE_PASSWORD" db \
    psql -XqAt "host=imposter.wallet.test user=wallet_app dbname=wallet sslmode=require" -c 'SELECT 1')"
refused "wrong host name"
LIVE_DB=db.wallet.test DB_SSL=off
dc up -d --no-deps --wait db >/dev/null 2>&1 || fail "plaintext database start"
same "plaintext control" 1 "$(dc exec -T -e PGPASSWORD="$LIVE_PASSWORD" db \
    psql -XqAt "host=db.wallet.test user=wallet_app dbname=wallet sslmode=disable" -c 'SELECT 1')"
refused "server without TLS"
