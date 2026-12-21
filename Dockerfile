# Stage 1: Build embedded React SPA
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Build static Go binary (CGO_ENABLED=0)
FROM golang:1.27-alpine AS go-builder
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/cadence ./cmd/cadence

# Stage 3: Non-root Debian slim runtime (glibc + Node.js + git for headless agent CLIs)
FROM node:22-bookworm-slim
ARG INSTALL_CLIS=""

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates git curl tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && if [ -n "$INSTALL_CLIS" ]; then npm install -g --no-audit --no-fund $INSTALL_CLIS; fi \
    && groupadd --gid 10001 cadence \
    && useradd --uid 10001 --gid 10001 --create-home --shell /bin/sh cadence \
    && mkdir -p /data/repos /data/tools && chown -R cadence:cadence /data

COPY --from=go-builder /out/cadence /usr/local/bin/cadence

USER cadence
ENV CADENCE_DATA_DIR=/data
ENV CADENCE_AUTH_MODE=team
ENV CADENCE_COOKIE_SECURE=true
ENV CADENCE_TRUST_PROXY=true
ENV PORT=8080
EXPOSE 8080
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -sf http://127.0.0.1:${PORT:-8080}/api/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/cadence"]
CMD ["serve"]
