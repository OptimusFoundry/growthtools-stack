# Core

Core is the Go backend of Meerkat. One image holds three commands: `api` serves HTTP, `workers` runs the background work, and `dev` runs both in one process.

## Local development

You need:

- Docker with Docker Compose
- Go 1.27.3 or later. The file `go.work` in the repo root joins this module with `platform/`.
- `hivemind` and the Stripe CLI, for `make dev-run`

Run these commands in `services/core/`.

1. Create `env.local`. `env.local.example` lists the variables, and [CONFIGURATION.md](docs/CONFIGURATION.md) says which ones are required.
2. Start Postgres on port 5432 and Kafka on port 9092, and run the migrations:

   ```bash
   make dev-up
   ```

3. Start the server and the Stripe listener:

   ```bash
   make dev-run
   ```

   To start the server alone, run `go run ./cmd/dev`.

To stop the stack and delete the local database, run `make dev-down`.

## Production migrations

The workflow `meerkat-server.yml` runs the migrator before each deploy. Do this by hand only if the workflow cannot run.

1. Build the migrator image:

   ```bash
   docker build -t flyway-migrate -f "$(git rev-parse --show-toplevel)/database/dbmigrator.dockerfile" "$(git rev-parse --show-toplevel)/database"
   ```

2. Open a port-forward to the database with AWS Systems Manager:

   ```bash
   aws ssm start-session \
     --target <instance-id> \
     --document-name AWS-StartPortForwardingSessionToRemoteHost \
     --parameters "host=DB_HOST,portNumber=5432,localPortNumber=5432"
   ```

3. Run the image:

   ```bash
   docker run --platform linux/amd64 --rm \
     -e DB_HOST=host.docker.internal \
     -e DB_USERNAME=$(aws ssm get-parameter --name "/db_secrets/protoapp_db_username" --with-decryption --query "Parameter.Value" --output text) \
     -e DB_PASSWORD=$(aws ssm get-parameter --name "/db_secrets/protoapp_db_password" --with-decryption --query "Parameter.Value" --output text) \
     flyway-migrate
   ```

## Documentation

- [AGENTS.md](AGENTS.md): the rules and the commands
- [Architecture](docs/ARCHITECTURE.md): the packages and the roles
- [Configuration and deployment](docs/CONFIGURATION.md): the variables, the image and the services
- [Store](docs/STORE.md): queries, transactions, migrations and table owners
- [Kafka reference](docs/KAFKA.md) and [local Kafka setup](docs/KAFKA_SETUP.md)
- [Testing](docs/TESTING.md): the test levels and how to run them
