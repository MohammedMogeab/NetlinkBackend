.PHONY: help test cover vet lint check build clean db-up db-down migrate

help:
	@echo "NetLink backend"
	@echo ""
	@echo "  make test      run all tests"
	@echo "  make cover     tests with a coverage report"
	@echo "  make check     everything CI runs: vet + race + tests"
	@echo "  make build     build the binaries"
	@echo ""
	@echo "  make db-up     start PostgreSQL + TimescaleDB locally"
	@echo "  make migrate   apply the migrations"
	@echo "  make db-down   stop and delete the local database"

# ─── Tests ───────────────────────────────────────────────────────────────

# -p 1 runs one package at a time.
#
# The store and provisioning tests share one database and each truncates the
# tables it uses. Run in parallel, one package wipes the other's rows in the
# middle of a test. Integration tests against a shared database cannot run
# concurrently, and pretending otherwise produces failures that look random.
test:
	go test -p 1 ./...

cover:
	go test -p 1 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1
	go tool cover -html=coverage.out -o coverage.html
	@echo "Report: coverage.html"

vet:
	go vet ./...

# -race finds bugs where two things touch the same value at the same time.
# Those are the bugs that lose money quietly, so they run on every check.
check: vet
	go test -race -p 1 -count=1 ./...

build:
	go build -o bin/ ./cmd/...

clean:
	rm -rf bin coverage.out coverage.html

# ─── Local database ──────────────────────────────────────────────────────

db-up:
	docker run -d --name netlink-db \
		-e POSTGRES_PASSWORD=devonly \
		-e POSTGRES_DB=netlink \
		-p 5432:5432 \
		timescale/timescaledb:latest-pg17
	@echo "Waiting for PostgreSQL..."
	@until docker exec netlink-db pg_isready -U postgres >/dev/null 2>&1; do sleep 1; done
	@echo "Ready on localhost:5432"

migrate:
	@for f in migrations/*.sql; do \
		echo "→ $$f"; \
		docker exec -i netlink-db psql -U postgres -d netlink -v ON_ERROR_STOP=1 < $$f || exit 1; \
	done
	@echo "All migrations applied."

db-down:
	-docker rm -f netlink-db
