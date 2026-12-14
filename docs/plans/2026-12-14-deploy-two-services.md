# Deploy api and workers as two services — Tech Plan

**Epic:** MEER-70   **Brief:** docs/briefs/2026-12-14-deploy-two-services.md   **Scope:** backend

The image starts `./bin/api` by default, and each merge starts a new deployment of both ECS services of core. A test with the live broker proves that only the role `workers` sends outbox rows and joins consumer groups. One slice ships as one pull request.

## Shared contract

### Entities

**Production services.** Terraform sets the command of each service, in commit `74d031a` of the `infra` repo. Both services run the same image.

| Manifest key | ECS service | Command | Log group |
|---|---|---|---|
| `.aws.ecsService` | `api_service` | `./bin/api` | `api-logs` |
| `.aws.ecsServiceWorkers` | `meerkat-workers` | `./bin/workers` | `/meerkat/workers` |

The manifest is the SSM parameter `/meerkat/manifest`. The key `.aws.ecsCluster` holds the cluster of both services. The database migrator also logs to `api-logs`, with the stream prefix `migrator`.

**Consumer groups of core.** A group name is `<topic>.<purpose>`, and the prefix of each group is `meerkat.`. The role `workers` joins exactly these 8 groups:
- `meerkat.post-publish.dispatch`
- `meerkat.platform-publish-requested.upload-media`
- `meerkat.platform-publish-ready.finalize`
- `meerkat.github-capture-results.apply-capture-result`
- `meerkat.github-draft-generate.generate-draft`
- `meerkat.github-blog-generate.generate-blog`
- `meerkat.showcase-draft-generate.generate-showcase-draft`
- `meerkat.analytics-collect.collect-analytics`

**Outbox row of the test.** Topic `meerkat.post-publish`, type `post.publish`, and a payload with `post_id`, `account_id` and `platforms`. The `post_id` is a new UUID with no post. The dispatch consumer then treats the event as done, with no retry and no platform call. The row is unsent and unclaimed when `published_at`, `claimed_at` and `claimed_by` are null and `attempts` is 0.

**Proof by the same row.** The test runs `api` first and `workers` second, with one outbox row for both. The row proves nothing about `api` unless it is a row that can be sent, and the `workers` run shows that.

### Endpoints
No endpoint changes.

### Errors

| Case | Result |
|---|---|
| A manifest key of the job `deploy-ecs` is missing, null or empty | The job prints an error that names the key, fails, and starts no deployment |
| The broker returns an error for a group request | The test helper returns the error. The caller does not read it as "no members" |

### Callers
- `services/core/tests/roles/run_test.go` B1
- `services/core/tests/testkit/kafka.go` B1
- `services/core/internal/infra/server/run.go` unchanged: the test calls `Run` as it is
- `services/core/internal/infra/bootstrap/consumers.go` unchanged: the test names the 8 groups as text, so a change of a group name fails the test
- `.harness/gate.json` unchanged: the job `deploy-ecs` holds no `go` or `npm` command, and `scripts/ci/gate-sync-check` compares only those

### Steps outside the cards

B2 has the layer `harness-config`, because it changes a Dockerfile, a workflow and docs, and no Go test can prove them. Its Shape and Package are set, so `scripts/lanes` runs it as a lane with no tests. B1 has a red stage, because the stub of the new test helper returns an error.

1. The supervisor starts the test stack before the red check and the green check of B1.
2. After the build, main proves that the `api` case can fail. Main removes the role check at the start of `startSet` in `services/core/internal/infra/server/server.go` for a moment and runs `TestRun_LiveBroker`. The `api` case must fail. Main then restores the file and confirms that `git diff` shows no change in it.
3. Main builds the image from the repository root with `docker build -f services/core/Dockerfile -t core-default-check .`. Then `docker image inspect -f '{{.Config.Cmd}}' core-default-check` must print `[./bin/api]`, and `docker run --rm core-default-check ls bin` must print `api`, `dev` and `workers`. This is the proof of AC1.
4. Main runs the two shell steps of `deploy-ecs` locally with `bash -e` and a fake `aws` command on `PATH`. The fake prints a manifest and records each call. It makes no call to AWS. Main removes each of the 3 keys in turn, and each run must fail with the name of the key and record no `update-service` call. This is the proof of AC3. With all keys, the record must hold one `update-service` call for each service. This is the proof of AC2 before the merge.
5. The merge deploys to production, so it needs a new approval of the user. This plan holds no approval.
6. After the merge and its workflow run, main reads both services with `aws ecs describe-services`. Each must have a deployment that the run started. This is the proof of AC2 in production.

The commit type is `ci`, because no user sees a change.

## Slices
| Slice | Goal | Tickets |
|---|---|---|
| S1 | Each merge deploys both services, the image starts `api`, and a live-broker test proves the two roles | MEER-117, MEER-118 |

## Tickets

1. MEER-117 — Roles: a live-broker test of the outbox and the consumer groups
2. MEER-118 — Deploy both services and start api by default
