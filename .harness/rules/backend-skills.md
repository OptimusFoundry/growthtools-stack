---
paths:
  - "services/**"
  - "database/**"
---

# Go backend: which rules skill applies

Load the matching skill before writing or reviewing code here — the one-line rules in `services/core/AGENTS.md` are the summary, the skill is the contract.

| Touching | Skill |
|---|---|
| a handler/processor package, route, `bootstrap.go` wiring, request/response structs | `backend-architecture-rules` |
| an `ErrXxx`, `handleError`, binding validation, any error path | `backend-error-rules` |
| `internal/infra/store/**`, SQL constants, `database/migrations/**` | `backend-store-rules` |
| any `*_test.go` or `tests/**` | `backend-testing-rules` |
| `internal/*/producer/**`, `internal/*/worker/**`, `internal/workers/**` | `backend-kafka-rules` |

Implementation goes through `backend-supervisor` (its `backend-builder`s read `backend-build-recipes`; a single surgical edit is a card with Shape `edit-existing`), never inline.
