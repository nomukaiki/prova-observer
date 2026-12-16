# syntax=docker/dockerfile:1
# One Dockerfile, one image per service: build with --target api|mcp|worker|migrate|seed|cli.
# The api image embeds the web UI.
FROM node:22-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY gen/go ./gen/go
COPY pkg ./pkg
COPY cmd ./cmd
COPY web/embed.go ./web/embed.go
COPY --from=web /web/dist ./web/dist
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/nomukaiki/prova-observer/pkg/buildinfo.Version=${VERSION}" -o /out/ ./cmd/...

FROM gcr.io/distroless/static-debian12:nonroot AS base
USER nonroot:nonroot

FROM base AS api
COPY --from=build /out/api /api
EXPOSE 8080
ENTRYPOINT ["/api"]

# Static ffmpeg for view_evidence's video frames (engine ADR 0042); it runs in distroless.
FROM mwader/static-ffmpeg:9.1@sha256:dd09509d8c2152bfa601c8c20e3dd166bde906d37951b9f7e8bbd922267f5ac9 AS ffmpeg

FROM base AS mcp
COPY --from=build /out/mcp /mcp
COPY --from=ffmpeg /ffmpeg /usr/local/bin/ffmpeg
ENV PROVA_FFMPEG=/usr/local/bin/ffmpeg
EXPOSE 8081
ENTRYPOINT ["/mcp"]

FROM base AS worker
COPY --from=build /out/worker /worker
ENTRYPOINT ["/worker"]

FROM base AS migrate
COPY --from=build /out/migrate /migrate
ENTRYPOINT ["/migrate"]

FROM base AS seed
COPY --from=build /out/seed /seed
ENTRYPOINT ["/seed"]

FROM base AS cli
COPY --from=build /out/prova /prova
ENTRYPOINT ["/prova"]
