# Split core into `api` and `workers`

**Epic:** MEER-70
Date: 2026-12-14
Type: architecture
Services: services/core

This brief covers step 6 of the [approved design](../superpowers/specs/2026-12-14-template-v2-migration-design.md). The design is the source. This brief covers only the first of the three changes of that step: core ships an image with three binaries, and production still runs everything in one task.

## Problem

Core has one binary, `main.go`, that serves HTTP and runs all background work. A deploy or a crash of one part stops the other. Two parts of the stop are also incomplete:

- `workers.Manager` starts the timer workers and has no stop. At a stop, the process does not wait for a timer worker that is in the middle of its work.
- The HTTP server, the timer workers and the Kafka runtime start in one method, `Server.Start`, so no role can start alone.

## Scope

In scope:

- Three commands in `services/core/cmd/`: `api`, `workers` and `dev`. Each one is a short `main.go` that names its role set and calls one shared run function in `internal/infra/server`. The model is `services/core/cmd/` and `server.Run` of saas-template 2.0, in `/Users/shubh/Workspaces/saas-template`. Copy the shape, not the template features that Meerkat does not have.
- The role `api` serves the HTTP routes and `/health`. It starts no timer worker, no Kafka consumer, no topic loop and no outbox publisher. It writes outbox rows, and the publisher of the role `workers` sends them.
- The role `workers` runs the timer workers, the topic loop, the consumers and the outbox publisher. It serves `/health` and no other route.
- The command `dev` runs both roles in one process, with one HTTP listener.
- At a stop, the process waits for a timer worker that is in the middle of its work, within a time limit. The whole stop fits in the 30 seconds that ECS gives a task by default.
- The image holds `./bin/api`, `./bin/workers` and `./bin/dev`. The default command is `./bin/dev`.
- `services/core/main.go` goes away. `Procfile`, `Makefile`, `Readme.md` and the files in `services/core/docs/` name the new commands.

Out of scope:

- The Terraform change that adds the ECS service for `./bin/workers`. It is the second change of step 6, in the `infra` repo.
- The change of the default command to `./bin/api`, and the deploy of two services. It is the third change.
- The command `catalog-sync`, which stays as it is, and the template command `opsctl`.
- A change to a topic, a consumer group, a route or the database.

## Constraints

- The merge deploys to production, and production then runs `./bin/dev`. Its behavior must be the same as today: the same routes, the same 8 consumers, the same timer workers and the same log group.
- During a later deploy, two tasks can run the timer workers at the same time. The claims from step 4 make that safe. This change adds no lock.
- `/health` answers with 200 also when Kafka is down, in each role. A broker problem must not make ECS stop the task.
- The order of a stop stays: HTTP, then the worker context, then the consumers, then the outbox publisher, then the cleanup.
- The task has a hard memory limit of 128 MB.
- The integration tests use `testenv`, which calls `Setup()` and starts the components itself. Those tests keep their assertions.

## Acceptance criteria

- AC1: The role `api` serves the same list of routes as before the change, and starts no timer worker, consumer, topic loop or outbox publisher.
- AC2: The role `workers` starts the 6 timer workers, the topic loop, the 8 consumers and the outbox publisher. It serves `/health` and answers 404 on an API route.
- AC3: The command `dev` starts everything that `api` and `workers` start, with one HTTP listener.
- AC4: When the process gets SIGTERM while a timer worker is in the middle of its work, the process waits for that work, and then exits with code 0.
- AC5: When a timer worker does not end within the time limit, the process still runs the remaining stop steps and exits. The sum of all stop limits is less than 30 seconds.
- AC6: In each role, `/health` answers with 200 when Kafka is down.
- AC7: The production image holds the three binaries in `./bin/`, and starts `./bin/dev` by default.

## Facts

- The host has 5,115 MB of memory and 512 CPU units free on 2026-12-14. Core reserves 48 MB and 64 CPU units, so a second task fits.
- The task `base-server` sets no command in Terraform, so the default command of the image decides what production runs.
