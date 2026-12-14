---
name: ios-design-system-rules
description: Lists the ten design-system rules for the native iOS app. They cover token tiers, semantic tokens, composition primitives, glass, Dynamic Type, the accent color, motion, visual character, token parity and the foundation barrier. Use when the task writes, edits or reviews code in ios/AppTemplate/DesignSystem/ (Tokens, Modifiers, Components, Composition). Also use it for any iOS screen or component that uses design tokens.
---

# iOS design-system rules

This skill is the checklist for the design system of the Swift app in `ios/AppTemplate/DesignSystem/`. Each rule ends with a pointer (`→ path#anchor`) to the section of the product docs that holds the reason and the worked example. If a rule does not settle your case, or you need the example code, read that section.

`ios-code-reviewer` checks every rule in this file. A violation is a review failure.

## Rules

- **DS-1** Raw values live only in the primitive tier (`DesignSystem/Tokens/Primitive.swift`). The semantic tier (`ColorRole`, `Spacing`, `Radius`, `Shadow`, `Motion`, `Typography`) names each value by its role. Keep component tokens local to their component, and add few of them. `→ ios/docs/engineering/05-design-system.md#1-the-three-tier-token-architecture-the-core-fix`
- **DS-2** Screens, components and modifiers use semantic tokens only. Do not use a raw primitive or a literal color, size or spacing. A literal value does not change when its token changes. `→ ios/design-docs/00-overview.md#the-visual-non-negotiables`
- **DS-3** Build each screen from `Modifiers/`, `Components/` and `Composition/` (`ScreenScaffold`, `ScreenSection`, `RhythmSpacer`, `ActionBar`). A component takes its data as arguments and holds no `AppStore`. Use these primitives for chrome, glass and spacing instead of inline code. Then every screen keeps the same structure. `→ ios/docs/engineering/05-design-system.md#9-composition-primitives-the-shell`
- **DS-4** Use glass (system Liquid Glass through `.glassChrome()`) only on floating chrome: the tab bar, the top bar, the action bar, the sheet handle and overlay chips. Content stays opaque: cards, rows, a sheet at rest and the primary input get no glass. Do not put glass on glass, because stacked glass blurs the content under it. `→ ios/design-docs/00-overview.md#the-visual-non-negotiables`
- **DS-9** Support Dynamic Type everywhere. Each type role maps to a text style that scales, and each one-off metric uses `@ScaledMetric`. Text gets no fixed point size and no fixed frame. The layout must hold at AX5, the largest accessibility text size. `→ ios/docs/engineering/05-design-system.md#4-typography--dynamic-type-first`
- **DS-10** Use one accent color, and use it sparingly. It marks the one thing that matters, such as the primary action or the selected state. Use it at most twice on a screen. The accent is not a card fill and not a chrome color, because then it no longer marks one thing. `→ ios/design-docs/06-judgment.md#j-2-color-roles--pick-by-role-never-by-value`
- **DS-11** Keep motion restrained. Use the `Motion.*` tokens with one critically damped ease-out curve. A tap responds in 100 ms or less, and a screen has at most one continuous motion. Use a spring only for one scoped reward. With Reduce Motion on, motion falls back to a simpler form. `→ ios/design-docs/06-judgment.md#j-9-motion--considered-never-bouncy`
- **DS-12** Give the design a point of view: one deliberate signature in type pairing, color or motion, not the system defaults. Then run the slop scan, the anti-slop checklist in `06-judgment.md`. Each choice that the scan flags needs a reason. `→ ios/design-docs/06-judgment.md#j-13-craft--soul--the-anti-slop-rules`
- **DS-13** Keep token parity. Copy each primitive by hand, one to one, from `mockups/foundations/foundations.css`, and cite its source line. The token-parity test checks each value. If you change a value, update the primitive and its test assertion in the same commit. `→ ios/docs/engineering/05-design-system.md#2-token-parity--drift-free-primitives`
- **DS-14** Respect the foundation barrier. Before you build a screen on a new design-system surface, `ios-code-reviewer` must review that surface and its render snapshots must pass. `→ ios/docs/engineering/05-design-system.md#10-the-foundation-barrier--build-it-right-then-lock`

The rule IDs skip DS-5 to DS-8 on purpose. Keep each ID as it is, because reviews and plans cite them.

## Gotchas

- The pointers name files in the product repo. This harness repo has no `ios/` folder, so `scripts/harness/skill-pointer-check` skips the pointers here and checks them only in a product.
- A value in `foundations.css` is the source of truth for its primitive. If the Swift value and the CSS value differ, fix the Swift value. To change the design, change both values and the parity test in one commit.

## Report a violation

When you flag a violation, cite the rule ID and the code, so that a reviewer can check the finding. A finding such as "glass looks off" gives the reviewer nothing to check.

```text
DS-4: glass on a card at rest in TripCardView
```
