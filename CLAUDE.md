@AGENTS.md

# Claude Code harness

`AGENTS.md` is the project guide for any coding agent, and this file imports it. This file adds what is specific to Claude Code: skills, agents, hooks and dispatch. The path-scoped rules in `.claude/rules/` load only when a task needs them. For example, `ios-workflow.md` loads when you read a file under `ios/` or `mockups/`. The `CLAUDE.md` file of each package imports the `AGENTS.md` file of that package.

## Implementation workflow

The main session (main) is a dispatcher. Main does not write product source by hand, because each product change needs a card, a builder and the gate. Main edits docs, mockups and harness files directly, in a worktree.

1. **Isolate.** Before any change, create a git worktree with the `superpowers:using-git-worktrees` skill. This applies to features, bug fixes, refactors, migrations and config.
2. **Plan.** Write the product requirements document (PRD) with the `shared-writing-prds` skill. The skill writes `docs/prds/<feature>.md` and creates the epic in Aijira, the ticket tracker. Then plan with the `feature-flow` skill. It runs `plan-scout` and `plan-researcher` waves, and `plan-writer` then splits the work into epics, slices and tickets. `plan-card-writer` runs write the cards as Aijira tickets with no code bodies.
3. **Build.** Choose the executor for the plan:
   - For a full-stack feature from a PRD or a change brief, run the `feature-flow` skill yourself. The skill plans, builds and ships one slice at a time. For many features at one time, dispatch `epic-supervisor`.
   - For backend-only work, dispatch `backend-supervisor`. It commits the contract cards first, then starts builders through `scripts/swarm`. Two builders that run at the same time never share a package. The epic ships as one PR through `scripts/ship`.
   - For frontend-only work, dispatch `frontend-supervisor`.
   - For native iOS work, dispatch `ios-supervisor` on a plan from `ios-plan-writer`. It gates on the `ios-test-coverage-check` skill. For the iOS workflow, read `.claude/rules/ios-workflow.md`.

A supervisor dispatches each builder with only a card key. A small edit to existing code is a card with Shape `edit-existing`, not an inline edit by main.

## Agent dispatch

Before you dispatch an agent, read `.claude/agents/README.md`. It lists each agent, its model, the docs that it reads and the rules for parallel work. To see which agent dispatches which, read `.claude/agents/NESTED-SUBAGENTS.md`. Keep the roster only in those two files, because a second copy drifts. Dispatch an agent by its `name`. The department folders under `.claude/agents/` do not change dispatch.

Main runs on Opus, and each turn sends the whole context of main again. Most cost comes from that context, not from output. Follow these rules in main:

- Work on one epic in each session. After the PR of the epic merges, close the session. If an epic runs long, plan in one session and build in another. Give a supervisor one slice of the plan, not the whole epic.
- If the `session-size` hook says that the session is long, commit and write a handoff. The handoff names the branch, the worktree, the epic and the next step. Then start a new session.
- Read a large doc by section: find the lines with `grep -n`, then `Read` with an offset. Search a CI log with `grep`, and do not print the full log.
- To search across many files, dispatch `code-explorer`, which runs on Sonnet. For smoke tests and other long tool loops, dispatch an agent with `model: sonnet`. Unless the task needs Opus, pass `model: "sonnet"` to a `general-purpose` or `Explore` dispatch. A `general-purpose` agent otherwise inherits Opus from main.
- When the context of main is large, brief a typed agent and do not fork. A fork copies the full context of main.

## Skills and tools

- At the start of a session, check which skills and Model Context Protocol (MCP) tools are available. Before a task, look for a skill that applies, and invoke it with the `Skill` tool. Main uses `superpowers:writing-plans`, `superpowers:using-git-worktrees` and `superpowers:finishing-a-development-branch`. Before you do a task by hand, run `ToolSearch` to find a tool for it.
- Before you code a webapp page or feature, invoke the `frontend-composition-rules` skill and the `frontend-e2e-rules` skill.
- To test a UI change in a real browser, use the `mcp__claude-in-chrome__*` tools or the `mcp__plugin_playwright_*` tools.

### LSP

The `LSP` tool uses the Language Server Protocol (LSP). It answers symbol questions for Go and TypeScript. It also answers them for Swift when the sourcekit-lsp index of the worktree is warm. If a question is about a code symbol, use `LSP` before a text search:

| Question | Use |
|---|---|
| Where is `X` defined? What does it do? | `LSP goToDefinition` or `hover` |
| Which code calls or uses `X`? | `LSP findReferences` |
| Which symbols does this file declare? | `LSP documentSymbol` |
| Where in the repo is `X` declared? | `LSP workspaceSymbol` |
| Text that is not a symbol: strings, config, SQL, Markdown or log lines | `grep` or `rg` through Bash |

- If `LSP` cannot answer, use `grep`. For example, `LSP` cannot answer for a file that is not in a package that resolves. Also use `grep` for a file that an agent wrote a moment ago, because the language server reads new files after a delay.
- In main, `LSP` can be a deferred tool. If a call fails, load it one time with `ToolSearch(query: "select:LSP", max_results: 1)`. A subagent with `LSP` in its `tools:` list calls it directly.
- Start a build session from inside the worktree. From the main checkout, Go `LSP` fails with "no package metadata" for worktree files.
- A worktree file can be outside the start folder of the session. For such a Go or TypeScript file, use the `mcp__lsp__*` tools with an absolute path. They start a language server for the worktree of that file.

### Shell habits

Use the tools in the right column in place of the shell patterns in the left column:

| Instead of | Use |
|---|---|
| `npm run build 2>&1 \| tail -60` or `go test ... \| tail -120` | `scripts/gate`, as `AGENTS.md` describes |
| A `Glob` or `Grep` tool call | `find`, `grep` or `rg` through Bash. This build has no `Glob` or `Grep` tool. |
| `ps aux \| grep "go test"` to see if a run is done | `run_in_background: true` on the Bash call. Main gets a notice when the command exits. |
| A fixed timer in a subagent, such as `sleep 1700; echo tick` | `Monitor` on a condition, such as `until grep -q '^DONE' <file>; do sleep 30; done` |
| `grep -rn "Sym" src/ \| head -50` | `rg -n "Sym" src/ \| head -50`, in one Bash call |

- Sibling subagents share one scratchpad. Put scratch files in a subdirectory with a unique name, because two agents that write `tmp.json` overwrite each other.
- Run one check in each Bash call. A command with many checks hides which check failed, and its output is hard to read.

## Hooks

Hooks in `.claude/hooks/` enforce rules that prose cannot enforce. `scripts/selftest/hooks-selftest` tests them. Claude Code loads agent definitions and hooks at session start. To test a change to either, start a new session.

Each hook has one of these failure policies:

- `bash-write-guard`, `write-scope-guard` and `agent-routing-guard` fail closed in Claude Code. If one of them cannot run, Claude Code blocks the tool call.
- In Antigravity (agy), the bridge denies the call when `bash-write-guard` or `agent-routing-guard` crashes, times out or prints output that is not valid JSON. If the bridge itself cannot run, it denies these two guards' calls too. Agy allows the call only when it stops the bridge at its timeout.
- If a guard catches an error in its own code, the guard allows the call. The exception is `write-scope-guard` with `--scope paths` or `--scope meta-rewrite`: it denies the write. Every other hook fails open.

The hooks:

| Event | Script | What it does |
|---|---|---|
| `SessionStart` | `.claude/hooks/session/session-start-check.sh` | Warns about gaps in the setup: git hooks, `gopls`, declared plugins and the Go version that `go.mod` needs. It also warns on `main` and on stale worktrees that `scripts/harness/prune-worktrees --count` finds. |
| `UserPromptSubmit` (Claude Code only) | `.claude/hooks/session/session-size.py` | Does not block. Past `SESSION_PROMPT_CAP` prompts or `SESSION_CONTEXT_CAP` context tokens, it adds a note at intervals: commit, write a handoff and start a new session. |
| `SessionStart` with matcher `compact` (Claude Code only) | `.claude/hooks/session/compact-state.py` | After a compaction, adds the worktree, the branch and the changed files from disk. It also adds the Aijira items in progress. |
| `PreToolUse` on `Agent` | `.claude/hooks/guards/agent-routing-guard.py` | Blocks a `general-purpose` dispatch for work that a specialist agent owns. Fails closed. |
| `PreToolUse` on `Bash`, `Grep` and `Read` | `.claude/hooks/hints/lsp-hint.py` | Adds a hint and does not block. It points symbol searches and whole-file reads of large Go, TypeScript and Swift files to `LSP`. |
| `PreToolUse` on `Bash` | `.claude/hooks/guards/bash-write-guard.py` | Denies shell writes into the repo: redirection, `tee`, `sed -i`, `patch` and inline Python, Node or Ruby writes. Agents write repo files with the Write and Edit tools. Fails closed. |
| `PreToolUse` on `Bash` and `Monitor` | `.claude/hooks/guards/poll-guard.py` | Denies a `Bash` loop with `sleep`. In `Monitor`, it denies only a timer that checks nothing, and allows an `until` loop on a real condition or a stream. Fails open. |
| `PreToolUse` on `Bash`, in builder frontmatter (Claude Code only) | `.claude/hooks/builder/builder-bash-guard.py` | Limits a builder to read-only git and the card scripts: `scripts/card-start`, `scripts/check`, `scripts/pattern-lint`, `scripts/next-migration`, `scripts/plan-section` and `scripts/tickets show`. It records the card of the builder. |
| `PreToolUse` on `Write` and `Edit`, in builder frontmatter (Claude Code only) | `.claude/hooks/guards/write-scope-guard.py --scope card` | Denies a builder write outside the packages, the `## Files` list and the `## Extra files` list of its card. |
| `Stop`, in builder frontmatter (Claude Code only) | `.claude/hooks/builder/card-done-check.py` | Runs `scripts/check --tests` on each package of the card, and blocks the stop on a failure. A `CARD GAP` or `FAILED` reply can stop. |
| `PreToolUse` on `Write` and `Edit`, in `plan-scout`, `plan-researcher` and `plan-card-writer` (Claude Code only) | `.claude/hooks/guards/write-scope-guard.py --scope fragments` | Limits the writes of a planning worker to `docs/plans/.fragments/` and `docs/plans/.research/`. |
| `PostToolUse` on `Edit` and `Write`, `Stop` (Claude Code only) and `SubagentStop` (Claude Code only) | `.claude/hooks/format/post-edit-format.py` | Records each Go or webapp file that an agent writes. When that agent or session stops, it runs `gofmt` or Biome on them one time. It does not format after each edit, because that broke the next edit of the agent. In agy, `scripts/check` does the formatting. |
| `SubagentStop` and `SessionEnd` (Claude Code only) | `.claude/hooks/ledger/event-ledger.py` | Adds the agent type, the duration and the tool-call count to `.claude/logs/subagents.jsonl` in the main checkout. A builder row also records the card, the Shape, the search count, the `LSP` count, the check runs and the outcome. `scripts/harness/card-report` sums them for each Shape. |
| `InstructionsLoaded` (Claude Code only) | `.claude/hooks/ledger/event-ledger.py` | If `LAUNCHPAD_LOG_INSTRUCTIONS=1` is set, logs which `CLAUDE.md` and rule files loaded, and why. |

In agy, only the hooks in `.claude/settings.json` run, through `.claude/hooks/agy/bridge.py`. Hooks in agent frontmatter do not run, so agy does not confine a builder to its card. `scripts/lib/agy-hook-gaps.json` lists each accepted gap. These scripts on the commit path enforce the same rules in both runtimes:

- `scripts/slice-commit` refuses a file that no card of the commit lists.
- `scripts/card-verify` checks each card after a wave.
- `scripts/plan-assemble` stops when the planning agents changed files outside `docs/plans`.

# Compact instructions

Auto-compact starts at the `autoCompactWindow` value in `.claude/settings.json`. Run `/compact` by hand at a milestone, such as a merged PR or the next supervisor dispatch. Run `/clear` between epics. When you compact, keep these items word for word:

- The worktree path, the branch, the PR number, and the epic and ticket IDs in progress
- Each dispatched agent that still runs or waits for a follow-up: its name or ID, type, task and status
- The last `scripts/gate` verdict for each layer, and each line that fails and has no fix
- The `plan-critic` verdict and its open findings
- Each decision or correction that the user gave in this session, in the words of the user
- The remaining steps, in order

Drop file contents, gate and test output that passed, and full agent reports. Keep a one-line outcome and the file paths of each report. For a plan, PRD or brief on disk, keep only its path.
