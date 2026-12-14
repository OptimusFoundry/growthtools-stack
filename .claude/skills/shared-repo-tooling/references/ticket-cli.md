# Ticket CLI verbs

This file is a reference for `scripts/tickets`. When you change the CLI, or need the exact behavior of one verb, read this file. The output of `scripts/tickets --help` is the authoritative list of verbs. If this file and `--help` disagree, `--help` wins, and this file needs a fix.

## Contents

- Configuration
- Verbs
- Shared parser

## Configuration

The CLI is a small HTTP client for the agent API of Aijira. It reads these environment variables:

| Variable | Use | Default |
|---|---|---|
| `AIJIRA_URL` | the server | `https://aijira.protoapp.xyz` |
| `AIJIRA_PRODUCT` | the product | resolved from the `origin` remote with `GET /api/public/repos/:owner/:name` |
| `AIJIRA_AGENT` | the agent name, sent as `X-Aijira-Agent` | `CLAUDE_CODE_SESSION_ID`, then `<hostname>:<worktree-folder>` |
| `CLAUDE_SESSION_URL` | the session link, sent as `X-Aijira-Session` | not sent unless it is an `https://` URL |

## Verbs

A dispatch package is the full text that an agent gets for one ticket: the body, the rules and the context that the builder needs.

Each verb checks its arguments before it sends a request, so a usage error sends nothing. With `--json`, the CLI writes the machine shape to stdout instead of text. The table gives each verb and what it does.

| Command | What it does |
|---|---|
| `create <kind> "<title>" [--layer L] [--parent KEY] [--depends-on KEY,KEY] [--goal T] [--doc-path P] [--plan-path P] [--rules ID,ID] [--ac AC1,AC2] [--status backlog\|ready] [--after KEY] [--body-file PATH\|-]` | Makes an item of kind `initiative`, `epic`, `task`, `feature`, `bug`, `chore` or `spike`. Prints the bare key on stdout. Writes `created <KEY>` and any rule warnings to stderr. |
| `edit KEY --version N [field flags] [--parent KEY \| --no-parent]` | Changes fields. `--version` is the version that you last read. A stale version exits `7` with `current version N`. |
| `move KEY STATUS [--version N]` | Sets the status to `backlog`, `ready`, `in_progress`, `in_review`, `done` or `canceled`. The notes on `move` cover `NOT_CLAIM_HOLDER`. |
| `link KEY DEP [--version N]` | Adds a dependency. |
| `unlink KEY DEP` | Removes a dependency. |
| `reorder KEY (--after KEY \| --first) [--version N]` | Moves the item in the backlog order. |
| `cancel KEY [--version N]` | Cancels the item. |
| `activate [<product>]` | Switches a product with no content to items mode. |
| `next [<code>\|<epic-key>]` | Lists the ready tickets and their executors, for the product code or for one epic. |
| `show KEY\|ALIAS [--history]` | Prints the current dispatch package, a `version: N` line and a local `--- rules ---` block. The `--history` flag replaces the version line by a `--- history ---` block that holds earlier bodies. Builders do not need `--history`. For an epic or an initiative, it prints the detail and the version. |
| `claim KEY` | Takes the claim and prints the package as `show` does, with no history. Writes `claimed until <expires_at>` to stderr. A held or not-ready ticket exits `7` and prints no package. |
| `renew KEY` | Extends your claim and writes the new expiry to stderr. |
| `release KEY` | Gives your claim back and prints nothing. |
| `handoff KEY "<note>"` | Leaves a handoff note of 1 to 4000 characters. A `-` reads the note from stdin. An empty or long note exits `1` before any request. |
| `cost KEY\|--held --agent-seconds N --input-tokens N --output-tokens N --cache-read-tokens N --cache-write-tokens N --cost-usd X [--session-id S]` | Reports the cost of a run. The notes on `cost` give the detail. |
| `template <kind>` | Prints the body template that the server gives for a kind, with no change. |
| `check [--key KEY] [--kind K] [--title T] [--layer L] [--parent KEY] [--rules ID,ID] [--ac AC1,AC2] [--body-file PATH\|-]` | Checks item fields and writes nothing. Prints one `<severity> <rule> <section>: <message>` line on stdout for each finding. If `--key` does not name an item, `--kind` and `--title` are required. Exits `9` only when a finding has severity `error`. |

If you do not hold the claim, `renew` and `release` exit `7`.

Notes on `move`:

- If the server refuses a move to `in_review` with `NOT_CLAIM_HOLDER`, and a `Ticket:` trailer already closed the item, the CLI exits `0` with `already done`.
- For any other `NOT_CLAIM_HOLDER`, the message names the holder or tells you to claim the item first.

Notes on `cost`:

- The CLI sends `POST .../items/:key/costs` and writes `recorded` to stderr. A missing or negative number exits `1` before any request. A 404 exits `3`.
- `--held` asks `GET .../claims?agent=<name>`. If no claim is live, it takes the newest ticket that this agent claimed in the last 24 hours, from `.claude/logs/claims.jsonl`. If no ticket matches, it exits `0` with a note. If more than one ticket matches, it exits `1`.
- The hook `event-ledger.py` calls `cost` on `SessionEnd` and `SubagentStop` with the totals of the transcript. It prices them from `.claude/hooks/ledger/model-prices.json`, which gives rates for each million tokens by model ID prefix. The longest prefix wins. For a model that is not in the file, it sends `0`, and the ledger line has `unpriced: true`.
- If `AIJIRA_REPORT_COST=0`, the ledger runs but sends no report. The file `.claude/logs/cost-reported.jsonl` makes sure that each report goes once.

## Shared parser

The module `scripts/lib/ticket_corpus.py` holds the shared parser code. It reads plan tables, dependency cells and the rule IDs of an item. It also holds the reader for the YAML subset of `.claude/agents/routing.yml`. The scripts `scripts/plan-lint` and `scripts/plan-assemble` import it too, so the three scripts read a plan the same way. To change how a plan is read, change only this module.
