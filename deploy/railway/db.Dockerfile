# nexxo-fp: 4d64322a
# One image for two services: the database, and the one-shot jobs that set it up.
# The base images match the root Dockerfile.
FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
RUN GOBIN=/out go install \
    -tags='no_clickhouse no_mssql no_mysql no_sqlite3 no_vertica no_ydb no_libsql' \
    github.com/pressly/goose/v3/cmd/goose@v3.30.2
# Go ships this certificate generator. The database image has no openssl.
RUN go build -trimpath -o /out/generate_cert /usr/local/go/src/crypto/tls/generate_cert.go

FROM postgres:18.6-alpine3.24@sha256:9ba53c7d41ea093baf5c1ba635ba5434c4f979880527d49bb7d9237d3193085b
WORKDIR /wallet
COPY --from=build /out/goose /out/generate_cert /usr/local/bin/
COPY db ./db
COPY scripts/release ./
COPY deploy/railway/db.sh deploy/railway/jobs.sh deploy/railway/pg_hba.conf ./
ENTRYPOINT ["sh"]
CMD ["db.sh"]
