# Plan critic checks

This file holds the checks that `plan-critic` does on the cards of one slice (Slice `k`). The one optional `audit-checker` also reads it. Paths are relative to the repository root.

## Rules for every check

- Read the plan head: `sed -n '1,/^## Tickets$/p' <plan>`. It holds the shared contract of the epic. Read the acceptance criteria (ACs) of Slice `k` in the product requirements document (PRD) or the change brief.
- Fetch the cards of the slice in one call: `scripts/tickets show --epic <KEY> --view critic --slice <S>`.
- Ground each finding in a checkable artifact: an AC number, a named field or type, a line in the plan, or a ticket key.
- Tag a style or thoroughness remark `style`. `plan-critic` drops these, because they do not change what the build produces.
- Leave out a missing file, mock, signature, test case or expected value. The Go compiler, `scripts/check` and the `CARD GAP` reply of a builder (its report that a card lacks a fact) catch these in seconds.
- Leave out what earlier checks proved. `scripts/plan-flow-check` proved that every node, edge and AC of the flow map has a card. `scripts/plan-dag` proved dependency order and package disjointness. `scripts/plan-lint` proves ticket keys, rule IDs, AC citations, `### Callers` mapping, `## Files` existence, `path#Symbol` mirrors and migration versions.
- Edit nothing. The checks only read.

## Check 1: fidelity to the plan head

1. For each AC of Slice `k`, find the cards that deliver it. `plan-lint` proves only that a card cites each AC.
2. Compare the behavior of those cards with the AC and with the shared contract in the plan head. A card that omits or contradicts the behavior is a Blocker.

## Check 2: cross-layer wire agreement

1. Compare the backend handler DTOs and the store and contract types of Slice `k` with its frontend types. The frontend types are the TypeScript interfaces and the Mock Service Worker (MSW) stubs. If the slice has iOS cards, also compare their DTO fields and request keys.
2. They must agree on field names, field types and the error-to-status mapping. A drift is a Blocker.

## Check 3: stale contracts

1. Find each card that the fetch marks `[STALE_CONTRACT]`. Its `contract_version` is lower than the `blueprint_version` of the epic.
2. Each stale card is a Blocker. The fix is to refresh the card against the current plan head.

## Severity

Each Blocker names the ticket keys to patch and the exact fix. A Blocker is one of these findings:

- A `plan-lint` error.
- An AC of Slice `k` whose cards omit or contradict the behavior in the plan head.
- A wire type, field or status mismatch across layers.
- A card with a stale contract.

Every other finding with an artifact behind it is a Note. A Note does not change the verdict.

## Checker output

The optional `audit-checker` returns the findings in this form, Blockers first:

```markdown
**Findings:** <count of Blockers>, <count of Notes>
- Blocker | <ticket key or plan line> | <artifact: AC, field, type or line> | <exact fix>
- Note | <ticket key or plan line> | <artifact> | <suggested fix> | style (only for a style remark)
```

If a check finds nothing, write `none` for it.
