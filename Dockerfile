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

# Stage 3: Non-root Debian slim runtime (glibc + Node.js + git + build-essential + mise)
FROM node:22-bookworm-slim
ARG INSTALL_CLIS=""
ARG INSTALL_TOOLCHAINS=""

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        git \
        curl \
        tzdata \
        build-essential \
        xz-utils \
        gpg \
    && install -dm 755 /etc/apt/keyrings \
    && curl -fsSL https://mise.jdx.dev/gpg-key.pub | gpg --dearmor -o /etc/apt/keyrings/mise-archive-keyring.gpg \
    && echo "deb [signed-by=/etc/apt/keyrings/mise-archive-keyring.gpg] https://mise.jdx.dev/deb stable main" > /etc/apt/sources.list.d/mise.list \
    && apt-get update \
    && apt-get install -y --no-install-recommends mise \
    && rm -rf /var/lib/apt/lists/* \
    && if [ -n "$INSTALL_CLIS" ]; then npm install -g --no-audit --no-fund $INSTALL_CLIS; fi \
    && if [ -n "$INSTALL_TOOLCHAINS" ]; then \
        mkdir -p /opt/cadence/mise/config /opt/cadence/mise/state /opt/cadence/mise/cache \
        && MISE_YES=1 MISE_DATA_DIR=/opt/cadence/mise MISE_CONFIG_DIR=/opt/cadence/mise/config MISE_STATE_DIR=/opt/cadence/mise/state MISE_CACHE_DIR=/opt/cadence/mise/cache mise install $INSTALL_TOOLCHAINS \
        && find /opt/cadence/mise/installs -mindepth 3 -maxdepth 5 -type f -executable -path '*/bin/*' -exec ln -sf {} /usr/local/bin/ \; \
        && rm -rf /opt/cadence/mise/cache; \
    fi \
    && groupadd --gid 10001 cadence \
    && useradd --uid 10001 --gid 10001 --create-home --shell /bin/sh cadence \
    && mkdir -p \
        /data/repos \
        /data/tools \
        /data/mise/config \
        /data/mise/state \
        /data/mise/shims \
        /data/go \
        /data/cache/mise \
        /data/cache/go-build \
        /data/cache/go-mod \
        /data/cache/cargo \
        /data/cache/rustup \
        /data/cache/uv \
        /data/cache/npm \
    && chown -R cadence:cadence /data

COPY --from=go-builder /out/cadence /usr/local/bin/cadence
COPY --chmod=0755 docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

# Entrypoint fixes fresh /data volume ownership if booted as root, then drops
# privileges to non-root user cadence (10001:10001) via setpriv before exec'ing
# Cadence. Also runs directly when started as --user 10001:10001 (runAsNonRoot).
ENV CADENCE_DATA_DIR=/data
ENV CADENCE_AUTH_MODE=team
ENV CADENCE_COOKIE_SECURE=true
ENV CADENCE_TRUST_PROXY=true
ENV MISE_DATA_DIR=/data/mise
ENV MISE_CONFIG_DIR=/data/mise/config
ENV MISE_STATE_DIR=/data/mise/state
ENV MISE_CACHE_DIR=/data/cache/mise
ENV MISE_YES=1
ENV GOPATH=/data/go
ENV GOCACHE=/data/cache/go-build
ENV GOMODCACHE=/data/cache/go-mod
ENV CARGO_HOME=/data/cache/cargo
ENV RUSTUP_HOME=/data/cache/rustup
ENV UV_CACHE_DIR=/data/cache/uv
ENV npm_config_cache=/data/cache/npm
ENV PATH="/data/mise/shims:/data/tools/node_modules/.bin:/data/go/bin:${PATH}"
ENV PORT=8080
EXPOSE 8080
# Mount persistent storage at /data via your container runtime or compose file.

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -sf http://127.0.0.1:${PORT:-8080}/api/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["serve"]
