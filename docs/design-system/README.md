# Outpost design system

This is a text copy of the Outpost design system, exported on 2026-12-09. The design system
itself (a Claude artifact kept by the owner) is the source: it also holds the rendered component
cards, fonts and marks, which are not copied here. When it changes, this copy is replaced from a
new export, not edited by hand. Two notes in the export about code that has since caught up (the
Outpost palette and the older button style) were left out.

These changes were made here ahead of the design system, on 2026-12-09, as the owner decided
them. The code follows them, and the next export should carry them:

- Seven text colours were moved to reach 4.5:1 contrast (`muted-foreground`, `faint-foreground`,
  `success`, `warning`, `danger`, `plum` and `term-note`; nine values across the two themes).
- Sizes on phones: rows, fields and menu items are 44px tall below 768px.
- A count badge for counts on icons ([components/CountBadge.md](components/CountBadge.md)).
- Shadows come in three steps, by kind of floating layer.
- Backdrops come in two strengths, 30% and 60%.
- A segmented control for a choice of one from a few ([components/Segmented.md](components/Segmented.md))
  (2026-12-10).
- Sage also marks the chosen thing, what is working now, and the first series in a meter or chart. Icons
  and labels that are simply there (folders, a machine's mark, an agent's initial) are grey (2026-12-10).
- No button is fully round: the ones floating over a conversation and the remove mark on a thumbnail take
  the standard corners (2026-12-10).
- The spacing notes in `tokens.json` were corrected to the current button (6px gap and 10px padding; 4px
  and 8px for small) (2026-12-10).
- Below 12px there are four type sizes (11.5px, 11px, 10px and 9px), small labels are in sentence case, and no corner is
  smaller than 4px (2026-12-10).

Where this and the code disagree, this is the target. [tokens.json](tokens.json) holds every
token with its values in Boring light and Boring dark and a note on its use.

Outpost runs Claude Code, Codex or Gemini on your own machine and lets you pick up the session from a phone, desktop app or browser. The interface is a quiet, dense console: panels and rows, not bubbles. Build with these rules.

## Content fundamentals

- Prefer an icon to text, and one short word to two or three. If an icon can carry a control, use the icon alone and put the full phrase in its `aria-label` and tooltip. Where words are needed, use one: "Fork", "Add", "Cancel", "Remove".
- Longer labels are for menu items and for the rare action a single word would leave unclear.
- Write labels and titles in sentence case. Only column heads and sidebar headings are uppercase, and CSS does that.
- Address the person as "you" and name the product "Outpost". Example: "Sessions you start on this machine show up here."
- Give a page a title and no subtitle. A section says something only when it is empty: "No sessions yet", "Add your first machine".
- State what happened and what happens next, plainly: "Your machines could not be loaded. Trying again." "Setup cancelled. Your first prompt is saved."
- Never claim more than is known. A command that ended without a result is "Outcome unknown", never done. A queued message is "Queued for agent", not delivered.
- End a menu label with an ellipsis only when it opens another step: "Fork…", "Custom…".
- Show machine facts in mono: paths, branch names, versions, times.
- No emoji in the interface. The one place for humour is the optional status line under a working run.

## Colour

- The palette is Boring: plain black and white. Zinc neutrals on white in Boring light, neutrals on true black in Boring dark. These are the only two themes.
- Page ground is `background`. Raise lists, dialogs, menus and settings groups on `card`. Use `elevated` for input fills, button fills and hover. The sidebar sits on `sidebar`.
- Text is `foreground`. Secondary text is `muted-foreground`. Keep `faint-foreground` for hints and placeholders only; a time beside a message and a side note such as "No output." count as hints. A control is never faint, however small. Every text colour reaches 4.5:1 on `background`, `card`, `elevated` and `sidebar` in both themes.
- Sage is the one brand hue kept. Use `accent` for the primary action's text, the input focus border, link underlines and the on switch; for the chosen thing (a chosen row's `accent-subtle` fill, a chosen tab's underline, a tick in a menu, an open card's border); for what is working right now (the working dot, a spinner, the writing cursor); and as the first colour in a meter or chart; `accent-strong` is its hover step; put `on-accent` on any accent fill. Use it nowhere else. Hover never turns a border sage: a card or row under the pointer takes an `elevated` fill.
- Status hues (`success`, `warning`, `danger`, `info`) are saturated against the neutral ground. Never let colour carry a state alone: pair it with a dot and a word (StatusPill) or an icon (Callout).
- Tinted fills are the status colour at 10% (icon tiles) or 5% with a 20% border (callouts).
- Code sits on `code` in `code-foreground`. Syntax uses `plum` for keywords, `info` for names, `success` for strings and `danger` for deletions.
- The terminal has its own `term-*` set. Do not use those outside a terminal.
- The terminal's 16 ANSI colours are terminal data, set in the terminal's own code, not tokens.
- Never hard-code a hex; every colour comes from a token.

## Type

- IBM Plex Sans for everything, IBM Plex Mono for code, paths and times. Weights 400, 500 and 600 only.
- Body is `body` (14px). Controls and settings rows are 13px (`control`). Most secondary text is 12px (`caption`, `description`).
- Page titles use `page-title`, or `page-title-compact` on phones. Dialog titles use `dialog-title`. Headings are weight 600.
- Column heads use `column-head`: 10px, uppercase, tracked. Do not track or uppercase anything else.
- Below 12px there are four sizes and no others: 11.5px (`hint`) for hints and small mono lines; 11px for small labels and chips; 10px for column heads and the smallest marks in a row (a tag, a key hint, a chart label); 9px inside a count badge only.
- A small label above or beside a value (a machine tile's name, "Confirm this code") is 11px, weight 500, `faint-foreground`, in sentence case.

## Density and shape

- Corners are `radius-md` 4px, `radius-lg` 6px, `radius-xl` 8px and `radius-2xl` 10px. Buttons, inputs and menu items take `radius-lg`; dialogs, menus, callouts and settings groups take `radius-xl`; list cards take `radius-2xl`. Only dots, switches and avatars are fully round; a button never is, even one floating over content. Nothing has a corner smaller than 4px.
- Buttons are 28px tall, 24px small. Inputs are 32px. Icons are 14px and control text is 13px.
- Below 768px, rows, fields and menu items are 44px tall so a thumb can hit them. Buttons keep their size. From 768px up, fields and rows are 32px. A field's text is 13px at every width; it is not enlarged on phones (the page asks the browser not to zoom on focus).
- Buttons are quiet: a `border` hairline and a very subtle `elevated` fill. No coloured outlines and no solid colour fills. Only the text colour says primary (`accent`) or destructive (`danger`).
- A state is a dot and a word, with no capsule around it.
- A count on the corner of an icon is a count badge: neutral, and red only where the count means trouble. No other colour.
- Forms are settings lists: a label, its value, a hairline. A field gets a box of its own only when it is somewhere to write at length.
- A step in a conversation is a row down a rule, not a card. Cards are for containers and for things waiting on you.
- Spacing follows a 4px step. `space-2` is the default gap, `space-4` pads dialog bodies and settings rows, `space-5` pads list rows.
- Edges are 1px `border` hairlines. Shadows are for floating layers only; nothing on the page itself casts one. There are three steps: `shadow-sm` for tooltips, `shadow-lg` for popovers and buttons that float over content, `shadow-2xl` for dialogs, sheets, menus, panels and toasts.

## States and motion

- Focus: a 2px solid `foreground` outline, offset 2px. Inputs instead take an `accent` border and a 3px ring of `accent` at 15%.
- Hover: buttons and rows fill with `elevated`; a button's border steps to `border-strong`.
- Disabled: 50% opacity, no pointer events.
- Motion is short and functional: 140 to 220ms, ease-out, opacity and small offsets only. Honour reduced motion.
- Backdrops dim the page with black at one of two strengths: 60% behind a dialog, which must be answered; 30% behind a sheet, a side panel or the phone drawer, where the page stays readable. The full-screen image viewer alone uses 85%.

## Iconography

- Icons are Lucide (the `lucide-react` package in the web app): 24px grid, 2px stroke, round caps. Draw them at 14px in buttons and 16px in menus, tiles and callouts.
- The Icons asset group holds the Lucide files the repository commits for the iOS app. They are single-ink black, so tint them with a mask or use the package for other colours.
- Program and provider marks come from Simple Icons and each vendor's own file; they are not part of this system.
- The Outpost mark has a light and a dark version. Show the light one in Boring light and the dark one in Boring dark, 32px with a 21% corner, beside the word "Outpost" in `wordmark`. Never recolour or redraw it.

## Components

One note per component is in [components/](components/). Each names its source file in `web/src` and its props.

## Not synced

- Skipped variables: `--color-success-strong`, `--color-danger-strong` and `--color-info-strong` (they use `color-mix()`), and the `--color-*` Tailwind aliases, which only repeat the tokens above.
- Spacing is Tailwind's default scale as the code uses it; `index.css` declares no spacing variables. Shadows and motion timings are not tokens.
- The marketing site's separate palette in `site/src/styles/base.css` (16 `light-dark()` variables) is not included.
- Fonts are the five TTF files committed for the iOS app; the web app loads the same faces from `@fontsource`.
- Not copied: third-party marks (`web/public/harness`, `web/public/brand/google-g.png`, iOS provider and Simple Icons sets), app icon PNG sets, screenshots under `docs/` and `site/`.
- The icon-first, one-word label rule is newer than the code, which still has many two and three word button labels.
- The component notes cover: Button (`web/src/ui/components/button.tsx`), Input (`ui/components/input.tsx`), Dialog (`ui/components/dialog.tsx`), Segmented (`ui/components/segmented.tsx`), DropdownMenu (`ui/components/dropdown-menu.tsx`), CountBadge (`web/src/components/CountBadge.tsx`, added here), StatusPill, IconTile, Callout, Logo, ListCard, PageHeader, SettingsList (`web/src/components/`), FormSection (`components/FormField.tsx`).
