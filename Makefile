BINARY      := proxypath
BUILD_DIR   := bin
CMD         := ./cmd/server
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -s -w -X main.version=$(VERSION)

.DEFAULT_GOAL := help
.PHONY: help build run dev migrate test test-race cover fmt vet tidy clean \
        docker-build docker-up docker-down docker-logs env secret

## help: показать список команд
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## //' | awk -F': ' '{printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

## build: собрать бинарник в bin/
build:
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY) $(CMD)
	@echo "собрано: $(BUILD_DIR)/$(BINARY)"

## run: собрать и запустить приложение
run: build
	$(BUILD_DIR)/$(BINARY)

## dev: запустить из исходников с подробными логами
dev:
	LOG_LEVEL=debug SESSION_COOKIE_SECURE=false go run $(CMD)

## migrate: применить миграции БД и выйти
migrate:
	go run $(CMD) -migrate

## test: прогнать тесты
test:
	go test ./...

## test-race: прогнать тесты с детектором гонок
test-race:
	go test -race ./...

## cover: отчёт о покрытии тестами
cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

## fmt: отформатировать код
fmt:
	gofmt -w .

## vet: статический анализ
vet:
	go vet ./...

## tidy: привести go.mod/go.sum в порядок
tidy:
	go mod tidy

## env: создать .env из .env.example
env:
	@test -f .env || (cp .env.example .env && echo "создан .env — не забудьте задать SESSION_SECRET и ADMIN_PASSWORD")

## secret: сгенерировать значение для SESSION_SECRET
secret:
	@openssl rand -hex 32

## clean: удалить артефакты сборки
clean:
	rm -rf $(BUILD_DIR) coverage.out

## docker-build: собрать образ
docker-build:
	docker build -t $(BINARY):$(VERSION) -t $(BINARY):latest .

## docker-up: запустить через docker compose
docker-up:
	docker compose up -d --build

## docker-down: остановить docker compose
docker-down:
	docker compose down

## docker-logs: логи контейнера
docker-logs:
	docker compose logs -f
