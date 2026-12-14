# Deploy `api` and `workers` as two services

**Epic:** MEER-70
Date: 2026-12-14
Type: architecture
Services: services/core

This brief covers the third change of step 6 of the [approved design](../superpowers/specs/2026-12-14-template-v2-migration-design.md). The first change is PR #112. The second change is commit `74d031a` in the `infra` repo. Production runs two ECS services since 2026-12-14: `api_service` with `./bin/api`, and `meerkat-workers` with `./bin/workers`.

## Problem

- The workflow `meerkat-server.yml` deploys only `api_service`. After a merge, `meerkat-workers` keeps the old image until a person restarts it. Then the two services run different code against one database.
- The default command of the image is `./bin/dev`, which runs both roles. A task that does not set a command starts a second set of background work.
- No test proves with a live broker that the role `workers` sends outbox rows and that the role `api` does not. A one-time local run on 2026-12-14 showed it.
- The docs of core say that production has one task. The background work now logs to `/meerkat/workers`, and no doc names that log group.

## Scope

In scope:

- `services/core/Dockerfile`: the default command is `./bin/api`.
- `.github/workflows/meerkat-server.yml`: the job `deploy-ecs` reads `.aws.ecsService` and `.aws.ecsServiceWorkers` from the manifest, and starts a new deployment of both.
- An integration test in `services/core/tests/roles` with the live broker of the test stack.
- `services/core/docs/`, where it names the number of tasks, the default command or the logs.

Out of scope:

- A Terraform change.
- The log group in `.harness/config.json` and in the `prod-logs` and `prod-debug` agents. The config holds one name, so a second name needs a change in foundry-harness.
- A wait for the rollout in the workflow. The workflow does not wait today.
- A change to a role, a topic, a consumer group, a route or the database.

## Constraints

- The migration job runs before both deployments, as today.
- The service in the manifest can be missing. Then the job fails with a message that names the missing key, and it starts no deployment.
- The test uses `server.Run`, as `TestRun_Roles` does, and a test process of its own package. It must not depend on rows or consumer groups of another test.
- Agent files under `.claude/agents/` and `.agents/` come from `harness-sync`. Do not edit them by hand.

## Acceptance criteria

- AC1: The image starts `./bin/api` by default and still holds the three binaries.
- AC2: The job `deploy-ecs` starts a new deployment of the API service and of the workers service.
- AC3: When a service name is missing from the manifest, the job `deploy-ecs` fails before it starts a deployment.
- AC4: With a live broker and an unsent outbox row, the role `api` leaves the row unsent, and no consumer group of core gets a member from it.
- AC5: With a live broker and an unsent outbox row, the role `workers` sends the row, and each of the 8 consumer groups gets a member.
- AC6: `services/core/docs/CONFIGURATION.md` names both services, their commands and their log groups.
