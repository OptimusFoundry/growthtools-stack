```
growth-tools/
├── services/core/       # Go API and background workers; the Go module is `meerkat/services/core`
├── platform/            # Shared Go infra; the Go module is `meerkat/platform`
├── go.work              # Joins `platform/` and `services/core/`
├── database/            # Flyway migrations and the migrator image
├── webapp/              # Vite + React 19 + TanStack Router SPA
├── capture-worker/      # Node worker that records product videos with Playwright
├── docs/                # PRD, tracker, platform API research, briefs, specs and plans
├── .harness/            # This product's part of the agent harness
├── .github/workflows/   # One build and deploy workflow for each deployable
└── .claude/             # Agents, skills, hooks and settings, written by harness-sync
```

The backend was in `base-server/` until December 2026. Older plans and briefs still use that path.
