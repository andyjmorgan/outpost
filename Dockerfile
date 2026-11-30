# The Outpost server: the relay, its API and the web client, in one small image.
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

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/outpost /outpost
COPY --from=web /src/web/dist /web
ENV OUTPOST_ADDR=0.0.0.0:8080 OUTPOST_WEB=/web
EXPOSE 8080
ENTRYPOINT ["/outpost"]
