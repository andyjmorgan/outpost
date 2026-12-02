# The Outpost server (the relay, its API and the web client) and the MCP service, in one small image.
#
#   docker build --build-arg VERSION=v0.1.N .
#
# VERSION must be a published GitHub release: the agents the server ships under /download/ are
# that release's signed binaries, not built here (docs/releases.md).
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
# The generated wire types the web client type-checks against (@wire/hostWire).
COPY wire/gen/ts/ /src/wire/gen/ts/
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/outpost ./cmd/outpost
# The MCP service ships in the same image and runs as its own deployment (command: /outpost-mcp).
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/outpost-mcp ./cmd/outpost-mcp
RUN CGO_ENABLED=0 go build -o /out/releasesign ./internal/tools/releasesign

# The host agent for every platform the install script offers: the release's own binaries, with
# its SHA256SUMS and the signature over it, which installed agents check before they update.
FROM alpine:3.22 AS agents
RUN apk add --no-cache curl
COPY --from=build /out/releasesign /usr/local/bin/releasesign
ARG VERSION=dev
ARG RELEASES=https://github.com/andyjmorgan/outpost/releases/download
WORKDIR /downloads
RUN set -eu; \
    case "$VERSION" in v[0-9]*.[0-9]*.[0-9]*) ;; \
      *) echo "error: build with --build-arg VERSION=v0.1.N, a published release (got '$VERSION')" >&2; exit 1 ;; \
    esac; \
    for f in SHA256SUMS SHA256SUMS.sig outpost-host-linux-amd64 outpost-host-linux-arm64 outpost-host-darwin-amd64 outpost-host-darwin-arm64; do \
      curl -fsSL --retry 3 -o "$f" "$RELEASES/$VERSION/$f" || { \
        echo "error: cannot download $f of release $VERSION from $RELEASES/$VERSION/: is $VERSION published, and signed?" >&2; exit 1; }; \
    done; \
    releasesign verify -version "$VERSION" -sums SHA256SUMS -sig SHA256SUMS.sig; \
    grep ' outpost-host-' SHA256SUMS > /tmp/agents.sums; \
    test "$(wc -l < /tmp/agents.sums)" -eq 4 || { echo "error: SHA256SUMS of $VERSION does not list the four agents" >&2; exit 1; }; \
    sha256sum -c /tmp/agents.sums; \
    chmod 0755 outpost-host-*; \
    printf '%s\n' "$VERSION" > VERSION

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/outpost /outpost
COPY --from=build /out/outpost-mcp /outpost-mcp
# What GET /api/v1/agent/latest reports: installed agents update to this version (docs/releases.md).
COPY --from=agents /downloads /downloads
COPY --from=web /src/web/dist /web
ENV OUTPOST_ADDR=0.0.0.0:8080 OUTPOST_WEB=/web OUTPOST_DOWNLOADS=/downloads
EXPOSE 8080
ENTRYPOINT ["/outpost"]
