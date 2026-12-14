### Backend (`services/core/`, `database/`)

- **Stack:** Go, Gin, sqlx, PostgreSQL, Kafka
- **Architecture:** Handler → Processor → Store, with constructor injection
- **Build:** `cd services/core && go build ./...`
- **Unit tests:** `cd services/core && go test -short ./...`
- **All tests:** `cd services/core && make test` starts an isolated test stack
- **Run locally:** `cd services/core && make dev-up && make dev-run`. The server reads `services/core/env.local`, which is not in git.
- **Migrations:** `database/migrations/`

### Frontend (`webapp/`)

- **Stack:** React 19, Vite, TypeScript (strict), TanStack Router, quiet, SCSS Modules
- **Build:** `cd webapp && npm run build`
- **Lint:** `cd webapp && npm run lint && npm run lint:scss && npm run quiet:check`
- **Run locally:** `cd webapp && npm run dev` (port 3000)

### Capture worker (`capture-worker/`)

- **Stack:** Node 22, TypeScript, Playwright, kafkajs
- **Type check:** `cd capture-worker && npm run typecheck`
