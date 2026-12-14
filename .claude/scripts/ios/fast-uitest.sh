#!/usr/bin/env bash
#
# fast-uitest.sh — run the full UI test suite: a parallel pass, then one serial run of each test that
# the parallel pass did not report as passed.
#
# Why two passes: with Xcode 27, a parallel `xcodebuild test` can hang with no output. It can stop near
# the end of the suite or before the first test. This script detects the silence, ends that run and
# gives the rest to `scripts/ios test --ui`, which reads the .xcresult bundle. If the parallel pass
# always hangs on your machine, run `scripts/ios test --ui` directly.
#
# Usage:
#   .claude/scripts/ios/fast-uitest.sh            # 7 workers
#   WORKERS=5 STALL_SECS=120 .claude/scripts/ios/fast-uitest.sh
#
# The project, the scheme, the simulator and the Xcode version come from .harness/config.json
# (scripts/ios env). Do not run it beside scripts/gate ios, because both use the same simulator.
#
# Exit code: 0 only if every test passed in one of the two passes.
set -uo pipefail

ROOT="$(git rev-parse --show-toplevel 2>/dev/null)" || { echo "fast-uitest: not inside a git repo" >&2; exit 1; }
cd "$ROOT"
APP_ENV="$(python3 scripts/ios env)" || exit 1
app() { printf '%s\n' "$APP_ENV" | sed -n "s/^$1=//p"; }
PROJECT="$(app project)"; SCHEME="$(app scheme)"; DEST="$(app destination)"
UITESTS="$(app uitests)"; TARGET="$(basename "$UITESTS")"
DEVELOPER_DIR="$(app developer_dir)"; export DEVELOPER_DIR
WORKERS="${WORKERS:-7}"
STALL_SECS="${STALL_SECS:-240}"

WORKDIR="$(mktemp -d)"
LOG="$WORKDIR/parallel.log"
trap 'rm -rf "$WORKDIR"' EXIT

echo "fast-uitest: parallel pass (${WORKERS} workers)"
: > "$LOG"
xcodebuild -project "$PROJECT" -scheme "$SCHEME" -destination "$DEST" \
  -parallel-testing-enabled YES -parallel-testing-worker-count "$WORKERS" \
  CODE_SIGNING_ALLOWED=NO COMPILATION_CACHE_ENABLE_CACHING=YES test "-only-testing:$TARGET" >>"$LOG" 2>&1 &
XCPID=$!
while kill -0 "$XCPID" 2>/dev/null; do
  sleep "${POLL_SECS:-15}"
  if [ $(($(date +%s) - $(date -r "$LOG" +%s 2>/dev/null || date +%s))) -gt "$STALL_SECS" ]; then
    echo "fast-uitest: no output for ${STALL_SECS}s; ending the parallel pass"
    kill -9 "$XCPID" 2>/dev/null
    pkill -9 -f "${TARGET}-Runner" 2>/dev/null
    break
  fi
done
wait "$XCPID" 2>/dev/null

python3 - "$UITESTS" "$LOG" > "$WORKDIR/rest.txt" <<'PYEOF' || exit 1
import pathlib, re, sys
sys.path.insert(0, "scripts/lib")
import ios
declared = {t for f in pathlib.Path(sys.argv[1]).rglob("*.swift") for t in ios.declared_tests(f.read_text())}
log = pathlib.Path(sys.argv[2]).read_text(errors="ignore")
passed = {m.replace(".", "/", 1) for m in re.findall(r"Test case '([\w.]+)\(\)' passed", log)}
print("\n".join(sorted(declared - passed)))
print(f"fast-uitest: {len(declared & passed)} of {len(declared)} tests passed in parallel", file=sys.stderr)
PYEOF

REST=()
while IFS= read -r t; do [ -n "$t" ] && REST+=("$t"); done < "$WORKDIR/rest.txt"
[ "${#REST[@]}" -eq 0 ] && { echo "fast-uitest: every test passed"; exit 0; }
echo "fast-uitest: serial run of the other ${#REST[@]}"
python3 scripts/ios test "${REST[@]}" --ui
