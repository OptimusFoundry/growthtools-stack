.PHONY: dev-up dev-down dev-run test-up test-down test \
       catalog-dry-run catalog-apply catalog-apply-prod

# =============================================================================
# LOCAL DEV STACK — run the local server against an isolated DB + Kafka.
# DB on host port 5432, Kafka on 9092. Compose lives at repo root since it
# also defines capture-worker.
# =============================================================================

dev-up:
	docker compose -f ../../docker-compose.yml up -d --wait db kafka
	docker compose -f ../../docker-compose.yml up flyway

dev-down:
	docker compose -f ../../docker-compose.yml down -v

# Start the server (go run ./cmd/dev) + Stripe webhook forwarder together via hivemind (Procfile).
# Install once: brew install hivemind.
dev-run:
	hivemind

# =============================================================================
# TEST STACK — run all tests against a separate isolated stack.
# Project name and host ports are per checkout (../../scripts/test-stack-env): the
# main checkout keeps DB 5433 / Kafka 9192, a linked worktree gets its own.
# docker-compose.test.local.yml swaps in kafka-native for local runs; CI uses cp-kafka.
# =============================================================================

test-up:
	set -e; eval "$$(../../scripts/test-stack-env --export)"; \
	docker compose -f docker-compose.test.yml -f docker-compose.test.local.yml up -d --wait db kafka; \
	docker compose -f docker-compose.test.yml -f docker-compose.test.local.yml up flyway

test-down:
	set -e; eval "$$(../../scripts/test-stack-env --export)"; \
	docker compose -f docker-compose.test.yml -f docker-compose.test.local.yml down -v

# Run unit + store + integration tests against the isolated test stack.
# Brings the stack up, sources env.test (single source of truth for DB
# creds, JWT secret, etc.), runs everything, tears it down. On failure the
# stack is left running so you can inspect it — clean up with `make test-down`.
test: test-up
	set -e; set -a; . ./env.test; eval "$$(../../scripts/test-stack-env --export)"; set +a; \
	go test -race -short ./... && \
	go test -race ./internal/infra/store/... && \
	go test -v -race -p 1 -tags=integration ./tests/...
	$(MAKE) test-down

# =============================================================================
# STRIPE CATALOG (operational — not part of local dev flow)
# =============================================================================

catalog-dry-run:
	go run ./cmd/catalog-sync --env=test --dry-run

catalog-apply:
	go run ./cmd/catalog-sync --env=test

# Requires caller to export prod DB_* and PAYMENTS_STRIPE_SECRET_KEY.
catalog-apply-prod:
	CONFIRM=prod go run ./cmd/catalog-sync --env=prod
