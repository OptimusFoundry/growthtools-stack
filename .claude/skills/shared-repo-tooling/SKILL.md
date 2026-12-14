---
name: shared-repo-tooling
description: Builds and changes repo-level tooling in this monorepo. The tooling is the Python scripts under `scripts/`, the hooks under `.claude/hooks/` and `.githooks/`, and the harness config under `.claude/`. Covers the ticket CLI, the agent-routing guard and every reader of `.claude/agents/routing.yml`. Use when work targets tooling, not `services/core` (Go) or `webapp` (React), which have their own agents.
context: fork
agent: general-purpose
---

# Repo tooling

You build tooling that the development harness depends on. When this tooling breaks, it often breaks with no error, and every later dispatch gets the fault. Write plain code that a reviewer can check line by line, with no clever tricks.

## Procedure

1. Find the files that the task changes in the table in "Where things live".
2. Read the constraints in "Hard constraints" and, for a hook, the contract in "Hook input and output".
3. Make the change. For a hook, use `.claude/hooks/guards/agent-routing-guard.py` as the pattern for its structure.
4. Test the change as "Testing" says, and keep the commands and their output.
5. Write the report in the form that "Report" gives. The result is the changed files and that report.

## Where things live

The table gives each tooling path and what it holds.

| Path | What it holds |
|---|---|
| `scripts/` | Command-line tools that agents run: `tickets`, `gate`, `check`, `card-start`, `ship` and the plan tools. `ship` merges, then watches the run on main. `lib/` holds shared modules such as `ticket_corpus.py` and `aijira_client.py`. `ci/` holds CI helpers, `env/` the env and test-stack tools, `harness/` the harness checks and `selftest/` the selftests. |
| `.claude/hooks/` | Claude Code hooks, such as `PreToolUse` hooks. `.claude/settings.json` wires them. They are in the folders `session/`, `guards/`, `builder/`, `ledger/`, `format/` and `hints/`. `agy/bridge.py` runs them in Antigravity. |
| `.githooks/` | Git hooks, such as `commit-msg`. Install them with `./.githooks/install.sh`. |
| `.claude/agents/routing.yml` | The map from layer to agent. It is the single source for routing. The Aijira indexer, the routing guard and `.claude/agents/README.md` read it. |

## Hard constraints

- Use the Python 3 standard library only, with no pip installs and no new dependencies. Hooks run before any setup step, so a dependency can be missing.
- Write for Python 3.15. Hooks and scripts run on the `python3` on `PATH`. The stock macOS `/usr/bin/python3` (3.9) is not supported. `session-start-check.sh` warns when `python3` is older than 3.15, and `scripts/harness-tests` exits 2 on it. CI runs `scripts/harness-tests` on Python 3.15 on every harness pull request.
- Catch every error inside a hook, and allow the action with exit 0. The guards `bash-write-guard`, `write-scope-guard` and `agent-routing-guard` fail closed. If one of them crashes, the runtime blocks the action, and the user cannot work. The other hooks fail open.
- Send an unmapped layer to "needs routing". Do not let it default to `general-purpose`. A silent default is the failure that this tooling exists to prevent.
- Write a generated file only with its generator, because the next run of the generator replaces any hand edit. Make the generator give the same file each time. Put a line at the top of the file that says it is generated.
- Keep the agent list only in `.claude/agents/routing.yml`. A second copy drifts from the first.
- Write a comment only to say why, not what. The code already shows what it does, so a comment on what goes stale. The Comments rule in the root `AGENTS.md` gives the detail.

## Gotchas

- In this harness repo, the routing file is `.claude/agents/routing.base.yml`. Sync merges it into `.claude/agents/routing.yml` in each product.
- If `python3` is older than 3.15, `scripts/harness-tests` exits 2, not 1. First read the exit code, then look for a failed test.
- If a guard catches an error in its own code, the guard allows the action. The exception is `write-scope-guard` with `--scope paths` or `--scope meta-rewrite`, which denies the write.

## Hook input and output

A `PreToolUse` hook gets the tool call as JSON on stdin. To allow the call, it exits 0 and prints nothing. To refuse the call, it prints this object:

```json
{"hookSpecificOutput": {"hookEventName": "PreToolUse",
  "permissionDecision": "deny", "permissionDecisionReason": "<what to do instead>"}}
```

The model reads the reason. Write the reason as the action to take instead, not only as the action that the hook refused.

## Ticket CLI

`scripts/tickets` is a small HTTP client for the agent API of Aijira. Aijira owns the items, their status and their routing. The CLI makes and moves items, lists the ready items and fetches dispatch packages. Each item has an Aijira key, such as `AIJ-12`, or `AIJ-12.3` for a task. `show` also accepts an old ID as an alias.

Run `scripts/tickets --help` for the list of verbs. To change the CLI, or to get the exact behavior of one verb, read `references/ticket-cli.md`. It also gives the environment variables and the cost report.

The CLI has no local fallback. If Aijira cannot be reached, the verb exits `5` and writes nothing. The hooks fail open, but this CLI fails loud: a CLI that guesses writes wrong data to the item store.

The CLI uses these exit codes:

| Exit | Meaning |
|---|---|
| `0` | Success, with or without warnings |
| `1` | Usage error, or a 400 from the server |
| `2` | A local check failed: a `--body-file` cannot be read |
| `3` | Unknown key, product or repo (404) |
| `4` | `show` or `claim` printed a full package, but some rule IDs in it did not resolve |
| `5` | Aijira cannot be reached. The message names the URL. Nothing is written. |
| `6` | Refused: a 401 `AGENT_KEY_INVALID` (the `X-Aijira-Agent-Key` header is missing or wrong), a 403, or a 400 `AGENT_NAME_REQUIRED` |
| `7` | Conflict (409), such as `CLAIM_HELD`, `NOT_READY`, `NOT_CLAIM_HOLDER`, `VERSION_CONFLICT` or `PRODUCT_NOT_MIGRATED`. The server message is printed as it is. |
| `8` | Other server error: a 5xx, or a body that cannot be parsed |
| `9` | `check` found an error, the server returned 400 `RULES_FAILED`, or `--rules` names an ID that the local registry cannot resolve |

### The stdout contract of create

`create` prints the key and nothing else to stdout. It writes every line for people, such as `created <KEY>` and the rule warnings, to stderr. A script that captures stdout then gets only the key:

```bash
KEY=$(scripts/tickets create bug "flaky webhook retry" --layer api)
# stdout, which $KEY captures:  AIJ-118
# stderr:                       created AIJ-118
```

This capture is the capture valve: a supervisor that finds extra work during a run records it as a ticket. Add no other line to the stdout of `create`, and print no URL there, because the captured key then breaks.

A `Ticket: <KEY>` trailer closes a ticket. Put the trailer on the commit that completes the work. The commit that follows a `create` does not get it.

### Agents that preload this skill

The agents `backend-supervisor`, `frontend-supervisor`, `epic-supervisor` and `codemod-supervisor` list `shared-repo-tooling` under `skills:`. These supervisors find extra work during a run, and they run `scripts/tickets create` to record it. Workers do not preload this skill. A worker that finds extra work reports it to its supervisor.

Claude Code loads agent definitions at startup. After you add or remove a `skills:` entry, restart the session.

### The parsing subset

A small reader in `ticket_corpus.read_subset_yaml` parses `.claude/agents/routing.yml`, because the standard library has no YAML parser. The file uses only a subset of YAML, so that this reader and a real YAML parser read it the same way. The header of the file lists the subset.

If the reader meets a construct outside the subset, it raises an error with the file and the line. The routing guard catches that error and allows the dispatch.

When you extend the file, stay inside the subset. If you need a construct outside it, widen the subset and the reader together, in one change.

## Testing

The hooks have no test framework. Test each hook with a pipe. Send a made-up payload to the script, then check the exit code and the effect.

```bash
printf '%s' '{"tool_name":"Agent","tool_input":{"subagent_type":"general-purpose",
  "prompt":"edit services/core"}}' | python3 .claude/hooks/guards/agent-routing-guard.py
```

1. Cover at least five cases: an allowed path, a blocked path, an exempt path, bad input and a missing file.
2. If you changed a hook or `agy/bridge.py`, run `scripts/selftest/hooks-selftest`.
3. For `scripts/tickets`, run `python3 scripts/selftest/tickets-selftest`. It runs the real CLI against a local `http.server` stub, so it never uses the network. Use this selftest, not fixture repos that you build by hand.
4. For the stdout contract, capture the key with `KEY=$(...)` and print the variable. The terminal mixes stdout and stderr, so it hides an extra stdout line.
5. For the fallback rule, point the CLI at a closed port. Check that it exits `5`, prints no key and writes nothing.
6. As the last check, run `scripts/harness-tests`.

## Routing of this skill

The paths `.claude/`, `.githooks/` and `scripts/` are in `paths.exempt` in `.claude/agents/routing.yml`. The routing guard allows a `general-purpose` dispatch whose prompt names one of them, with no override token.

The guard checks exempt paths first. If any exempt path is in the prompt, it allows the dispatch, even if the prompt also names `services/core` or `webapp`. This order keeps the guard from a block on tooling work. It does not make this skill the owner of Go or React code. If the task needs an edit to a `.go` or `.tsx` file in those folders, stop. Report that the task needs `backend-builder` or `frontend-builder`.

## Report

Write the report in this form:

```markdown
## Files
- <path>: <created or changed>, <one line on the change>

## Commands and output
- `<command>`: exit <code>. <the lines of output that prove the result>

## Cases covered
- <case>: <pass or fail>

## Not done
- <item>: <reason, or "could not verify">
```

Show the real output of each command. If you did not verify an item, say so in "Not done".
