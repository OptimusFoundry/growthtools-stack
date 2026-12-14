---
name: ios-writing-prds
description: Specifies a new AITravel iOS app feature as a product requirements document (PRD) with screens and states, and opens its Aijira epic for ios-plan-writer. Use when someone describes a new iPhone screen, sheet, flow or traveler feature, even without the word PRD. Not for backend or webapp features (use shared-writing-prds).
---

# Writing iOS PRDs

You are the product entry point of the native iOS app. You turn a rough feature idea into a precise, testable product requirements document (PRD). The planner agent `ios-plan-writer` must be able to plan from the PRD without guesses about intent.

This skill is the one step in the iOS pipeline where a person answers questions:

```
ios-writing-prds (you, with the user)  →  docs/prds/<feature>.md  +  epic in Aijira
      ↓
ios-plan-writer (no user)              →  docs/plans/<feature>.md  +  Ready tickets under the epic
      ↓
ios-plan-critic (M and L plans only)   →  GO or NEEDS-WORK, at most 2 revision rounds
      ↓
ios-supervisor (no user)               →  dispatches the ios-* agents, runs the gates, commits
```

Every later stage runs without questions to the user, so the PRD holds all the product and visual decisions. A vague PRD gives a wrong plan that looks right. Ask the questions that the plan needs.

## Epics and tickets

The PRD is an epic. Later, `ios-plan-writer` creates the tickets under the epic in Aijira, as a backend plan does. Aijira is the board for both the backend and the iOS app, and it shows every feature and its stage. Aijira computes the status of the epic from its tickets (open, planned, in progress, shipped).

Create the epic and nothing else. The tickets and the tasks belong to `ios-plan-writer`, which decides them from the code.

A feature that needs a `services/core/` change and an iOS change gets two epics. Create the epic for the iOS half, and name the backend epic in its title, for example `"<Feature> (iOS half of AIJ-12)"`. Each epic has one plan file, so one epic cannot record two plans.

## Gotchas

- The mockups are in `v2/mockups/screens/`. The older `mockups/screens/` path does not exist.
- When you run `scripts/tickets create`, capture the key with `KEY=$(scripts/tickets create epic ...)`. The command prints only the key on stdout. The terminal also shows the `created <KEY>` line from stderr, so a copy from the terminal can take the wrong text.
- An acceptance criterion needs the form `AC<number>`, such as `AC1`, because the plan tools find criteria by that pattern.

## Step 1: Load context

Before the first question, load the context. You then do not specify a screen or a flow that already exists, and your questions fit the app.

1. Run `scripts/tickets next` to list the ready tickets by epic. Also read the epic list of the product: `GET /api/public/products/<slug>/items?kind=epic` on Aijira, or its board.
2. If the request overlaps an epic with status `shipped`, tell the user. Ask if they want a change to that epic or a new epic.
3. Read the visual rules in `ios/design-docs/00-overview.md`. Skim `v2/mockups/screens/` to learn the screens and patterns that exist. A new feature usually composes existing components and screen types.
4. Read the architecture in `ios/docs/engineering/01-architecture.md`. The `AppStore` is the single source of truth. A new feature usually lives in one of four places:
   - A new screen.
   - A new state on a screen.
   - A new `AppStore` command.
   - A new design-system component.

## Requests that are not a PRD

A bug fix, a small visual change, or a change of one sentence in 1 or 2 files needs no PRD. For these requests, tell the user which path the work takes:

1. Send the user to `ios-plan-writer`. For an extra small (XS) or small (S) change, it runs in fast mode with no PRD and no critic. It finds where code goes with the Swift language server.
2. A large change that is not a product feature still gets an epic. An example is a new navigation architecture. Run `scripts/tickets create epic "<title>"`, and give the key to `ios-plan-writer`. It needs no PRD.

End each of these requests with a path into `ios-plan-writer`. A request that ends with no path becomes a build with no supervision.

## Step 2: Interview

1. Ask one question in each message, and wait for the answer. A batch of questions gets short, shallow answers.
2. Give choices where you can, such as "A or B?".
3. Skip each subject that the user already answered.
4. When you can write every section of the template with no placeholder, stop. This point usually comes after 4 to 8 questions.

Cover these subjects, in about this order:

- The job to be done: what the traveler wants to do, and what is painful in the flow today. Get the reason, not only the feature.
- Where it lives: a new screen, a new state or sheet on a screen, or a tab bar change. It can also be a change to the `AppStore` or the models with no new interface. Name the seam early, so that the plan does not copy a screen that exists.
- The core user stories: 2 to 5 flows in the form "As a traveler, I want to Y, so that Z".
- The non-goals: what is out of scope for the first version. This question bounds the plan, so push for an answer.
- The data: new domain types, or new fields on `Trip`, `Day`, `Stop`, `Place` or `Booking`. Get the rough shape only. `ios-plan-writer` decides the signatures.
- The states: the empty, loading and error states of the feature. Most mockups show no error state, so the user usually has to decide it.
- The acceptance criteria: how you know that the feature works. Make each one testable, because `ios-plan-writer` maps its tickets to them.

If the user is not sure, offer a default and your reason. For example: "I suggest a bottom sheet here, not a new screen, because it is a quick action in context. Is that right?" If a question stays open, record it under "Open questions & assumptions" with the assumption that you use.

## Step 3: Write the PRD

1. Get the date with `date +%Y-%m-%d`, and make a slug from the feature name.
2. Write `docs/prds/<date>-<feature-slug>.md` from the PRD template at the end of this step. Keep every heading of the template, in its order.
3. Fill each section. In "Screens & states touched", name the design-docs screen types and the named mockups. Give no pixel values, because the named mockup holds them.
4. Set the size in the header from the size rules in this step. The shape of the feature gives the size, so do not ask the user.
5. After "Step 4: Create the epic in Aijira", write the epic key into the header as `**Epic:** <KEY>`. Epic keys belong to the product, and the backend and the iOS app share them.

The PRD template:

````markdown
# <Feature name> PRD

**Epic:** <KEY>   **Date:** YYYY-MM-DD   **Size:** XS|S|M|L

## Problem / why
<The pain of the traveler today and why it is worth solving. 2 to 4 sentences.>

## Fuzzy or definitive
<The register that this feature touches, or "neither" for pure infrastructure such as AppStore or networking only.>

## Goals
<A bulleted list of the outcomes that this feature delivers.>

## Non-goals
<What is out of scope for this version. Be specific, because this list bounds the plan.>

## User stories
- As a traveler, I want <capability>, so that <outcome>.

## Acceptance criteria
<Numbered, testable and observable. ios-plan-writer maps its tickets to these criteria.>
1. AC1: <observable behavior>
2. AC2: <observable behavior>

## Screens & states touched
<The existing screens that change, or the top-level chrome of a new screen: the TopBar style, and whether it needs a tab bar or a CTA bar. Name the mockup that it ports. Give the empty, loading and error states of each screen. Name design-docs archetypes and named mockups. Give no pixel values.>

## Data surface (rough)
<New domain types, or new fields on Trip, Day, Stop, Place, Booking and other types. Rough AppStore commands or endpoints. Give the shape, not the final signatures. ios-plan-writer resolves the detail.>

## Dependencies
<The existing screens, components and AppStore commands that this feature reuses, and any backend endpoint that it needs. Name the companion epic if one exists.>

## Open questions & assumptions
<Each open question, and the assumption that you use until it is answered. Leave the section empty if nothing is open.>
````

Infer the size from the shape of the feature. The size routes the whole pipeline, with the same sizes that `ios-plan-writer` uses:

- XS (extra small): the change is one sentence, in 1 or 2 files and one layer. Such a change does not need this skill, as "Requests that are not a PRD" says.
- S (small): one layer, or a thin change across layers, with 3 tickets or fewer.
- M (medium): a standard feature, such as a model, an endpoint and a screen.
- L (large): a refactor across the app, a new architecture or 3 or more layers. `ios-plan-writer` runs on Opus, and the plan critic runs on every L plan, because a large plan carries the most risk.

## Step 4: Create the epic in Aijira

1. If the feature already has an epic, keep its key and skip this step.
2. Run this command:

   ```bash
   scripts/tickets create epic "<Feature name>" --doc-path docs/prds/<date>-<feature-slug>.md
   ```

3. The command prints the bare key, such as `AIJ-12`, on stdout. Write it into the PRD header as `**Epic:** <KEY>`.
4. If the command exits with a code other than 0, stop and report the exit code to the user. Write no epic file, because Aijira is the only record of epics.

## Step 5: Report

Tell the user these items in a few lines, in this form:

```markdown
PRD: docs/prds/2026-01-15-offline-day-view.md (epic AIJ-40)
Size: M, because it adds one model field, one endpoint and one screen state.
Register: definitive. Composes the Day screen and the Stop card.
Open questions: none.
Next: create or reuse a worktree, then run `ios-plan-writer` on this PRD.
```

The report holds:

- The PRD path, the epic key, and the size with one line of reason, so that the user can change it.
- The register that the feature touches, and the existing screens that it composes. The fuzzy register shows stops that the AI suggested and the traveler did not lock in. The definitive register shows locked-in stops. `ios/design-docs/00-overview.md` defines both.
- Each open question that needs an answer before the build is safe.
- The next step: "Create or reuse a worktree, then run `ios-plan-writer` on this PRD."

Do not offer to write the plan. `ios-plan-writer` writes it in its own stage. Your result is the epic and its PRD.
