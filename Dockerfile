# nexxo-fp: b798a4bc
# Base images are pinned by digest, so a moved tag cannot change a build.
FROM node:24.14.1-alpine3.23@sha256:8510330d3eb72c804231a834b1a8ebb55cb3796c3e4431297a24d246b8add4d5 AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
RUN GOBIN=/out go install \
    -tags='no_clickhouse no_mssql no_mysql no_sqlite3 no_vertica no_ydb no_libsql' \
    github.com/pressly/goose/v3/cmd/goose@v3.30.2
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN go build -mod=readonly -trimpath -o /out/wallet ./cmd/wallet

# One-shot database jobs. Never deployed as the serving image.
FROM postgres:18.6-alpine3.24@sha256:cc826de7a446b6585bd70af231450808a2e24edd9c5ba55d46ac0f5269e643cc AS migrate
WORKDIR /migrate
COPY --from=build /out/goose /usr/local/bin/goose
COPY db ./db
COPY scripts/release ./
USER postgres
ENTRYPOINT ["sh"]
CMD ["migrate.sh"]

# The served image: one binary and the built web files, without a root user.
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS app
WORKDIR /app
COPY --from=build /out/wallet ./wallet
COPY --from=web /web/dist ./web/dist
USER 10001:10001
# Exec form: the process itself must receive SIGTERM to drain requests.
ENTRYPOINT ["/app/wallet"]
