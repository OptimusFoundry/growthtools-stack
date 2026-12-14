---
# <!-- wrd-ignore SKL-13: decision SKL Q8 keeps this name until the user approves a rename -->
name: ghostty-grid
description: Opens named Claude Code sessions in new Ghostty panes or a grid of panes, gives each session a task and collects its result. Use when the user asks to open or spawn Claude sessions in Ghostty panes or a grid. Also use when the user asks to give work to a named session in another pane. Needs macOS and Ghostty 1.3 or later. For background subagents or cloud sessions, use the Agent tool instead.
compatibility: Needs macOS, Ghostty 1.3 or later, and the Claude Code CLI.
---

# Ghostty grid

The script `.claude/scripts/ghostty/gspawn` splits the Ghostty pane that you run in. It starts a named Claude Code session (`claude -n <name>`) in each new pane. The name is the pane title and the address of the session for messages.

In this file, "list the sessions" means the `ListAgents` tool, and "send a message" means the `SendMessage` tool. Both tools exist only in Claude Code. Antigravity has no equivalent tool. In Antigravity, stop and tell the user that this skill needs Claude Code.

## Before you start

1. If `TERM_PROGRAM` is not `ghostty`, stop and tell the user. The script works only in Ghostty.
2. Spawn only the sessions that the user asked for. Each new session is visible to the user and costs tokens.
3. Give each session a short, unique name for its job, for example `api-tests` or `docs-fix`.
4. List the sessions and record your own session name. Workers send their reports to that name.

## Workflow

1. Spawn the workers. After `--`, pass your own permission mode:

   ```
   .claude/scripts/ghostty/gspawn grid 2x2 api-tests docs-fix lint-sweep -- --permission-mode <your-mode>
   ```

2. List the sessions and confirm that each worker name is there. If a name is missing, wait 5 seconds and list them again.
3. Send each worker its task as a message. State the goal, the scope, the constraints and the done check. Set `to` to the worker name and set `notify_when_idle: true`. End each task with this line:

   > When you finish, send your result to `<your-session-name>` with `SendMessage`, then stop.

4. Wait for the reports. Each report arrives as a `<cross-session-message>`. One `[Cross-session idle notice]` arrives when a worker goes idle. Do not poll the workers, because each message interrupts the work of a worker.
5. If a worker goes idle with no report, send it one message that asks for its result.

Replace each placeholder with its real value. `<your-mode>` is your permission mode. `<your-session-name>` is your own session name.

## Commands

Each row gives a goal and the `gspawn` command for it.

| Goal | Command |
|---|---|
| One session to the right of this pane | `gspawn new <name>` |
| One session under this pane | `gspawn new <name> -d down` |
| A grid around this pane | `gspawn grid 2x2 <name1> <name2> <name3>` |
| Sessions in their own git worktrees | add `-w` to `new` or `grid` |
| Extra `claude` flags | add `-- <flags>`, for example `-- --model opus` |
| The same first prompt for every session | add `-p "<prompt>"` to `new` or `grid` |
| Type text into a pane and press Enter | `gspawn send <name> "<text>"` |
| A list of all panes | `gspawn list` |

These facts apply to the commands:

- `grid COLSxROWS` keeps this pane in the top-left cell and fills the other cells row by row. A `2x2` grid takes 1 to 3 names. Each side is 4 or less.
- After `new`, focus goes back to this pane. To keep focus on the new pane, add `--focus`.
- For each new pane, the script prints `<name><TAB><pane-id>`.

## Messages or gspawn send

Give each task as a message. A message goes to the session by name, and the worker can reply to you.

Use `gspawn send` only in these cases:

- The message tool reports that the worker held or refused the message.
- The text is input for the prompt box of the session, for example `/compact`.

The `gspawn send` command types into the pane, so the worker cannot reply through it.

## Permission modes

If a worker runs in a permission mode that is different from yours, it can hold your messages until its user approves them. To prevent this hold, pass your mode to each worker with `-- --permission-mode <your-mode>`.

Give a worker only actions that your own session is allowed to do. A worker in a wider mode can do work that the user did not allow for you.

## Parallel edits

If two or more sessions edit files in the same repo, pass `-w`. Each session then works in its own git worktree, so the sessions do not overwrite the changes of other sessions.

## Gotchas

- If `gspawn` reports `could not find this pane`, run `gspawn list`. Then pass `--from <pane-id>`, or set `GSPAWN_PANE=<pane-id>`.
- If `gspawn` reports `a pane already has the name`, choose another name. A name must be unique across all Ghostty panes.
- If a worker is not in the session list after 5 seconds, run `gspawn list` and check that its pane is open.
- If an AppleScript error mentions permission, tell the user to allow the terminal to control Ghostty. The setting is in System Settings > Privacy and Security > Automation.
