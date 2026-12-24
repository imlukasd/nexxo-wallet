#!/bin/sh
# nexxo-fp: 8d0e990a
# Start PostgreSQL with TLS. The private key is created once on the volume and
# never leaves it. The certificate is public: clients need it as WALLET_DB_CA.
set -eu
: "${RAILWAY_PRIVATE_DOMAIN:?}" "${POSTGRES_PASSWORD:?}"
tls=/var/lib/postgresql/tls
if [ ! -f "$tls/key.pem" ]; then
    new=$(mktemp -d /var/lib/postgresql/tls.XXXXXX)
    (cd "$new" && generate_cert --ca --ecdsa-curve P256 --duration 8760h --host "$RAILWAY_PRIVATE_DOMAIN")
    chown -R postgres:postgres "$new"
    chmod 600 "$new/key.pem"
    mv "$new" "$tls"
fi
cat "$tls/cert.pem"
# The free plan has 0.5 GB of disk and of memory, so WAL and buffers stay small.
exec docker-entrypoint.sh postgres \
    -c ssl=on -c ssl_cert_file="$tls/cert.pem" -c ssl_key_file="$tls/key.pem" \
    -c hba_file=/wallet/pg_hba.conf \
    -c shared_buffers=64MB -c max_connections=30 -c min_wal_size=32MB -c max_wal_size=64MB
