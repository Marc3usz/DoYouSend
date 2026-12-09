SHELL := /bin/bash
.DEFAULT_GOAL := help
COMPOSE := docker compose

.PHONY: help doctor install start stop admin up down logs migrate db-reset seed create-admin import-notion dev-api dev-web build test test-integration check fmt lint-go lint-web

help: ## Lista dostepnych komend
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

doctor: ## Sprawdza wymagane narzedzia
	@bash scripts/doctor.sh

install: frontend/node_modules ## Instaluje zaleznosci frontendu (npm ci)

frontend/node_modules: frontend/package-lock.json
	cd frontend && npm ci
	@touch frontend/node_modules

start: ## Cala aplikacja w Dockerze: baza, migracje, API, UI i Mailpit
	$(COMPOSE) up -d --build --wait
	@echo "Aplikacja:  http://localhost:$${WEB_PORT:-3000}"
	@echo "Mailpit UI: http://localhost:8025"
	@echo "Pierwsze konto: make admin EMAIL=admin@example.test NAME=\"Imie Nazwisko\""

stop: ## Zatrzymuje cala aplikacje (dane w bazie zostaja)
	$(COMPOSE) down

admin: ## Administrator w aplikacji z `make start`: make admin EMAIL=admin@example.test NAME="Imie Nazwisko"
	$(COMPOSE) exec api create-admin -email "$(EMAIL)" -name "$(NAME)"

up: ## Tylko Postgres + Mailpit, do pracy nad kodem (make dev-api, make dev-web)
	$(COMPOSE) up -d --wait db mailpit
	@echo "Mailpit UI: http://localhost:8025"

down: ## Zatrzymuje kontenery
	$(COMPOSE) down

logs: ## Logi kontenerow
	$(COMPOSE) logs -f

migrate: ## Stosuje migracje SQL z backend/migrations
	@bash scripts/migrate.sh

db-reset: ## Czysci baze z `make up`/`make start` i stosuje migracje od zera: make db-reset RESET=tak
	@if [ "$(RESET)" != "tak" ]; then \
		echo "To usuwa WSZYSTKIE dane z lokalnej bazy. Potwierdz: make db-reset RESET=tak"; \
		exit 1; \
	fi
	$(COMPOSE) exec -T db psql -v ON_ERROR_STOP=1 -U doyousend -d doyousend \
		-c "DROP SCHEMA public CASCADE; CREATE SCHEMA public AUTHORIZATION doyousend;"
	@bash scripts/migrate.sh

seed: ## Wgrywa fikcyjne dane demonstracyjne
	@bash scripts/seed.sh

create-admin: ## Pierwszy administrator albo nowe haslo: make create-admin EMAIL=admin@example.test NAME="Imie Nazwisko"
	cd backend && go run ./cmd/create-admin -email "$(EMAIL)" -name "$(NAME)"

import-notion: ## Odbiorcy z bazy Notion (ADR-0017): sam raport; make import-notion ARGS=-apply zapisuje
	cd backend && go run ./cmd/import-notion $(ARGS)

dev-api: ## API na :8080
	cd backend && go run ./cmd/api

dev-web: frontend/node_modules ## UI na :5173
	cd frontend && npm run dev

build: ## Buduje backend i frontend
	cd backend && go build -o bin/api ./cmd/api
	cd frontend && npm run build

test: ## Testy backendu i frontendu
	cd backend && go test ./...
	cd frontend && npm run test

# TEST_DATABASE_URL: ze srodowiska, a gdy go tam nie ma - z .env (go test sam nie czyta .env,
# a bez adresu bazy dbtest pomija kazdy test).
test-integration: ## Testy backendu na Postgresie (TEST_DATABASE_URL ze srodowiska albo z .env; wymaga make up)
	@url="$${TEST_DATABASE_URL:-$$(sed -n 's/^TEST_DATABASE_URL=//p' .env 2>/dev/null | tail -n 1 | tr -d '\r"')}"; \
	if [ -z "$$url" ]; then \
		echo "Brak TEST_DATABASE_URL: ustaw zmienna albo wpisz ja do .env (zob. .env.example)"; \
		exit 1; \
	fi; \
	cd backend && TEST_DATABASE_URL="$$url" go test -tags integration -count=1 ./...

check: lint-go lint-web ## Kontrole jak w CI: gofmt, go vet, golangci-lint (gdy zainstalowany), svelte-check, prettier, eslint

lint-go:
	@cd backend && files="$$(gofmt -l .)"; \
	if [ -n "$$files" ]; then \
		echo "$$files"; \
		echo "Niesformatowane pliki - uruchom make fmt"; \
		exit 1; \
	fi
	cd backend && go vet ./...
	cd backend && (command -v golangci-lint >/dev/null && golangci-lint run || echo "golangci-lint niezainstalowany - pomijam")

lint-web:
	cd frontend && npm run check && npm run lint

fmt: ## Formatowanie kodu
	cd backend && gofmt -w .
	cd frontend && npm run format
