.PHONY: up down test test-go test-race test-frontend migrate generate vuln secrets audit test-api measure lint lint-go lint-frontend

COMPOSE := docker compose
SQLC_IMAGE := sqlc/sqlc:1.31.1
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.9.0
# Pinned. Release date 2026-10-16 (14-day rule). Config: backend/.golangci.yml.
GOLANGCI_LINT := github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
GITLEAKS_IMAGE := zricethezav/gitleaks:v8.30.1

up:
	$(COMPOSE) up --build

down:
	$(COMPOSE) down

# Unit tests + PostgreSQL tests (campaign_test database) + frontend tests. All in Docker.
test: test-go test-frontend

test-go:
	$(COMPOSE) --profile test run --rm --build test-go

# Race detector on internal/delivery and tests/integration. Needs CGO, so it runs in a Debian image.
test-race:
	$(COMPOSE) --profile test run --rm --build test-race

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

# Real Claude API tests (build tag apitest). Needs ANTHROPIC_API_KEY in your shell. Spends tokens.
# Segment schema test and content text_delta stream test (D-03, D-05).
test-api:
	@test -n "$$ANTHROPIC_API_KEY" || { echo "ANTHROPIC_API_KEY is not set" >&2; exit 1; }
	$(COMPOSE) --profile test run --rm --build --no-deps -e ANTHROPIC_API_KEY test-go go test -tags apitest -count=1 -v -run API ./internal/llm/...

# Throughput of one channel against the mock provider with a 1 s delay, pool 32 and 128 (D-08). It only logs.
measure:
	$(COMPOSE) --profile test run --rm --build --no-deps test-go go test -tags measure -count=1 -v -run Measure ./tests/integration/...

# Go: golangci-lint (staticcheck, errcheck, unused, ineffassign, gosec). Frontend: vue-tsc only.
lint: lint-go lint-frontend

lint-go:
	$(COMPOSE) --profile test run --rm --build --no-deps test-go go run $(GOLANGCI_LINT) run ./...

lint-frontend:
	$(COMPOSE) --profile test run --rm --build test-frontend sh -c "npm run type-check && npm run build-only"
