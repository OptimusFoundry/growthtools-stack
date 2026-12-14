# Configuration, Build & Deployment

## Environment Variables

Required variables (loaded from `env.local` in development):

```bash
# Database
DB_HOST=
DB_PORT=
DB_USERNAME=
DB_PASSWORD=
DB_NAME=

# Authentication
JWT_SECRET=
GOOGLE_CLIENT_ID=
GOOGLE_CLIENT_SECRET=
GOOGLE_REDIRECT_URI=

# Services
STRIPE_SECRET_KEY=
STRIPE_WEBHOOK_SECRET=
RESEND_API_KEY=
GOOGLE_AI_API_KEY=

# Kafka (Event Streaming)
KAFKA_BROKERS=                         # Comma-separated (e.g., localhost:9092)
KAFKA_TOPIC=webhook-events             # Defaults to 'webhook-events'
KAFKA_CONSUMER_GROUP=webhook-consumers # Defaults to 'webhook-consumers'

# Application
WEBAPP_URI=
SERVER_PORT=
DEFAULT_EMAIL_SENDER_ADDRESS=
```

Optional database pool variables. The handler pool serves the HTTP requests of core. The worker pool is read but not used yet:

```bash
DB_HANDLER_POOL_MAX=                   # Defaults to 25
DB_HANDLER_POOL_IDLE=                  # Defaults to 5; must not exceed the max
DB_WORKER_POOL_MAX=                    # Defaults to 25
DB_WORKER_POOL_IDLE=                   # Defaults to 5
```

Optional observability variables. Tracing stays off until `OTEL_EXPORTER_OTLP_ENDPOINT` is set, and error reports to Sentry stay off until `SENTRY_DSN_BACKEND` is set:

```bash
OTEL_EXPORTER_OTLP_ENDPOINT=           # Empty: no trace export
OTEL_SERVICE_NAME=                     # Defaults to 'base-server'
SENTRY_DSN_BACKEND=                    # Empty: no Sentry reports
OTEL_METRIC_EXPORT_INTERVAL=           # Defaults to '30s'
OPS_GAUGE_INTERVAL=                    # Defaults to '30s'
```

## Environment Check

```go
if os.Getenv("GO_ENV") != "production" {
    err := godotenv.Load("env.local")
    // handle err
}
```

## Build Commands

```bash
go build -o bin/ ./cmd/api ./cmd/workers ./cmd/dev   # Local binaries
go run ./cmd/dev                                     # Run locally (roles api and workers)
go build ./...               # Verify all packages compile
go test -race -short ./...   # Fast check before pushing
```

The image holds `api`, `workers` and `dev` in `./bin/`. Its default command is `./bin/api`. Production runs two ECS services from the same image:

| ECS service | Command | Log group |
|---|---|---|
| `api_service` | `./bin/api` | `api-logs` |
| `meerkat-workers` | `./bin/workers` | `/meerkat/workers` |

Terraform in the `infra` repo sets the command of each service. The workflow `meerkat-server.yml` deploys both services after the migrations. The database migrator also logs to `api-logs`, with the stream prefix `migrator`.

## Docker & Docker Compose

```bash
# Start supporting services (DB, Kafka)
make dev-up

# Build server image. Run it from the repo root, because the image also holds platform/.
docker build -t base-server -f services/core/Dockerfile .

# Run with compose (full stack)
docker-compose -f docker-compose.services.yml up
```

## Database Migrations

```bash
# Build migration container
docker build -t flyway-migrate -f "$(git rev-parse --show-toplevel)/database/dbmigrator.dockerfile" "$(git rev-parse --show-toplevel)/database"

# Run migrations
docker run --platform linux/amd64 --rm \
  -e DB_HOST=$DB_HOST \
  -e DB_USERNAME=$DB_USERNAME \
  -e DB_PASSWORD=$DB_PASSWORD \
  flyway-migrate
```

Docker config: multi-stage build, Alpine Linux base, health check at `/health`.

## WebSocket Server

Runs on `SERVER_PORT + 1`. Read/write timeouts are set to 0 (no timeout for WebSocket connections).

## Security Patterns

- JWT tokens for session management; bcrypt for password hashing
- Cookie-based token storage with `HttpOnly` flag
- Secure cookies in production:

```go
if os.Getenv("GO_ENV") == "production" {
    c.SetCookie("token", token, 86400, "/", domain, true, true) // Secure + HttpOnly
}
```
- Always use Gin binding tags for input validation
- Return generic error messages to clients (never internal details)
