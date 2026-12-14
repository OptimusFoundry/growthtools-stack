# platform

Go module `meerkat/platform`: generic infra that every service needs.

Imports go one way: services → platform.

## Rules

- Hold generic infra only. Put no SQL and no domain logic here.
- Import nothing from `services`.
- Keep each package free of service names, table names and domain types. If a package needs one, it stays in the service.
- A config type that a package reads lives in that package (for example `observability.Config`, `secrets.Config`, `storage.Config`, `kafka.TopicSpec`). `platform/config` loads the shared ones from the env; the service's `config` package calls those loaders and fills the rest.
- Each `mocks/` directory sits next to its package and comes from its `go:generate` line.

## Packages

| Package | Holds |
|---|---|
| `apierrors` | HTTP error responses |
| `bootstrap` | the component start and stop order, the signal wait, and process start and shutdown (tracing, Sentry, secrets, topics, producers) |
| `buildinfo` | the build's git SHA, set by an ldflag |
| `config` | env helpers and the loaders for the shared settings: database, Kafka brokers, storage, secrets, observability, the service-token key |
| `db` | the Postgres pool, the transaction that travels in the context, and the lock-timeout and deadlock checks |
| `kafka` | the Kafka admin, producers, consumers and `TopicSpec` |
| `observability` | logging, tracing, error reports, redaction, the metrics registry (`metrics/`) and the product-event emitter (`events/`). Each service keeps its own metric and event names. |
| `outbox` | the outbox publisher and a store that runs the service's outbox statements; the service owns the table and the SQL |
| `secrets` | seals and opens secret values (AES-GCM, local key or KMS), and `Config` |
| `server` | the HTTP server: listen, `/health`, 404, drain on stop |
| `servicetoken` | signs and verifies service-to-service tokens, and `Config` |
| `storage` | object storage upload (S3 or local), and `Config` |
| `txlint` | the source-scanning transaction checker; each service passes its paths |
| `workers` | the Kafka consumer (`Consumer`, durable groups) and the live tail (`Live`, a per-process group from the last offset); each `EventMessage` carries its partition and offset |

## Commands

```bash
cd platform && go build ./... && go test ./...
```
