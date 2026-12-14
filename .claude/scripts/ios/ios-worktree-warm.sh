#!/usr/bin/env bash
#
# ios-worktree-warm.sh — create or reuse an iOS worktree and build it once in the background, so
# that Swift code navigation resolves symbols there.
#
# Usage: ios-worktree-warm.sh <name> [base-ref]
#   <name>      worktree .claude/worktrees/<name> on branch wt/<name>
#   [base-ref]  commit or branch to start from (default: HEAD of the main checkout)
#
# The project, the scheme, the simulator and the Xcode version come from .harness/config.json in the
# worktree (scripts/ios env).
#
# Why a build and not a copy of the index: sourcekit-lsp resolves a file only from index units that a
# build made against the absolute path of that file. A worktree has another path, so the units of the
# main checkout do not resolve there.
#
# Why `xcode-build-server parse` after `config`: `config` guesses the compiler arguments and picks the
# macOS SDK, so every cross-file query returns nothing. `parse` reads the real arguments from the log
# of the build.
#
# sourcekit-lsp reads those files only when it starts. A session that already used the built-in LSP
# tool keeps a stale server. Do not kill it, because it does not restart in that session. Use
# scripts/swift-lsp-query, which starts a fresh server for each call.
set -euo pipefail

NAME="${1:?usage: ios-worktree-warm.sh <name> [base-ref]}"
# The first entry of `worktree list` is always the main checkout.
MAIN="$(git worktree list --porcelain | sed -n '1s/^worktree //p')"
cd "$MAIN"
BASE_REF="${2:-HEAD}"
WT="${MAIN}/.claude/worktrees/${NAME}"
BRANCH="wt/${NAME}"

if [ -d "$WT" ]; then
  echo "reusing worktree: $WT"
else
  mkdir -p "${MAIN}/.claude/worktrees"
  if git show-ref --verify --quiet "refs/heads/${BRANCH}"; then
    git worktree add "$WT" "$BRANCH"
  else
    git worktree add "$WT" -b "$BRANCH" "$BASE_REF"
  fi
  echo "created worktree: $WT (branch $BRANCH)"
fi

cd "$WT"
APP_ENV="$(python3 scripts/ios env)"
app() { printf '%s\n' "$APP_ENV" | sed -n "s/^$1=//p"; }
PROJECT="$(app project)"; SCHEME="$(app scheme)"; DEST="$(app destination)"; SOURCES="$(app sources)"
DEVELOPER_DIR="$(app developer_dir)"
export PROJECT SCHEME DEST SOURCES DEVELOPER_DIR WT

if command -v xcode-build-server >/dev/null 2>&1; then
  xcode-build-server config -project "$PROJECT" -scheme "$SCHEME" >/dev/null 2>&1 \
    || echo "warning: xcode-build-server config failed; cross-file navigation will not resolve"
else
  echo "warning: xcode-build-server is not installed (brew install xcode-build-server); cross-file navigation will not resolve"
fi

LOG="${WT}/.warm-build.log"
# Use the default DerivedData folder, because sourcekit-lsp reads the index there.
nohup bash -c '
  xcodebuild -project "$PROJECT" -scheme "$SCHEME" -destination "$DEST" \
    CODE_SIGNING_ALLOWED=NO COMPILATION_CACHE_ENABLE_CACHING=YES build \
    || { echo "** WARM BUILD FAILED **"; exit 1; }
  echo "** WARM BUILD OK **"
  [ -f buildServer.json ] || { echo "** LSP NOT READY ** no buildServer.json"; exit 1; }
  BUILD_ROOT="$(python3 -c "import json; print(json.load(open(\"buildServer.json\"))[\"build_root\"])")"
  xcode-build-server parse -s "$BUILD_ROOT" >/dev/null 2>&1 || echo "warning: xcode-build-server parse failed"
  # Check one cross-file symbol: a use of AppStore in a screen.
  HIT="$(grep -rnE "AppStore\b" --include="*.swift" "$SOURCES/Screens" | head -1)"
  [ -n "$HIT" ] || { echo "** LSP NOT CHECKED ** no screen uses AppStore"; exit 0; }
  FILE="${HIT%%:*}"; REST="${HIT#*:}"; LINE="${REST%%:*}"; TEXT="${REST#*:}"; BEFORE="${TEXT%%AppStore*}"
  RESULT="$(python3 scripts/swift-lsp-query definition "$WT/$FILE" "$LINE" "$((${#BEFORE} + 1))" --root "$WT" 2>&1)"
  case "$RESULT" in
    *"/Store/"*) echo "** LSP READY **" ;;
    *) echo "** LSP NOT READY ** $FILE:$LINE did not resolve:"; echo "$RESULT" ;;
  esac
' >"$LOG" 2>&1 &
echo "building in the background (pid $!): $LOG"
echo "navigation is ready when the log prints ** LSP READY **"
