.PHONY: up down test test-go test-frontend migrate generate test-api lint

COMPOSE := docker compose
SQLC_IMAGE := sqlc/sqlc:1.31.1

up:
	$(COMPOSE) up --build

down:
	$(COMPOSE) down

# Unit tests + PostgreSQL tests (campaign_test database) + frontend tests. All in Docker.
test: test-go test-frontend

test-go:
	$(COMPOSE) --profile test run --rm --build test-go

test-frontend:
	$(COMPOSE) --profile test run --rm --build test-frontend

migrate:
	$(COMPOSE) run --rm --build migrate

# sqlc fails while db/queries/ has no .sql file.
generate:
	docker run --rm -v "$(CURDIR)/backend:/src" -w /src/db $(SQLC_IMAGE) generate

test-api:
	@echo "TODO: real Claude API tests (build tag). Not set up yet." >&2; exit 1

lint:
	@echo "TODO: lint tools not decided. Ask the owner." >&2; exit 1
