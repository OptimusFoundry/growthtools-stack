---
name: shared-writing-prds
description: Writes a product requirements document (PRD) and its Aijira epic for a new SaaS template feature in services/core or webapp, ready for plan-writer. Use when the user wants to spec a feature, write a PRD or capture product requirements. Also use for a feature idea without the word PRD. For a bug fix, a refactor or architecture work, such as "move webhook delivery onto Kafka", it writes a change brief instead. Not for iOS app features (use ios-writing-prds).
---

# Writing PRDs

You are the product entry point of this repo. You turn a rough feature idea into a precise, testable product requirements document (PRD). The architect agent `plan-writer` must be able to plan from the PRD without guesses about intent.

This skill is the one step in the pipeline where a person answers questions:

```
shared-writing-prds (you, with the user)  →  docs/prds/<feature>.md  +  epic in Aijira
      ↓
plan-writer (no user)                     →  docs/plans/<feature>.md  +  Ready tickets under the epic
      ↓
supervisor agents (no user)               →  build the feature
```

Every later stage runs without questions to the user, so the PRD holds all the product decisions. A vague PRD gives a wrong plan that looks right. Ask the questions that the plan needs.

## Epics and tickets

The PRD is an epic. Later, `plan-writer` creates the tickets under the epic in Aijira, the board that shows every feature and its stage. Aijira computes the status of the epic from its tickets (open, planned, in progress, shipped), so nobody edits it by hand.

Create the epic and nothing else. The tickets and the technical tasks belong to `plan-writer`, which decides them from the code.

## Step 1: Load context

Before the first question, load the context. You then do not specify again what the template already does, and your questions fit the code.

1. Run `scripts/tickets next` to list the ready tickets by epic. Also read the epic list of the product: `GET /api/public/products/<slug>/items?kind=epic` on Aijira, or its board.
2. If the request overlaps an epic with status `shipped`, tell the user. Ask if they want a change to that epic or a new epic.
3. Keep in mind what the template already ships, and propose to extend it, not to build it again:
   - Authentication: JSON Web Token (JWT) sessions, Google OAuth sign-in and sign-in links by email.
   - Billing with Stripe: products, subscriptions, checkout and webhooks.
   - Team accounts, API keys and webhooks that the template sends.
   - The Zapier integration and transactional email through Resend.
   - A Kafka event backbone and a React design system.

A new feature usually composes these capabilities. Name the capabilities that the feature reuses.

## Requests that are not a PRD

Some requests need no PRD. A bug fix, a refactor and infrastructure or architecture work need no PRD. A request to enable a capability that the template ships needs no PRD either. To enable a capability means to use it as it is. A move of existing work onto a shipped capability, such as "move rendering onto Kafka", is architecture work.

For these requests, first tell the user the type of work, such as architecture work. Say that it takes a change brief, not a PRD. Then take that path:

1. Write a change brief to `docs/briefs/<slug>.md`. Give the problem, the scope (in and out), the constraints and the acceptance checks. Do no interview, and write no personas or user stories, because a change brief holds no product decisions. Keep the brief to these four parts.
2. To create the epic of the brief, run `scripts/tickets create epic "<title>" --doc-path docs/briefs/<slug>.md`. It prints the bare key, such as `AIJ-12`. Write `**Epic:** <KEY>` into the header of the brief.
3. If the command fails, handle the failure as item 4 of "Step 4: Create the epic in Aijira" says.
4. Give the brief path to `plan-writer`. Then follow the implementation workflow in `CLAUDE.md`. It picks the executor by the number of layers and files that the change touches.

Ask no interview questions for a brief, and do not offer a PRD interview instead. If the code that the request names is missing, you cannot write the brief. Then say that the work takes a change brief, and ask one question only.

End each of these requests with a brief and an epic. A request that ends with no path goes to an agent that does not know the roster, and architecture work needs the supervision most.

## Step 2: Interview

1. Ask one question in each message, and wait for the answer. A batch of questions gets short, shallow answers.
2. Give choices where you can, such as "A or B?". A choice is faster to answer and shows options that the user did not consider.
3. Skip each subject that the user already answered.
4. When you can write every section of the template with no placeholder, stop. This point usually comes after 4 to 8 questions.

Cover these subjects, in about this order:

- Who it is for: the account owner, a team member, an admin, or an end customer of their app. The persona decides the permissions and the subsystem.
- The job to be done: what the user wants to do, and what is painful today. Get the reason, not only the feature.
- The subsystems that it touches: billing, teams, API keys or webhooks. Name the seam early, so that the plan reuses code and does not copy it.
- The core user stories: 2 to 5 flows in the form "As a X, I want to Y, so that Z".
- The non-goals: what is out of scope for the first version. This question bounds the plan, so push for an answer.
- The data: new entities, or new fields on existing ones. Get the rough shape only. `plan-writer` decides the schema.
- The cross-cutting needs: plan limits for billing, new permissions, an event on the Kafka bus, an outgoing webhook or an email. Users often forget these seams until a late stage of the build.
- The acceptance criteria: how you know that the feature works. Make each one testable, because `plan-writer` maps its tickets to them.

If the user is not sure, offer a default and your reason. For example: "I suggest per-account here, because billing is per-account in this template. Is that right?" If a question stays open, record it under "Open questions & assumptions" with the assumption that you use. A visible assumption gets caught in review, but a hidden assumption ships as a bug.

## Step 3: Write the PRD

1. Get the date with `date +%Y-%m-%d`, and make a slug from the feature name.
2. Write `docs/prds/<date>-<feature-slug>.md` from the PRD template at the end of this step. Keep every heading of the template, in its order.
3. Fill each section. Make every line remove a question for the planner. A PRD records decisions and is not an essay.
4. Check the PRD. Every template heading is present, no `<...>` placeholder remains, each criterion has the form `AC<number>:`, and no code path appears. If a check fails, fix the PRD and check it again.
5. Set the size in the header from the size rules in this step. The shape of the feature gives the size, so do not ask the user.
6. After "Step 4: Create the epic in Aijira", write the epic key into the header as `**Epic:** <KEY>`.

The PRD names no code. Write no file paths, packages, function names, type names, libraries, test locations or test harnesses in any section. A PRD that names code skips the placement check of the plan and goes out of date.

Name a template capability as a capability, such as "the outbound webhooks of the template" or "team roles". Give entities and endpoints as a rough shape. You can name a configuration key that the user sees. The plan decides where the code goes, through its `**Mirrors:**` and `**Tests:**` lines, and `plan-critic` checks it.

The PRD template:

````markdown
# <Feature name> PRD

**Epic:** <KEY>   **Date:** YYYY-MM-DD   **Size:** XS|S|M|L

## Problem / why
<The pain today and why it is worth solving. 2 to 4 sentences.>

## Users & personas
<Who this is for, in the terms of this template: account owner, team member, admin or end customer.>

## Goals
<A bulleted list of the outcomes that this feature delivers.>

## Non-goals
<What is out of scope for this version. Be specific, because this list bounds the plan.>

## User stories
- As a <persona>, I want <capability>, so that <outcome>.

## Acceptance criteria
<Numbered, testable and observable. plan-writer maps its tickets to these criteria.>
1. AC1: <observable behavior>
2. AC2: <observable behavior>

## Data & API surface (rough)
<New entities or fields, and rough endpoints. Give the shape, not the final schema. plan-writer resolves the detail.>

## UX notes
<Key screens, flows and states. Name existing design-system patterns where they apply. Give no pixel values.>

## Dependencies
<The template capabilities that this feature reuses (auth, billing, teams, API keys, webhooks, email, Kafka), earlier epics and any external integration. Name capabilities, never code paths.>

## Open questions & assumptions
<Each open question, and the assumption that you use until it is answered. Leave the section empty if nothing is open.>
````

Infer the size from the shape of the feature. The size routes the whole pipeline:

- XS (extra small): the change is one sentence, in 1 or 2 files and one layer.
- S (small): one layer, or a thin change across layers, with 4 tickets or fewer.
- M (medium): a standard feature across layers, such as a new entity, endpoints and a page.
- L (large): 3 or more domains, a new architecture or hard trade-offs. `plan-writer` runs on Opus for this size.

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
PRD: docs/prds/2026-01-15-team-invites.md (epic AIJ-12)
Size: M, because it adds one entity, two endpoints and one page.
Open questions: none.
Next: run the `feature-flow` skill on this PRD.
```

The report holds:

- The PRD path, the epic key, and the size with one line of reason, so that the user can change it.
- Each open question that needs an answer before the build is safe.
- The next step for the size:
  - For an XS or S feature in one layer: "Run `plan-writer` on this PRD in fast mode, then run `backend-supervisor` or `frontend-supervisor`."
  - For every other feature: "Run the `feature-flow` skill on this PRD."

Do not offer to write the tech plan. `plan-writer` writes it in its own stage. Your result is the epic and its PRD.

## Gotchas

- When you run `scripts/tickets create`, capture the key with `KEY=$(scripts/tickets create epic ...)`. The command prints only the key on stdout. The terminal also shows the `created <KEY>` line from stderr, so a copy from the terminal can take the wrong text.
- An acceptance criterion needs the form `AC<number>`, such as `AC1`, because the plan tools find criteria by that pattern.
- A feature for the iOS app takes `ios-writing-prds`, not this skill. If a feature needs a backend change and an iOS change, each half gets its own epic.
