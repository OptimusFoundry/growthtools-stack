---
description: Creates or reuses an iOS worktree under .claude/worktrees/ and warms its Swift language server index with a background build, so that the ios-* agents get working code navigation from their first call.
argument-hint: <name> [base-ref]
allowed-tools: Bash(.claude/scripts/ios/ios-worktree-warm.sh:*), Bash(.claude/scripts/ios/swift-lsp-query.py:*), Bash(git worktree:*), Bash(tail:*)
---

Set up an iOS worktree with a warm and verified index for sourcekit-lsp, the Swift language server. In this file, LSP (Language Server Protocol) means code navigation through that server.

## Steps

1. Run `.claude/scripts/ios/ios-worktree-warm.sh $ARGUMENTS`. The arguments are the worktree name and an optional base ref.
2. The script creates `.claude/worktrees/<name>` on the branch `wt/<name>`. The branch starts from the HEAD of the main checkout, or from the base ref if you gave one.
3. The script starts a background `xcodebuild build` in the worktree and then an LSP self-check. It returns at once, and the build and the check run on in the background.
4. Tell the user the worktree path and the branch. Tell them that LSP is cold until `<worktree>/.warm-build.log` prints `** LSP READY **`.
5. Until that line appears, do not dispatch `ios-supervisor` or its `ios-*` agents into the worktree. With a cold index, those agents fall back to text search.

## Readiness

The ready signal is `** LSP READY **`, not `BUILD SUCCEEDED`. The built-in `LSP` tool of Claude Code drives one shared sourcekit-lsp process. That process fails cross-file `goToDefinition`, `findReferences` and `hover` in this repo, even with a fresh build. A separate sourcekit-lsp process on the same root resolves them.

After the build, the warm script runs `.claude/scripts/ios/swift-lsp-query.py` on a known cross-file symbol. The symbol is `AppStore`, which `Screens/YouPresenter.swift` uses and `Store/AppStore.swift` declares. The script writes `** LSP READY **` only if that query resolves.

## Cross-file Swift navigation

For cross-file Swift navigation, run `.claude/scripts/ios/swift-lsp-query.py` in the shell, not the built-in `LSP` tool. Each agent that you dispatch into the worktree gets a brief with its goal, scope, constraints and done check. Add this instruction and command to that brief:

```
.claude/scripts/ios/swift-lsp-query.py <hover|definition|references|documentSymbol|workspaceSymbol> \
  <file> <line> <character> [--root <worktree>/ios] [--query <name>]
```

The script prints a JSON result on stdout. On a failure or a timeout, it prints `{"error": "..."}`.

The built-in `LSP` tool still works for `hover` and `documentSymbol` inside one file. Only cross-file queries fail.

If a new Claude Code version comes out, test one cross-file query with the built-in tool. If the query resolves, tell the user that this workaround is no longer needed.

## Why a build and not an index copy

sourcekit-lsp resolves the files of a worktree only from IndexStore units that a build made against the absolute paths of that worktree. A copy of the index of the main checkout leaves every cross-file query in the worktree unresolved. The background build makes units that resolve. The global Swift and Clang module cache makes this build much faster than a cold build.

## Next steps

After the worktree is ready, follow this order:

1. Run `ios-plan-writer` to write the plan.
2. For a medium (M) or large (L) plan, run `ios-plan-critic`.
3. Dispatch `ios-supervisor` on the plan. It runs the plan and commits.
4. Finish the branch.

Make every change to the Swift code in `ios/` through `ios-supervisor` and its agents, not by hand. Their gates run the build, the tests and the review on each change.
