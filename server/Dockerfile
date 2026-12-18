# KnockKnockie: a static binary on an empty image (plus CA roots, which push providers need), running as a
# non-root user. Bases are pinned by digest of the multi-arch index; update them on purpose (see docs/releasing.md).
#
#   docker build -t knockknockie --build-arg VERSION=2026.12.0 .
#   docker buildx build --platform linux/amd64,linux/arm64 ...

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.25@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
WORKDIR /src
COPY go.mod ./
COPY . .
# The tests run in the build: an image that fails its own tests is not built. (The race detector needs cgo; CI runs it.)
RUN go vet ./... && go test ./...
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -ldflags "-s -w -X main.version=${VERSION}" -o /out/knockknockie . \
 && mkdir -p /out/data && chmod 0700 /out/data

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS certs
RUN apk add --no-cache ca-certificates

FROM scratch
COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/knockknockie /knockknockie
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
# The image listens on all interfaces (the proxy reaches it over the network), so it needs KNOCKKNOCKIE_PROXY_SECRET.
# This environment WINS over a config file: a `listen`, `api_listen` or `admin_listen` in the file is overridden; to bind
# elsewhere, set KNOCKKNOCKIE_LISTEN / KNOCKKNOCKIE_API_LISTEN / KNOCKKNOCKIE_ADMIN_LISTEN yourself. The third one is the
# web UI: publish it only behind the gate (see deploy/), and make an admin key with `knockknockie keys create`.
ENV KNOCKKNOCKIE_STATE_DIR=/data KNOCKKNOCKIE_LISTEN=:8080 KNOCKKNOCKIE_API_LISTEN=:8081 KNOCKKNOCKIE_ADMIN_LISTEN=:8082
EXPOSE 8080 8081 8082
VOLUME /data
# A server that works but started without something (a damaged keys.json set aside) stays healthy for Docker, so the proxy
# that depends on it keeps running; `knockknockie health` without the flag exits 1 for monitoring, and the notes are in its output.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/knockknockie", "health", "--allow-degraded"]
ENTRYPOINT ["/knockknockie"]
CMD ["serve"]
