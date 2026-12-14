# Split core into api and workers — Tech Plan

**Epic:** MEER-70   **Brief:** docs/briefs/2026-12-14-split-api-workers.md   **Scope:** backend

Core gets two roles, `api` and `workers`, and three commands that each call `server.Run` with a role set. The image runs `./bin/dev`, which holds both roles, so production behaves as before. One slice ships as one pull request.

## Shared contract

### Entities

**Roles** (`services/core/internal/infra/config`): `type Deployable string`, with `DeployAPI = "api"` and `DeployWorkers = "workers"`.
- `DevSet() []Deployable` returns a new slice with `DeployAPI` and then `DeployWorkers`.
- `DeployableName(ds []Deployable) string` joins the names with `+`.
- `Config.Deployables []Deployable` holds the roles of the process, and `(*Config).Runs(d Deployable) bool` reads it.
- `Load(ds ...Deployable) (*Config, error)` stores `ds` in `Config.Deployables`.

**What each role runs:**

| Part | api | workers | dev |
|---|---|---|---|
| All routes of `RegisterRoutes` | yes | no | yes |
| `GET /health` | yes | yes | yes |
| Component `timer-workers`, with the 6 timer workers | no | yes | yes |
| `Dependencies.Components()`: the topic loop, the 8 consumers and the outbox publisher | no | yes | yes |

Each role calls the same `bootstrap.Initialize`. It opens no broker connection, so the role `api` can build the consumers and start none of them. The field `service-name` stays `base-server` in each role, and a new log field `deployable` names the role set.

**Timer workers** (`services/core/internal/workers`): `Manager.StartAll(ctx)` blocks until each worker returned. `Manager.Stop()` waits for that, at most `workers.StopTimeout`, which is 10 seconds. `Dependencies.Components()` does not hold the timer workers, because `testenv` starts those components and must not run the timers.

**Server** (`services/core/internal/infra/server`): `Run(ds ...config.Deployable) int` is the body of each command and returns the exit code. `(*Server).Shutdown(ctx) error` runs the stop steps. `WaitForShutdown` waits for the signal and then calls it.

**Stop limits.** The steps run in this order, and a later step runs also when an earlier one fails or reaches its limit. The timer workers and the consumers stop in parallel, in one step.

| Step | Own limit of the part | Limit of the step |
|---|---|---|
| HTTP | — | 5 s |
| Cancel of the worker context | — | no wait |
| Timer workers and consumers | 10 s each | 11 s |
| Outbox publisher | 5 s | 6 s |
| Cleanup | 2 s for Sentry and 5 s for telemetry | 7 s |
| Sum | | 29 s |

The step limit is 1 second longer than the limit of its parts, so that a consumer can close its reader after its drain. The cleanup gets a step limit because the close of a producer has none.

**Work in progress.** The cancel of the worker context ends the loop of a timer worker. It must not cut a platform call, because a cut publish can be live on the platform with no record in core, and the next retry then publishes it a second time. So the retry worker and the ready reconciler finish the row that they hold and take no new row. The scheduler, the recovery worker, the analytics producer and the purge worker keep their code, because each does only database transactions. A cancel rolls them back, and the next tick does the work.

**Golden exemplars:**
- `~/Workspaces/saas-template/services/core/internal/infra/server/run.go#Run` and `~/Workspaces/saas-template/services/core/internal/infra/config/deployable.go#DevSet` for the shape. Do not copy `ServiceName`, the pool sizes, the storage check, the service token or the request metrics.
- `services/core/internal/infra/bootstrap/kafka_runtime.go#Components` for a component with a limit on its stop.

### Endpoints
No endpoint changes. In the role `workers`, each path except `GET /health` gives 404 with the body `{"error":"The requested resource was not found","code":"NOT_FOUND"}`.

### Errors

| Case | Result |
|---|---|
| `Run` gets no role | log an error and return 1 |
| `config.Load`, `bootstrap.Initialize` or `Start` fails | log an error and return 1 |
| `Shutdown` returns an error, because the HTTP stop failed | all later steps run, then `Run` returns 1, as today |
| A stop step reaches its limit | log a warning that names the step, run the later steps. This alone does not change the exit code |

### Callers
- `services/core/main.go` MEER-115
- `services/core/tests/testenv/env.go` MEER-114
- `services/core/tests/testenv/outage.go` unchanged: it copies `Env.Cfg`, so it also copies the roles
- `services/core/tests/testenv/workers.go` unchanged: it starts `Components()`, which does not change
- `services/core/internal/infra/bootstrap/workers.go` unchanged: `NewManager` and `Register` keep their signatures
- `.github/workflows/meerkat-server.yml` MEER-115
- `.harness/gate.json` MEER-115

### Supervisor steps
1. A builder cannot delete a file. After the builder of MEER-115 is done and before the slice commit, run `git rm services/core/main.go`.
2. MEER-114 has an integration test in `services/core/tests/roles`, so the test stack must run for its red check and its green check.
3. After the gate, build the image from the repository root with `docker build -f services/core/Dockerfile -t core-roles-check .`. Then check that `docker run --rm core-roles-check ls bin` prints `api`, `dev` and `workers`, and that `docker image inspect -f '{{.Config.Cmd}}' core-roles-check` prints `[./bin/dev]`. This is the proof of AC7.

## Slices
| Slice | Goal | Tickets |
|---|---|---|
| S1 | Core ships `api`, `workers` and `dev`, and a stop waits for the timer workers | MEER-113, MEER-114, MEER-115 |

## Tickets

1. MEER-113 — Timer workers: a stop that waits for work in progress
2. MEER-114 — Server: roles, the shared run function and the stop limits
3. MEER-115 — Commands api, workers and dev, the image and the docs
