POSTGRES_CONTAINER ?= ride-home-router-postgres
POSTGRES_PORT ?= 5434
LOCAL_DATABASE_URL := postgres://postgres:postgres@localhost:$(POSTGRES_PORT)/ride_home_router?sslmode=disable
LOCAL_TEST_DATABASE_URL := postgres://postgres:postgres@localhost:$(POSTGRES_PORT)/ride_home_router_test?sslmode=disable
INHERITED_DATABASE_URL := $(if $(filter environment command line,$(origin DATABASE_URL)),$(DATABASE_URL))
DATABASE_URL ?= $(LOCAL_DATABASE_URL)
TEST_DATABASE_URL ?= $(LOCAL_TEST_DATABASE_URL)
export DATABASE_URL TEST_DATABASE_URL

.PHONY: help check check-unit check-branch check-release lint verify vulncheck vet test test-unit test-verification-tools eval tla verification-mutations release build serve clean postgres-up postgres-down psql migrate migrate-version migrate-down migrate-create

help:
	@echo "Ride Home Router"
	@echo ""
	@echo "  make dev           Start this worktree's populated local environment"
	@echo "  make dev-status    Show local login URLs and logs"
	@echo "  make dev-stop      Stop this worktree's environment, preserving data"
	@echo "  make dev-reset     Recreate only this worktree's local data"
	@echo "  make serve         Migrate, then run the server on 127.0.0.1:$${PORT:-8080}"
	@echo "  make build         Build bin/ride-home-router and bin/migrate (CGO_ENABLED=0)"
	@echo "  make migrate       Apply pending migrations to DATABASE_URL"
	@echo "  make migrate-version Show DATABASE_URL migration version and dirty state"
	@echo "  make migrate-down CONFIRM=yes Roll back one migration on the fixed local database"
	@echo "  make migrate-create name=add_field Create paired timestamped SQL files"
	@echo "  make check         PR: lint, modules, vet, build, unit tests and TLA+ drift"
	@echo "  make check-release Before updating main: full race/browser/DB suite, vulnerability scan, eval, TLC and mutations"
	@echo "  make tla           Model-check the TLA+ specs in verification/tla (needs Java 11+)"
	@echo "  make postgres-up   Start the local podman Postgres (port $(POSTGRES_PORT))"
	@echo "  make postgres-down Remove the local podman Postgres"
	@echo "  make psql          Open psql on the local Postgres"
	@echo "  make clean         Remove build artifacts"
	@echo "  make release       Tag origin/main and publish a release (LEVEL=minor|major, DRY_RUN=1)"

check: lint verify vet build
	scripts/tla.sh --drift-only
	python3 -m unittest discover -s scripts -p 'tla_gate_test.py' -k test_drift_only
	BROWSER_TEST_BINARY= node --test web/static/js/*.test.js
	TEST_DATABASE_URL= BROWSER_TEST_BINARY= PLANNER_EVAL= go test -race ./...

check-unit: lint verify vulncheck vet test-unit

check-branch check-release:
	@test -n "$(filter environment command line,$(origin TEST_DATABASE_URL))" && test -n "$$TEST_DATABASE_URL" || { echo "TEST_DATABASE_URL must name a local test Postgres database" >&2; exit 1; }
	@test -n "$$BROWSER_TEST_BINARY" && test -x "$$BROWSER_TEST_BINARY" || { echo "BROWSER_TEST_BINARY must name an executable Chrome or Chromium" >&2; exit 1; }
	python3 scripts/verification_context.py $(MAKE) -j1 lint verify vulncheck vet build test eval tla verification-mutations

lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(shell cat .golangci-lint-version) run --allow-parallel-runners ./...

verify:
	go mod tidy -diff
	go mod verify

vulncheck:
	scripts/govulncheck.sh

vet:
	go vet ./...

test: test-verification-tools
	node --test web/static/js/*.test.js
	python3 scripts/test_go.py

test-unit: test-verification-tools
	node --test web/static/js/*.test.js
	TEST_DATABASE_URL= go test -race -count=1 ./...

test-verification-tools:
	python3 -m unittest discover -s scripts -p '*_test.py'

verification-mutations:
	python3 scripts/verification_mutations.py

eval:
	@mkdir -p _scratch
	PLANNER_EVAL=1 PLANNER_EVAL_REPORT=$(CURDIR)/_scratch/planner-eval-report.md go test -count=1 ./internal/routing/planeval -run TestPlannerEvaluation -v -timeout 45m

tla:
	scripts/tla.sh

release:
	scripts/release.sh $(LEVEL) $(if $(DRY_RUN),--dry-run)

build:
	@mkdir -p bin
	@rm -f bin/ride-home-router bin/migrate
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/ride-home-router ./cmd/server
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/migrate ./cmd/migrate

serve: migrate
	go run ./cmd/server

migrate:
	go run ./cmd/migrate

migrate-version:
	go run ./cmd/migrate version

migrate-down: override DATABASE_URL := $(LOCAL_DATABASE_URL)
migrate-down: export REQUESTED_DATABASE_URL := $(INHERITED_DATABASE_URL)
migrate-down:
	@if [ "$(CONFIRM)" != "yes" ]; then \
		echo "Refusing destructive target. Re-run with CONFIRM=yes"; \
		exit 1; \
	fi
	@if [ -n "$$REQUESTED_DATABASE_URL" ] && [ "$$REQUESTED_DATABASE_URL" != "$$DATABASE_URL" ]; then \
		echo "Refusing destructive target because inherited DATABASE_URL is not the fixed local database"; \
		exit 1; \
	fi
	go run ./cmd/migrate down --confirm

migrate-create: export MIGRATION_NAME := $(name)
migrate-create:
	@set -eu; \
	if [ -z "$$MIGRATION_NAME" ]; then \
		echo "name is required, e.g. make migrate-create name=add_field"; \
		exit 1; \
	fi; \
	version=$$(date -u +%Y%m%d%H%M%S); \
		slug=$$(printf '%s' "$$MIGRATION_NAME" | tr '[:upper:] -' '[:lower:]__' | sed 's/[^a-z0-9_]/_/g; s/__*/_/g; s/^_//; s/_$$//'); \
		if [ -z "$$slug" ]; then echo "name must contain a letter or number"; exit 1; fi; \
		up="migrations/$${version}_$${slug}.up.sql"; \
		down="migrations/$${version}_$${slug}.down.sql"; \
		lock="migrations/.$${version}.lock"; \
		if ! mkdir "$$lock"; then echo "migration creation already owns timestamp $$version"; exit 1; fi; \
		cleanup() { \
			status=$$?; \
			trap - 0 1 2 15; \
			if [ "$$status" -ne 0 ]; then \
				if [ -e "$$up" ] && [ "$$up" -ef "$$lock/up.owner" ]; then rm -f "$$up"; fi; \
				if [ -e "$$down" ] && [ "$$down" -ef "$$lock/down.owner" ]; then rm -f "$$down"; fi; \
			fi; \
			rm -f "$$lock/up.sql" "$$lock/down.sql" "$$lock/up.owner" "$$lock/down.owner"; \
			if ! rmdir "$$lock"; then status=1; fi; \
			exit "$$status"; \
		}; \
		trap cleanup 0; \
		trap 'exit 1' 1 2 15; \
		set -- migrations/$${version}_*.sql; \
		if [ -e "$$1" ]; then echo "migration already exists for timestamp $$version"; exit 1; fi; \
		printf '%s\n' '-- Write migration here.' > "$$lock/up.sql"; \
		printf '%s\n' '-- ride-home-router: down migration disabled' > "$$lock/down.sql"; \
		ln "$$lock/up.sql" "$$lock/up.owner"; \
		ln "$$lock/down.sql" "$$lock/down.owner"; \
		mv "$$lock/up.sql" "$$up"; \
		mv "$$lock/down.sql" "$$down"; \
		printf '%s\n%s\n' "$$up" "$$down"

clean:
	rm -rf bin coverage.out

postgres-up:
	podman run -d --name $(POSTGRES_CONTAINER) -p 127.0.0.1:$(POSTGRES_PORT):5432 \
		-e POSTGRES_USER=postgres -e POSTGRES_PASSWORD=postgres -e POSTGRES_DB=ride_home_router \
		docker.io/library/postgres:19
	@for i in $$(seq 1 30); do podman exec $(POSTGRES_CONTAINER) pg_isready -U postgres >/dev/null 2>&1 && break; sleep 1; done
	podman exec $(POSTGRES_CONTAINER) psql -U postgres -c 'CREATE DATABASE ride_home_router_test'

postgres-down:
	podman rm -f $(POSTGRES_CONTAINER)

psql:
	podman exec -it $(POSTGRES_CONTAINER) psql -U postgres -d ride_home_router

.PHONY: dev dev-status dev-stop dev-reset
dev:
	go run ./tools/dev/launcher start

dev-status:
	go run ./tools/dev/launcher status

dev-stop:
	go run ./tools/dev/launcher stop

dev-reset:
	go run ./tools/dev/launcher reset
