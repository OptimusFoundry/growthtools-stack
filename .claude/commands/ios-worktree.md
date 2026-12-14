---
description: Creates or reuses an iOS worktree under .claude/worktrees/ and warms its Swift language server index with a background build, so that the ios-* agents get working code navigation from their first call.
argument-hint: <name> [base-ref]
allowed-tools: Bash(.claude/scripts/ios/ios-worktree-warm.sh:*), Bash(scripts/swift-lsp-query:*), Bash(git worktree:*), Bash(tail:*)
---

Set up an iOS worktree with a warm index for sourcekit-lsp, the Swift language server. In this file, LSP (Language Server Protocol) means code navigation through that server.

## Steps

1. Run `.claude/scripts/ios/ios-worktree-warm.sh $ARGUMENTS`. The arguments are the worktree name and an optional base ref. The worktree is `.claude/worktrees/<name>` on the branch `wt/<name>`.
2. The script starts a background build and returns at once. Tell the user the worktree path, the branch and the log path, `<worktree>/.warm-build.log`.
3. Navigation is cold until the log prints `** LSP READY **`. `** WARM BUILD OK **` is not enough, because the script checks one cross-file symbol after the build.
4. Until that line appears, do not dispatch `ios-supervisor` into the worktree. With a cold index, its agents fall back to text search.
5. If the log prints `** LSP NOT READY **`, report the lines after it.

## Cross-file Swift navigation

The built-in `LSP` tool drives one server for the whole session. That server reads the index settings only when it starts, so its cross-file queries can return nothing. `scripts/swift-lsp-query` starts a fresh server for each call:

```
scripts/swift-lsp-query <hover|definition|references|documentSymbol|workspaceSymbol> \
  <file> <line> <character> [--root <worktree>] [--query <name>]
```

It prints a JSON result. On a failure or a timeout, it prints `{"error": "..."}`. `hover` and `documentSymbol` inside one file also work with the built-in tool.

## Next steps

1. Plan the work with the `feature-flow` skill. For a small change, dispatch `plan-writer` with `fast mode`.
2. `feature-flow` dispatches `ios-supervisor` for each slice. For a small change, dispatch it yourself with the ticket keys.

Make every change to the Swift code in `ios/` through `ios-supervisor`, not by hand. Its gate runs the build, the tests and the review.
