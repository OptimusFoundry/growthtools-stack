#!/bin/sh
# SessionStart: surface setup gaps Claude would otherwise discover only when a commit fails.
# Prints nothing when the checkout is healthy. Always exits 0.

msgs=""
case "$(git config --get core.hooksPath 2>/dev/null)" in
  .githooks|*/.githooks) ;;
  *) msgs="${msgs}Git hooks are not installed in this clone (core.hooksPath is not .githooks), so the Conventional Commits check will not run. Tell the user to run ./.githooks/install.sh. " ;;
esac
if [ "$(git branch --show-current 2>/dev/null)" = "main" ]; then
  msgs="${msgs}This session is on main. Create a worktree before changing any file (AGENTS.md: never work directly on main). "
fi
# TypeScript needs no global server: the typescript-native-lsp plugin runs the repo's own tsc.
command -v gopls >/dev/null 2>&1 || msgs="${msgs}gopls is not on PATH, so LSP calls for Go fail. Tell the user to install it. "
if command -v python3 >/dev/null 2>&1; then
  py=$(python3 -c 'import sys; print("%d.%d" % sys.version_info[:2]); sys.exit(0 if sys.version_info >= (3, 15) else 1)' 2>/dev/null) \
    || msgs="${msgs}python3 on PATH is ${py:-unknown}, older than the 3.15 the harness hooks and scripts need. Tell the user to put Python 3.15 or newer first on PATH. "
else
  msgs="${msgs}python3 is not on PATH, so the harness hooks and scripts cannot run. Tell the user to install Python 3.15 or newer. "
fi
# A plugin enabled only in project settings does not load until it is installed on this machine.
missing=$(python3 - "$(git rev-parse --show-toplevel 2>/dev/null || pwd)/.claude/settings.json" "${CLAUDE_CONFIG_DIR:-$HOME/.claude}/plugins/installed_plugins.json" 2>/dev/null <<'PY'
import json, sys
try:
    wanted = [k for k, v in json.load(open(sys.argv[1])).get("enabledPlugins", {}).items() if v is True]
except (OSError, ValueError):
    sys.exit(0)
try:
    have = json.load(open(sys.argv[2])).get("plugins", {})
except (OSError, ValueError):
    have = {}
print(" ".join(k for k in wanted if k not in have))
PY
)
[ -n "$missing" ] && msgs="${msgs}These plugins are declared in .claude/settings.json but not installed, so they do not load: ${missing}. Tell the user to run scripts/harness/install-plugins and restart. "
# GOTOOLCHAIN=local: the default would download a toolchain and stall the session start.
root=$(git rev-parse --show-toplevel 2>/dev/null || pwd)
if [ -r "$root/services/core/go.mod" ] && command -v go >/dev/null 2>&1; then
  need=$(sed -n 's/^go[[:space:]][[:space:]]*\([0-9][0-9.]*\).*/\1/p' "$root/services/core/go.mod" | head -n 1)
  have=$(cd "$root/services/core" 2>/dev/null && GOTOOLCHAIN=local go env GOVERSION 2>/dev/null | sed 's/^go//; s/[^0-9.].*//')
  if [ -n "$need" ] && [ -n "$have" ]; then
    older=$(awk -v a="$have" -v b="$need" 'BEGIN { split(a, x, "."); split(b, y, "."); for (i = 1; i <= 3; i++) { if (x[i] + 0 < y[i] + 0) { print 1; exit } if (x[i] + 0 > y[i] + 0) { print 0; exit } } print 0 }')
    # An older local Go is fine when GOTOOLCHAIN may switch and the required toolchain is already
    # downloaded; run from / so go.mod can't trigger a switch or a download here.
    if [ "$older" = "1" ]; then
      mode=$(cd / && go env GOTOOLCHAIN 2>/dev/null)
      cache=$(cd / && go env GOMODCACHE 2>/dev/null)
      case "$mode" in
        local) ;;
        *) ls -d "$cache/golang.org/toolchain@v0.0.1-go${need}".* >/dev/null 2>&1 && older=0 ;;
      esac
    fi
    [ "$older" = "1" ] && msgs="${msgs}Installed Go ${have} is older than the go ${need} that services/core/go.mod requires, so builds and gopls fail. Tell the user to upgrade Go. "
  fi
fi

# Merged or abandoned worktrees pile up and slow every recursive search. prune-worktrees --count
# owns the rule (upstream gone, or merged into origin/main and idle). No network: --no-fetch.
prune="$root/scripts/harness/prune-worktrees"
if [ -r "$prune" ]; then
  stale=$(python3 "$prune" --no-fetch --count 2>/dev/null)
  case "$stale" in
    ''|*[!0-9]*) ;;
    *) [ "$stale" -gt 5 ] && msgs="${msgs}${stale} worktrees are merged and unused. Tell the user to run scripts/harness/prune-worktrees, then --apply to remove them. " ;;
  esac
fi

[ -z "$msgs" ] && exit 0
msgs=$(printf '%s' "$msgs" | sed 's/"/\\"/g; s/ $//')
printf '{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"%s"}}\n' "$msgs"
exit 0
