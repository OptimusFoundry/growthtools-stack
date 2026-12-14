# Harness and folders: implementation plan (step 1 of 7)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the backend to `services/core/` and `database/`, and take the agent harness from foundry-harness `v5.1.0`, with no change to product behavior.

**Architecture:** Pure renames first, then the path fixes, then the product folder `.harness/`, then one `harness-sync` run that writes the harness files. The Go module keeps the name `base-server` until step 2.

**Tech Stack:** git, Go, Docker Compose with Flyway, GitHub Actions, the foundry-harness Python scripts.

**Spec:** `docs/superpowers/specs/2026-12-14-template-v2-migration-design.md`, step 1

## Global Constraints

- `go.mod` keeps `module base-server`. No Go import changes.
- No runtime change: the image names, the ECS names and the deploy steps stay.
- Never edit a file that sync writes. Product content goes in `.harness/`.
- Applied migrations do not change. Flyway checks their checksums.
- Harness source: `/Users/shubh/Workspaces/foundry-harness`, tag `v5.1.0`.
- Work happens in this worktree. Ask the user before the push and before the merge, because the merge deploys.

## Review Focus

1. A changed migration file breaks the production Flyway run. Task 1 compares blob hashes.
2. The migrator image builds from `database/` now. A wrong context gives an image without migrations, and the deploy then reports success with no schema. Task 1 builds the image and counts its files.
3. A stale path filter in `meerkat-server.yml` stops deploys without an error. Task 1 checks each filter against the tree.
4. A product key lost from `.claude/settings.json` gives no error. Task 2 compares the old and the merged file.
5. `env.local` is not in git, so it stays in the old folder after a pull. The PR text tells the user to move it.

### Task 1: Move the folders

**Files:** `base-server/` to `services/core/`; its `migrations/`, `dbmigrator.dockerfile` and `entrypoint.sh` to `database/`; path fixes in `meerkat-server.yml`, `docker-compose.yml`, `services/core/docker-compose.test.yml`, `services/core/Makefile`, `.gitignore`.

- [ ] Move with `git mv` and commit the pure renames alone. Check: `git show --stat -M` lists only 100% renames.
- [ ] Fix the paths. The migrator build uses `database/` as its context.
- [ ] Check: the migration blob hashes equal those on `main`; `go build`, `go vet` and `go test -short` pass; both compose files resolve the migrations mount; the migrator image holds 57 migrations; each workflow path exists.
- [ ] Commit.

### Task 2: Product folder and sync

**Files:** create `.harness/`, `services/core/docker-compose.test.local.yml`, and `AGENTS.md` files for `services/core`, `database` and `webapp`; delete the old harness files that sync does not replace.

- [ ] Run `harness-sync --init --tag v5.1.0`. Fill the config, the content, `gate.json`, `routing.yml`, `settings.json`, `tests.json` and the rules. Move `sync-env` only if the harness has no copy.
- [ ] Delete the old agents, skills, hooks and scripts that `v5.1.0` does not ship. Keep `.claude/skills/quiet`.
- [ ] Parametrize the test stack ports, as the harness script `test-stack-env` expects.
- [ ] Run `harness-sync --tag v5.1.0 --force`.
- [ ] Check: `harness-sync --check`, `scripts/ci/gate-sync-check` and `scripts/harness-tests` pass; `scripts/tickets next` works; the settings comparison shows no lost key; `npm run quiet:check` passes.
- [ ] Commit.

### Task 3: Docs, full gate and PR

- [ ] Update `README.md` and the backend docs to the new paths. Old plans and briefs do not change.
- [ ] Run `scripts/gate all --full`.
- [ ] Get one independent review of the branch.
- [ ] Create the epic and ticket in Aijira. Then, with the user's approval, push and open the PR.
