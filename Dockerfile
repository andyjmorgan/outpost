# The Outpost server (the relay, its API and the web client) and the MCP service, in one small image.
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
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
# The host agent for every platform the install script offers.
RUN for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do \
      GOOS=${t%/*} GOARCH=${t#*/} CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/downloads/outpost-host-${t%/*}-${t#*/} ./cmd/outpost-host || exit 1; \
    done
# What GET /api/v1/agent/latest reports: installed agents update to this version (docs/releases.md).
RUN printf '%s\n' "${VERSION}" > /out/downloads/VERSION && cd /out/downloads && sha256sum outpost-host-* > SHA256SUMS

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/outpost /outpost
COPY --from=build /out/outpost-mcp /outpost-mcp
COPY --from=build /out/downloads /downloads
COPY --from=web /src/web/dist /web
ENV OUTPOST_ADDR=0.0.0.0:8080 OUTPOST_WEB=/web OUTPOST_DOWNLOADS=/downloads
EXPOSE 8080
ENTRYPOINT ["/outpost"]
