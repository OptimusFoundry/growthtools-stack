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
AUTH_JWT_SECRET=
AUTH_GOOGLE_OAUTH_CLIENT_ID=
AUTH_GOOGLE_OAUTH_CLIENT_SECRET=
AUTH_GOOGLE_REDIRECT_URI=

# Services
PAYMENTS_STRIPE_SECRET_KEY=
PAYMENTS_STRIPE_WEBHOOK_SECRET=
EMAIL_RESEND_API_KEY=
EMAIL_SENDER_ADDRESS=

# Application
APP_PRODUCT_NAME=
APP_WEBAPP_URI=
APP_SERVER_PORT=
```

Variables that the server starts without. If a key is empty, the feature that needs it does not work:

```bash
EVENTS_BROKERS=                        # Comma-separated. Defaults to 'localhost:9092'
AI_GEMINI_API_KEY=                     # Content generation
ADMIN_EMAILS=                          # Comma-separated
AUTH_GITHUB_OAUTH_CLIENT_ID=           # GitHub connection, with AUTH_GITHUB_OAUTH_CLIENT_SECRET
SOCIAL_GITHUB_WEBHOOK_SECRET=
STORAGE_TYPE=                          # 'local' (default) or 's3', with the STORAGE_S3_* variables
STORAGE_PUBLIC_URL_BASE=
```

Each social platform has its own `SOCIAL_*` keys. `internal/infra/config/config.go` holds the full list. Topic and group names are constants, so they have no variable. See [KAFKA_SETUP.md](KAFKA_SETUP.md).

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

`GO_ENV` selects the environment. If it is not `production` or `test`, the server loads `env.local` first, and it does not start if that file is missing.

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
docker build -t meerkat-core -f services/core/Dockerfile .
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
