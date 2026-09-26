.PHONY: help test cover vet lint check build release clean clean-dist db-up db-down migrate

help:
	@echo "NetLink backend"
	@echo ""
	@echo "  make test      run all tests"
	@echo "  make cover     tests with a coverage report"
	@echo "  make check     everything CI runs: vet + race + tests"
	@echo "  make build     build the binaries"
	@echo "  make release   cross-compile netlinkctl for every platform"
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
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

# ─── Releasing netlinkctl ────────────────────────────────────────────────
#
# Only netlinkctl is released this way. The services ship as container images
# (deploy.yml); netlinkctl is the one binary that has to end up on a laptop that
# has never had Go installed, so it is the one that needs building for machines
# other than this one.
#
# VERSION comes from the git tag, so a binary can always be traced to a commit.
# `--dirty` is deliberate: a build from a tree with uncommitted changes says so
# in `netlinkctl -version`, instead of claiming to be the tag it is not.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  = -s -w -X main.version=$(VERSION)

# Delegated to the script, not implemented here.
#
# `make` is not installed on Windows, and this team develops on Windows — the
# first version of the publish script called `make release` and died with
# "make: command not found" on the one machine it had to work on. The build lives
# in a shell script so it runs with or without make, and this target calls it so
# there is exactly one implementation of what a release build is.
release:
	@bash deploy/publish-release.sh -build-only $(if $(VERSION),-version $(VERSION),)

# What the script produces, for anyone reading this file to find out.
#
#	dist/netlinkctl-{darwin,linux}-{amd64,arm64}
#	dist/netlinkctl-windows-amd64.exe
#	dist/SHA256SUMS  dist/VERSION  dist/install.sh  dist/install.ps1

clean-dist:
	rm -rf dist

clean: clean-dist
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
