# Growth Tools (Meerkat)

Meerkat watches a founder's GitHub repos, records a video of each change worth announcing, drafts the post with AI, and publishes it to social platforms.

- **App and API**: https://meerkat.protoapp.xyz
- **Infrastructure**: the `infra` repo, in `products/meerkat/`
- **Guide for coding agents**: [AGENTS.md](AGENTS.md)

## Layout

```
.
├── services/core/        # Go API and background workers
├── platform/             # Shared Go packages
├── database/             # Flyway migrations, the migrator image and the table owners
├── webapp/               # Vite + React SPA
├── capture-worker/       # Node worker that records product videos
├── docs/                 # Product and engineering docs
├── .harness/             # This product's part of the agent harness
└── .github/workflows/    # meerkat-server, meerkat-webapp, meerkat-capture-worker
```

## Deploys

A push to `main` deploys to production. Each workflow runs only when its paths change. It reads `/meerkat/manifest` from SSM, which Terraform writes, to find the ECR repositories, the ECS cluster, the S3 bucket and the CloudFront distribution.

`meerkat-server` runs the migrator as an ECS task, and then deploys two ECS services from one image: `api_service` serves HTTP, and `meerkat-workers` runs the background work. If a migration fails, neither service deploys.

## Local development

The API reads `services/core/env.local`, which is not in git. `services/core/env.local.example` lists the variables.

```bash
# API: starts the database and Kafka, then the server and the Stripe listener
cd services/core && make dev-up && make dev-run

# Webapp
cd webapp && npm ci && npm run dev
```

To run the CI checks locally, run `scripts/gate all`. Add `--full` to include the store and integration tests, which need Docker.
