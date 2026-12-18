# Nexus — единая точка входа для локальной разработки.
# `make check` — единая проверка кода, одинаковая на машинах всех разработчиков.

BACKEND_DIR          := backend
GOLANGCI_LINT_VERSION := v2.15.0
GOLANGCI_LINT        := $(CURDIR)/$(BACKEND_DIR)/bin/golangci-lint
COMPOSE              ?= docker compose
COMPOSE_FILE         := deploy/docker-compose.yml

.DEFAULT_GOAL := help
.PHONY: help up down run migrate-up migrate-down migrate-status test vet build fmt lint check tools

help: ## Показать список целей
	@awk 'BEGIN {FS = ":.*##"} /^[a-zA-Z_-]+:.*##/ {printf "  \033[36m%-8s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

up: ## Поднять PostgreSQL и Redis для локальной разработки
	@test -f $(COMPOSE_FILE) || { echo "missing $(COMPOSE_FILE)"; exit 1; }
	$(COMPOSE) -f "$(COMPOSE_FILE)" up -d postgres redis

down: ## Остановить окружение (docker compose down)
	@test -f $(COMPOSE_FILE) || { echo "missing $(COMPOSE_FILE)"; exit 1; }
	$(COMPOSE) -f "$(COMPOSE_FILE)" down

run: ## Запустить сервер локально
	cd $(BACKEND_DIR) && go run ./cmd/server

migrate-up: ## Применить ожидающие миграции из DATABASE_URL
	cd $(BACKEND_DIR) && go run ./cmd/migrate up

migrate-down: ## Откатить последнюю миграцию из DATABASE_URL
	cd $(BACKEND_DIR) && go run ./cmd/migrate down

migrate-status: ## Показать статус миграций из DATABASE_URL
	cd $(BACKEND_DIR) && go run ./cmd/migrate status

test: ## Тесты с race-детектором
	cd $(BACKEND_DIR) && go test -v -race -count=1 ./...

vet: ## go vet
	cd $(BACKEND_DIR) && go vet ./...

build: ## собираем
	cd $(BACKEND_DIR) && go build ./...

fmt: tools ## Отформатировать код (gofumpt + goimports)
	cd $(BACKEND_DIR) && "$(GOLANGCI_LINT)" fmt ./...

lint: tools ## golangci-lint
	cd $(BACKEND_DIR) && "$(GOLANGCI_LINT)" run ./...

check: build vet lint test ## Всё, что проверяет CI: build -> vet -> lint -> test -race

tools: ## Установить golangci-lint нужной версии в backend/bin
	@"$(GOLANGCI_LINT)" version 2>/dev/null | grep -q "version $(GOLANGCI_LINT_VERSION:v%=%) " || { \
		echo "installing golangci-lint $(GOLANGCI_LINT_VERSION)"; \
		cd $(BACKEND_DIR) && GOBIN="$(CURDIR)/$(BACKEND_DIR)/bin" go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION); \
	}

.PHONY: smoke-health
smoke-health: ## Проверить /livez и /readyz работающего сервера
	@sh scripts/smoke-health.sh
