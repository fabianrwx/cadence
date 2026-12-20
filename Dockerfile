# Stage 1: Build embedded React SPA
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Build static Go binary (CGO_ENABLED=0)
FROM golang:1.27-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/cadence ./cmd/cadence

# Stage 3: Minimal non-root runtime image (control plane + git)
FROM alpine:3.21
RUN apk add --no-cache ca-certificates git tzdata \
    && adduser -D -u 10001 cadence \
    && mkdir -p /data && chown cadence:cadence /data

COPY --from=go-builder /out/cadence /usr/local/bin/cadence

USER cadence
ENV CADENCE_DATA_DIR=/data
ENV CADENCE_AUTH_MODE=team
ENV CADENCE_COOKIE_SECURE=true
ENV PORT=8080
EXPOSE 8080
VOLUME ["/data"]

ENTRYPOINT ["/usr/local/bin/cadence"]
CMD ["serve"]
