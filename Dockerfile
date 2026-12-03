# syntax=docker/dockerfile:1.7

ARG NODE_VERSION=24
ARG GO_VERSION=1.26

FROM node:${NODE_VERSION}-bookworm-slim AS web-builder
WORKDIR /workspace

# SKIP_WEB=1：宿主已构建好 dist/dist-ssr（且运行时会 bind mount 覆盖），镜像内不再重复构建。
ARG SKIP_WEB=0

ARG VITE_DATA_DRIVER=http
ARG VITE_API_BASE_URL=/api
ARG VITE_BUILD_VERSION=dev
ENV VITE_DATA_DRIVER=${VITE_DATA_DRIVER}
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL}
ENV VITE_BUILD_VERSION=${VITE_BUILD_VERSION}

# 先复制 workspace 依赖描述，利用 Docker layer cache 加速 npm ci。
COPY package.json package-lock.json ./
COPY apps/web/package.json apps/web/package.json
RUN if [ "$SKIP_WEB" = "1" ]; then mkdir -p apps/web/dist apps/web/dist-ssr; else npm ci; fi

# 构建客户端、SSR Worker 和同目录的文档转换脚本。
COPY apps/web apps/web
COPY apps/server/internal/service/scripts/*.mjs apps/server/internal/service/scripts/
RUN if [ "$SKIP_WEB" = "1" ]; then echo "SKIP_WEB=1：跳过镜像内前端构建"; else npm run build -w @bugodoc/web; fi

FROM golang:${GO_VERSION}-bookworm AS go-builder
WORKDIR /workspace/apps/server

# 先下载 Go 依赖，命中缓存后仅在源码变化时重新编译。
COPY apps/server/go.mod apps/server/go.sum ./
RUN go mod download

COPY apps/server ./

ARG TARGETOS=linux
ARG TARGETARCH=amd64
# github.com/chai2010/webp requires CGO; disable CGO will cause backend build failures.
RUN CGO_ENABLED=1 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /out/bugodoc-server ./cmd/server

FROM node:${NODE_VERSION}-bookworm-slim AS runtime
LABEL org.opencontainers.image.title="bugodoc"
WORKDIR /app

# 这些是镜像内置的兜底默认值，方便 `docker run` 直接启动。
# 实际部署时更推荐通过 docker-compose / Kubernetes / 环境变量覆盖，
# 尤其是 WEB_ORIGIN、数据库连接和 JWT_SECRET 这类环境相关配置。
ENV APP_ENV=production \
    APP_ADDR=:8080 \
    WEB_ORIGIN=http://localhost:8080 \
    WEB_DIST_DIR=/app/apps/web/dist \
    DB_DRIVER=sqlite \
    DB_DSN=file:/app/data/plaindoc.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL) \
    SSR_WORKER_ENABLED=true \
    SSR_WORKER_EXEC=node \
    SSR_WORKER_ENTRY=/app/apps/web/dist-ssr/worker-entry.js

# TLS 根证书用于访问云存储，PostgreSQL 客户端用于生成全量备份。
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates postgresql-client \
    && rm -rf /var/lib/apt/lists/*

COPY --from=go-builder /out/bugodoc-server /app/bugodoc-server
COPY --from=web-builder /workspace/apps/web/dist /app/apps/web/dist
COPY --from=web-builder /workspace/apps/web/dist-ssr /app/apps/web/dist-ssr

RUN mkdir -p /app/data /app/uploads \
    && chown -R node:node /app

USER node
EXPOSE 8080

CMD ["/app/bugodoc-server"]
