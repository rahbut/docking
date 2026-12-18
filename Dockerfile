# syntax=docker/dockerfile:1

############################################
# Stage 1: Build Svelte 5 + Tailwind v4 SPA
############################################
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

############################################
# Stage 2: Build static Go binary (with embedded SPA)
############################################
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed.go ./web/embed.go
COPY --from=web-builder /src/web/dist ./web/dist

ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
ARG BUILD_TIME=dev
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags="-s -w -X main.Version=${VERSION} -X main.BuildTime=${BUILD_TIME}" \
    -o /out/docking ./cmd/docking

############################################
# Stage 3: Docker CLI & Compose plugin source
############################################
FROM docker:29-cli AS docker-cli

############################################
# Stage 4: Minimal Runtime Image
############################################
FROM gcr.io/distroless/static-debian13 AS release

COPY --from=docker-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker-cli /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/lib/docker/cli-plugins/docker-compose
COPY --from=go-builder /out/docking /app/docking

WORKDIR /app

ENV DOCKING_IS_CONTAINER=1
ENV DOCKING_PORT=5002
ENV DOCKING_DATA_DIR=/app/data

VOLUME ["/app/data"]
EXPOSE 5002

HEALTHCHECK --interval=60s --timeout=20s --start-period=30s --retries=3 \
    CMD ["/app/docking", "healthcheck"]

CMD ["/app/docking"]
