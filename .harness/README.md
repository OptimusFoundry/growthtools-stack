---
doc-type: reference
---

# .harness

This folder holds the parts of the agent harness that belong to this product. The script `scripts/harness/harness-sync` reads this folder and writes the generated harness files. After you edit a file here, run `scripts/harness/harness-sync`.

An overlay folder holds product files that sync copies next to the harness files. A harness file is a file that sync copies from the harness repo.

The table gives each path in this folder and its purpose.

| Path | Purpose |
|---|---|
| `config.json` | Short placeholder values, under `vars` |
| `content/<name>.md` | One long placeholder value in each file. Sync removes HTML comments. |
| `routing.yml` | Merged over the harness routing into `.claude/agents/routing.yml` |
| `settings.json` | Merged over the harness settings into `.claude/settings.json` |
| `mcp.json` | Optional. Its `mcpServers` are merged over the harness MCP servers into `.mcp.json` |
| `gate.json` | The scopes and steps of `scripts/gate`, copied from CI. Optional: `timeout_minutes`, at the top level or in a step, changes the 30-minute limit of a step. |
| `check.json` | Optional. Product lints that `scripts/check` runs: `{"checks": [{"name", "run", "paths"}]}`. The header of `scripts/check` gives the fields. |
| `tests.json` | Product checks. `scripts/harness-tests` runs them with the harness checks. |
| `agents/`, `skills/`, `commands/`, `hooks/`, `rules/` | Overlay folders, which sync copies into `.claude/` |
| `scripts/` | An overlay folder, which sync copies into `scripts/` |
| `lock.json` | Written by sync. To change it, change the source files and run sync again. |

Give each overlay file a path that no harness file has. If two files have the same path, sync stops with an overlay clash and writes nothing.
