#!/bin/sh
# nexxo-fp: 6a354f04
# Write one consistent snapshot of the wallet database to standard output.
# It holds password hashes and every transfer: store it like the database itself.
# Sessions stay out, so an old backup cannot revive a revoked login.
set -eu
used=$(psql -XqAt -v ON_ERROR_STOP=1 -c "SELECT to_regclass('app.users') IS NOT NULL")
[ "$used" = t ] || { echo "refusing to back up: this database holds no wallet" >&2; exit 1; }
exec pg_dump --format=custom --exclude-table-data=app.sessions
