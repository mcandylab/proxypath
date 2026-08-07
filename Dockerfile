# ---------- Сборка ----------
FROM golang:1.26-alpine AS builder

WORKDIR /src

# Слой с зависимостями кэшируется отдельно от исходников.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=docker
# CGO не нужен: SQLite-драйвер (modernc.org/sqlite) написан на чистом Go,
# поэтому получается статический бинарник.
RUN CGO_ENABLED=0 GOOS=linux go build \
        -trimpath \
        -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/proxypath ./cmd/server

# ---------- Рантайм ----------
FROM alpine:3.21

# ca-certificates нужны для проксирования на https-upstream'ы,
# tzdata — для корректного локального времени в логах и интерфейсе.
RUN apk add --no-cache ca-certificates tzdata wget && \
    addgroup -g 10001 -S app && \
    adduser -u 10001 -S app -G app

WORKDIR /app

COPY --from=builder /out/proxypath /app/proxypath

# Каталог данных создаётся с нужным владельцем: named volume Docker
# унаследует эти права при первом монтировании.
RUN mkdir -p /app/data && chown -R app:app /app

USER app:app

ENV HOST=0.0.0.0 \
    PORT=8080 \
    DATABASE_PATH=/app/data/data.db \
    LOG_FORMAT=json

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget --quiet --spider --tries=1 http://127.0.0.1:8080/health || exit 1

ENTRYPOINT ["/app/proxypath"]
