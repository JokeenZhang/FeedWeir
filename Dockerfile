# Stage 1: Build React PWA frontend
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /app/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN mkdir -p /app/internal/webui/dist && npm run build

# Stage 2: Build static Go binary
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder
ARG TARGETARCH
ARG FEEDWEIR_VERSION=dev
ARG FEEDWEIR_COMMIT=unknown
ARG FEEDWEIR_BUILD_TIME=
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web-builder /app/internal/webui/dist ./internal/webui/dist
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH:-amd64} go build -trimpath \
  -ldflags="-s -w -X github.com/feedweir/feedweir/internal/version.Version=${FEEDWEIR_VERSION} -X github.com/feedweir/feedweir/internal/version.Commit=${FEEDWEIR_COMMIT} -X github.com/feedweir/feedweir/internal/version.BuildTime=${FEEDWEIR_BUILD_TIME}" \
  -o /feedweir ./cmd/feedweir

# Stage 2.5: Built-in Mihomo (Clash Meta) core binary
FROM metacubex/mihomo:v1.19.35 AS mihomo-bin

# Stage 3: Minimal runtime image
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata wget \
  && mkdir -p /usr/local/share/feedweir/rules \
  && (wget -qT 15 -O /usr/local/share/feedweir/rules/geosite-cn.mrs https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo/geosite/cn.mrs || wget -qT 15 -O /usr/local/share/feedweir/rules/geosite-cn.mrs https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/cn.mrs || rm -f /usr/local/share/feedweir/rules/geosite-cn.mrs) \
  && (wget -qT 15 -O /usr/local/share/feedweir/rules/geoip-cn.mrs https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo/geoip/cn.mrs || wget -qT 15 -O /usr/local/share/feedweir/rules/geoip-cn.mrs https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geoip/cn.mrs || rm -f /usr/local/share/feedweir/rules/geoip-cn.mrs)
WORKDIR /app
COPY --from=go-builder /feedweir /usr/local/bin/feedweir
COPY --from=mihomo-bin /mihomo /usr/local/bin/mihomo

ENV FEEDWEIR_ADDR=:8080
ENV FEEDWEIR_IN_CONTAINER=true
ENV FEEDWEIR_DATA_DIR=/data
ENV FEEDWEIR_LOG_LEVEL=info
ENV FEEDWEIR_LOG_FORMAT=text
ENV FEEDWEIR_LOGS_DIR=/data/logs
ENV FEEDWEIR_LOG_MAX_SIZE_MB=10
ENV FEEDWEIR_LOG_MAX_FILES=5
ENV GOMEMLIMIT=128MiB
ENV GOGC=40
# MUST NOT pre-create /storage or declare VOLUME ["/storage"];
# /storage is auto-detected at runtime only when explicitly mounted.
VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget --no-proxy -qO- http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["/usr/local/bin/feedweir"]
