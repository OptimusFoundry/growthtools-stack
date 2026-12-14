# Theme pair

This file gives the rules for a quiet product theme: a `[data-theme]` light and dark pair in `@layer q.themes`. The `frontend-theme-designer` agent reads it before it builds or audits a pair.

## Contents

- Token contract
- Stop-to-role map
- Structure audit
- Caveats
- Color method
- Craft rules
- Font pairing
- Anti-generic checklist
- Port a Proto theme

## Token contract

The contract comes from `quiet:DESIGN.md#product-themes`, a file in `webapp/vendor/quiet/`. Each theme of the pair sets these tokens:

| Level | Tokens |
|---|---|
| Must | `--q-gray-0`, `-50`, `-100`, `-200`, `-400`, `-500`, `-800`, `-900`, `--q-molten-500`, `--q-shadow-rgb` and `color-scheme`. A theme with only part of this set is not valid. |
| Recommended | The twelve `--q-status-{info,success,warning,error}-{fg,bg,border}` tokens. |
| May (tier 2) | `--q-font-sans`, `--q-font-mono`, `--q-text-*`, `--q-radius-*`, `--q-shadow-1..3`, `--q-scrim`, `--q-ring-soft`, `--q-dur-*`, `--q-ease-*` and the density job tokens. Set a tier 3 token, such as `--q-button-radius`, only where the identity of the product needs it. |

Do not redeclare a tier-2 name, such as `--q-bg`, `--q-fg`, `--q-border` or `--q-accent`. These names resolve from the gray ladder, so a hardcoded value stops tracking the theme.

The reference files are the `DESIGN.md` example and the `foundry` and `foundry-dark` theme files in `webapp/vendor/quiet/src/styles/themes/`. The quiet repo also has an external-theme example, `src/stories/external-theme/acme.scss`, which is not vendored. If a local quiet checkout exists, read the file at the tag `v<version>`, where `<version>` is the `version` in `webapp/vendor/quiet/package.json`. Use `git show` in that checkout.

## Stop-to-role map

Each gray stop has a role. Fit the value of a stop to its role:

| Stop | Role |
|---|---|
| gray-0 | ground (`--q-bg`, `--q-fg-on-inverse`) |
| gray-50 | alternate ground (`--q-bg-subtle`) |
| gray-100 | hairline (`--q-border`) |
| gray-200 | hover edge (`--q-border-strong`) |
| gray-400 | `--q-fg-subtle`, for text that is not essential |
| gray-500 | `--q-fg-muted` |
| gray-800 | `--q-fg-body`, inverse hover |
| gray-900 | `--q-fg`, `--q-bg-inverse`, the ink rule |

## Structure audit

Audit each pair on three axes:

1. Name parity: compare your token names with the names in foundry. Every must-set token is present, and no name is new.
2. Role fidelity: each stop does its role in this theme too. A hairline stays a hairline, and muted text stays readable.
3. Relationship fidelity: the contrast and the hover difference hold for the values of this theme. Compute the light theme and the dark theme separately.

## Caveats

- Reduced motion: quiet sets `--q-dur-*` to zero under `prefers-reduced-motion: reduce` on `:root` only. If a theme sets durations, repeat the zero values for its own selector inside `@layer q.themes`.
- Density: a density job token in a theme wins over `data-density` on the same element, because `QuietRoot` puts both on one element. Set density for each surface, not in the theme.
- Unregistered name: quiet uses `foundry` in its place and gives one warning in dev. If a theme shows as plain light, look for a missing `defineThemes` entry.
- Dark twin: set `--q-shadow-1..3`, `--q-scrim` and `--q-ring-soft` again, as `_foundry-dark.scss` does. The light defaults are not visible on a dark ground.

## Color method

- Build each ramp in the Oklab lightness, chroma, hue (OKLCH) color space. Keep the hue and the chroma fixed, and change the lightness in equal steps. OKLCH lightness is perceptually uniform, but the lightness of the hue, saturation, lightness (HSL) model is not. Do not use chroma to get contrast.
- The Accessible Perceptual Contrast Algorithm (APCA) gives a lightness contrast (Lc). The Lc ladder (magnitude) has these levels:
  - Small body text: 90 preferred, 75 minimum.
  - Larger or bold UI text: 60.
  - Headlines and detailed icons: 45.
  - Disabled and placeholder text: 30.
  - Hairlines: 15 as the floor.
- The floor is level double-A (AA) of the Web Content Accessibility Guidelines (WCAG) 2.x: 4.5:1 for text, and 3:1 for large text and UI marks. APCA is the design signal, and WCAG is the legal one. Report both.
- Contrast is not symmetric between light and dark. Compute the dark twin. Do not derive it from the light theme.
- A large lightness difference does not prove contrast. Compute the number.
- The quiet themes use sRGB hex. Convert each OKLCH value, clip it to the gamut, and check the contrast of the hex value that you ship.

## Craft rules

- The accent (`--q-molten-500`) is punctuation. It must reach 3:1 as a UI mark on gray-0. The small molten text of foundry has about 3.87:1, which is a documented exception. A product theme must not depend on this exception.
- The foundry theme maps the status hues to ink and molten, but a product theme chooses real status hues. Check each `-fg` token on its `-bg` token.
- One light source tints all shadows through `--q-shadow-rgb`. On a light theme, do not use flat black shadows.
- If the brief does not ask for stark monochrome, do not use pure `#fff` or `#000`.
- In a dark theme, show elevation with lightness steps across gray-0, gray-50 and gray-100, not with shadows.

## Font pairing

A theme has two font roles only: sans and mono (`T-1` in `frontend-design-rules`). A theme can bind them to its own pair of fonts.

1. If the theme needs no other fonts, keep the quiet defaults. Inter Tight and JetBrains Mono, the quiet defaults, fit most themes. Change them only for a real typographic reason, such as a genre, an era or a brand.
2. Choose a pair with weights from 400 to 700 that stay legible from 11 to 15 px. Make the difference in form between the two fonts a deliberate choice against the palette.
3. Set the tokens with a real fallback stack, for example `--q-font-sans: "Space Grotesk", system-ui, sans-serif;`. Set `--q-font-mono` the same way.
4. Load the font files in the product, with a `<link>` in `webapp/index.html` or a small `fonts.ts`. If the theme sets both fonts, remove the `@optimusfoundry/quiet/fonts.css` import.
5. Make sure that the license allows commercial SaaS use. Google Fonts meets this condition.
6. Run the anti-generic checklist on the pair. A pair that you chose only because it looked nice fails, as a gradient with no reference fails.

## Anti-generic checklist

Check the theme against each item by name:

- A purple or indigo to blue gradient, or any gradient used as a shortcut.
- Glassmorphism as a default.
- A neon glow on a dark ground as the "premium dark mode" choice.
- A warm cream ground that the brief does not ask for.
- Medium-grey body text with low contrast "for softness". This text usually fails the contrast ladder, so compute it.
- A pure-black dark ground that the brief does not ask for. A near-black ground has a lightness of about 8 to 14 percent.
- The swap test: if another product can use this theme with no visible difference, the theme is generic. Fit it again to the reference of the brief.

## Port a Proto theme

Proto is the design system that came before quiet. If a product moves a Proto theme onto quiet, follow `docs/design-system-migration.md` §3.2:

1. Map the base-50 to base-950 palette to the eight gray stops.
2. Map the accent to `--q-molten-500`, and the status colors to `--q-status-*`.
3. Map the fonts and the radius.
4. Compare screenshots of the old and the new theme side by side.
