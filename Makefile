.PHONY: up down test test-go test-frontend migrate generate vuln secrets audit test-api lint

COMPOSE := docker compose
SQLC_IMAGE := sqlc/sqlc:1.31.1
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.9.0
GITLEAKS_IMAGE := zricethezav/gitleaks:v8.30.1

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

# Go vulnerabilities in called code. Fails on any finding.
vuln:
	$(COMPOSE) --profile test run --rm --build --no-deps test-go go run $(GOVULNCHECK) ./...

# Secrets in the full git history. Fails on any finding. CI needs fetch-depth 0.
secrets:
	docker run --rm -v "$(CURDIR):/repo:ro" $(GITLEAKS_IMAGE) git --redact --verbose /repo

# npm advisories. Fails on high or critical.
audit:
	$(COMPOSE) --profile test run --rm --build test-frontend npm audit --audit-level=high

test-api:
	@echo "TODO: real Claude API tests (build tag). Not set up yet." >&2; exit 1

lint:
	@echo "TODO: lint tools not decided. Ask the owner." >&2; exit 1
