# Move to foundry-harness and the saas-template 2.0 backend

**Epic:** MEER-70
Date: 2026-12-14
Type: migration
Services: services/core, capture-worker

## Problem

This repo uses an old copy of the saas-template backend and agent harness. The [approved design](../superpowers/specs/2026-12-14-template-v2-migration-design.md) moves it to foundry-harness `v5.1.0` and the saas-template 2.0 backend pattern in seven steps, one PR for each step.

## Scope

- **In:** the folder layout, the harness, the module name, the `platform/` module, safe publishing, the Kafka runtime and outbox, and separate API and worker processes.
- **Out:** the template's product features: credits, budgets, webhooks, API keys and notifications.

## Acceptance checks

- [ ] The agent harness comes from foundry-harness through `harness-sync`.
- [ ] The backend is in `services/core/`, `platform/` and `database/`.
- [ ] Kafka events go through the template's runtime and the outbox.
- [ ] The API and the workers run as separate processes.
