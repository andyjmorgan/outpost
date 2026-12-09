# The Outpost server (the relay, its API and the agent downloads) and the MCP service, in one
# small image. The web client is not in it: it ships in its own image (Dockerfile.web,
# AGENTS.md "Deploying the web client"), so building this runs no npm.
#
#   docker build --build-arg VERSION=v0.1.N .
#
# VERSION must be a published GitHub release: the agents the server ships under /download/ are
# that release's signed binaries, not built here (AGENTS.md "Releases").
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

# The host agent for every platform the release carries: its own binaries, with its SHA256SUMS
# and the signature over it, which installed agents check before they update. Every release has
# the four Linux and macOS agents; the Windows ones (outpost-host-windows-*.exe) are taken when
# the release lists them, so a release from before them still builds.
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
    fetch() { \
      curl -fsSL --retry 3 -o "$1" "$RELEASES/$VERSION/$1" || { \
        echo "error: cannot download $1 of release $VERSION from $RELEASES/$VERSION/: is $VERSION published, and signed?" >&2; exit 1; }; \
    }; \
    fetch SHA256SUMS; fetch SHA256SUMS.sig; \
    releasesign verify -version "$VERSION" -sums SHA256SUMS -sig SHA256SUMS.sig; \
    unix="outpost-host-linux-amd64 outpost-host-linux-arm64 outpost-host-darwin-amd64 outpost-host-darwin-arm64"; \
    windows=$(grep -oE ' outpost-host-windows-(amd64|arm64)\.exe$' SHA256SUMS | tr -d ' ' || true); \
    : > /tmp/agents.sums; \
    for f in $unix $windows; do \
      fetch "$f"; \
      grep " $f\$" SHA256SUMS >> /tmp/agents.sums || { echo "error: SHA256SUMS of $VERSION does not list $f" >&2; exit 1; }; \
    done; \
    sha256sum -c /tmp/agents.sums; \
    chmod 0755 outpost-host-*; \
    printf '%s\n' "$VERSION" > VERSION

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/outpost /outpost
COPY --from=build /out/outpost-mcp /outpost-mcp
# The agents GET /api/v1/agent/latest offers until a target version is set in the database; after
# that, the fallback when the target can't be fetched (AGENTS.md "Releases").
COPY --from=agents /downloads /downloads
ENV OUTPOST_ADDR=0.0.0.0:8080 OUTPOST_DOWNLOADS=/downloads
EXPOSE 8080
ENTRYPOINT ["/outpost"]
