# Build with cgo: the search index uses mattn/go-sqlite3.
FROM golang:1.27.4-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=1 go build -tags 'sqlite_fts5,sqlite_omit_load_extension' \
    -ldflags "-s -w -X main.version=${VERSION}" -o /out/speki ./cmd/speki

FROM gcr.io/distroless/base-debian12:nonroot@sha256:7f0c72cd138b442ae0deeb69c08b1acf5525439ba251a49ad93c320a061567e5
COPY --from=build /out/speki /usr/local/bin/speki
WORKDIR /etc/speki
# Only the public port is exposed. Prometheus scrapes the internal port over the container network,
# which needs metrics_listen: ":9090" (the default is loopback only); don't publish it.
EXPOSE 8080
VOLUME /var/lib/speki
ENTRYPOINT ["/usr/local/bin/speki"]
