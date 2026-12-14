# Commit conventions

This page is a reference for commit messages, pull request titles and how PRs merge. Two local tools enforce it:

- `.githooks/commit-msg` checks each commit.
- `scripts/ship` checks the squash commit before it merges.

There is no CI check.

## Commit subject

```
<type>(<KEY>)!?: <subject>
```

- `<type>`: required. One of the types in the table below.
- `<KEY>`: required. The Aijira key of the ticket that the commit works on, for example `ABC-123`.
- `!`: optional. Marks a breaking change.
- `<subject>`: required. Use the imperative mood and no period at the end. Keep the line under 72 characters.

```
feat(ABC-123): add run export
fix(ABC-140): keep the cursor when the list reloads
chore(ABC-151): update the Go toolchain
feat(ABC-160)!: remove the v1 endpoints
```

| Type | Use it for |
|---|---|
| `feat` | A new feature that users see |
| `fix` | A bug fix that users see |
| `perf` | A performance change that users see |
| `refactor` | A change to the structure, with no change to behavior |
| `chore` | Maintenance, tooling or a dependency update |
| `ci` | A CI or workflow change |
| `docs` | Documentation only |
| `test` | Tests only |
| `style` | Formatting or lint only |
| `build` | The build system or packaging |
| `revert` | A revert of an earlier commit |

If the work has no ticket, create one with `scripts/tickets` before you commit.

The hook lets these commits through without a check: merge commits (`Merge ...`), revert commits (`Revert "..."`), and the `fixup!`, `squash!` and `amend!` prefixes.

## Ticket trailers

A `Ticket: <KEY>` line closes its ticket when the commit reaches the default branch.

- Write one line for each ticket. The hook refuses a list on one line, such as `Ticket: ABC-1, ABC-2`.
- Put the lines at the end of the message, in the trailer block.
- Add the line only to the commit that completes the ticket.

```
feat(ABC-123): add run export

Adds a CSV export to the runs page.

Ticket: ABC-123
Ticket: ABC-124
```

## Claims

Before you work on a ticket, claim it: `scripts/tickets claim <KEY>`. If a ticket in the PR was never claimed, `scripts/ship` refuses to merge the PR.

## Pull requests

PRs merge only as one squash commit. The squash commit takes its subject from the PR title and its message from the PR body. Thus:

- The PR title follows the commit subject format above, and names the main ticket.
- A PR can hold several tickets. `scripts/ship` adds a `Ticket:` line to the squash message for each key in the title and in the branch commits.
- Merge with `scripts/ship`, not the GitHub merge button. The button does not add the `Ticket:` lines.

`.github/pull_request_template.md` gives the body sections.

## Message body

Write the body and the PR description in the style that [the Writing section of AGENTS.md](AGENTS.md#writing) describes. Put the reason for the change in the body, not in the subject.

## Install the hooks

Run this once in each clone:

```bash
./.githooks/install.sh
```

It sets `core.hooksPath` to `.githooks`. These hooks then run:

- `commit-msg` checks each commit message.
- `pre-push` refuses a push when a synced harness file differs from `.harness/lock.json`, or from the foundry-harness release that the lock names.
