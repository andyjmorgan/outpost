# Outpost design system

The rules, the tokens and a note per component for Outpost's interface. There is one look, in two
themes: Boring light and Boring dark.

- [tokens.json](tokens.json) holds every colour, type style, spacing step and corner, with its
  value in each theme and a note on its use.
- [components/](components/) has a note per component.
- `web/src/designRules.test.ts` checks the rules that a search can check. It also checks this copy
  against the code: every colour here is the stylesheet's, and every source file a note names exists.

Where this and the code disagree, this is the target. A design decision is written here in the
change that makes it, and a rule a search can check is added to the test.

This is a text copy of the design system the owner keeps as a Claude artifact, which also holds the
rendered component cards, fonts and marks. It was exported on 2026-12-09. Decisions made since are
listed under [Ahead of the design system](#ahead-of-the-design-system), for the next export to carry.

Outpost runs Claude Code, Codex or Gemini on your own machine and lets you pick up the session from a phone, desktop app or browser. The interface is a quiet, dense console: panels and rows, not bubbles. Build with these rules.

## Content fundamentals

- Prefer an icon to text, and one short word to two or three. If an icon can carry a control, use the icon alone and put the full phrase in its `aria-label` and tooltip. Where words are needed, use one: "Fork", "Add", "Cancel", "Remove".
- Longer labels are for menu items and for the rare action a single word would leave unclear.
- A shortened label keeps its full phrase as the control's `aria-label` where the word alone does not say what it acts on: "Retry" is "Retry fetch", "Add" is "Add a machine".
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
- Text is `foreground`. Secondary text is `muted-foreground`.
- Keep `faint-foreground` for hints and placeholders. A time beside a message and a side note such as "No output." count as hints. A control is never faint, however small.
- Every text colour reaches 4.5:1 on `background`, `card`, `elevated` and `sidebar` in both themes.
- Sage is the one brand hue kept. `accent` has four kinds of use and no others:
  - the primary action's text, a link's underline, an input's focus border and the on switch;
  - the chosen thing: a chosen row's `accent-subtle` fill, a chosen tab's underline, a tick in a menu, an open card's border;
  - what is working right now: the working dot, a spinner, the writing cursor;
  - the first colour in a meter or chart.
- `accent-strong` is the hover step of `accent`. Put `on-accent` on any accent fill.
- Something that is simply there is grey, not sage: a folder, a machine's mark, an agent's initial.
- Hover never turns a border sage: a card or row under the pointer takes an `elevated` fill.
- Status hues (`success`, `warning`, `danger`, `info`) are saturated against the neutral ground. Never let colour carry a state alone: pair it with a dot and a word (StatusPill) or an icon (Callout).
- Tinted fills are the status colour at 10% (a chip, a changed line, the bar that says a session needs you) or 5% with a 20% border (callouts). The changed words inside a changed line are 30%, and a tinted bar that is a link steps to 15% under the pointer. No other strengths.
- Code sits on `code` in `code-foreground`. Syntax uses `plum` for keywords, `info` for names, `success` for strings and `danger` for deletions.
- The terminal has its own `term-*` set. Do not use those outside a terminal.
- The terminal's 16 ANSI colours are terminal data, set in the terminal's own code, not tokens.
- Never hard-code a hex; every colour comes from a token.

## Type

- IBM Plex Sans for everything, IBM Plex Mono for code, paths and times. Weights 400, 500 and 600 only.
- Body is `body` (14px). Controls and settings rows are 13px (`control`). Most secondary text is 12px (`caption`, `description`).
- Page titles use `page-title`, or `page-title-compact` on phones. Dialog titles use `dialog-title`. Headings are weight 600.
- Column heads use `column-head` and sidebar headings use `sidebar-heading`: 10px, uppercase, tracked. Do not track or uppercase anything else.
- Below 12px there are four sizes and no others: 11.5px (`hint`) for hints and small mono lines; 11px for small labels and chips; 10px for column heads and the smallest marks in a row (a tag, a key hint, a chart label); 9px inside a count badge only.
- A small label above or beside a value (a machine tile's name, "Confirm this code") is `small-label`: 11px, weight 500, `faint-foreground`, in sentence case.

## Density and shape

- Corners are `radius-md` 4px, `radius-lg` 6px, `radius-xl` 8px and `radius-2xl` 10px. Buttons, inputs and menu items take `radius-lg`; dialogs, menus, callouts and settings groups take `radius-xl`; list cards take `radius-2xl`. Only dots, switches, avatars, count badges, meter bars and a sheet's grab handle are fully round; a button never is, even one floating over content. Nothing has a corner smaller than 4px.
- Buttons are 28px tall, 24px small. Inputs are 32px. Icons are 14px and control text is 13px.
- Below 768px, rows, fields, segmented controls and menu items are 44px tall so a thumb can hit them. Buttons keep their size, with two exceptions: an icon button alone at the end of a row (its menu) takes a 44px square, and a page header's actions become 32px icon buttons. From 768px up, fields and rows are 32px. A field's text is 13px at every width; it is not enlarged on phones (the page asks the browser not to zoom on focus).
- Buttons are quiet: a `border` hairline and a very subtle `elevated` fill. No coloured outlines and no solid colour fills. Only the text colour says primary (`accent`) or destructive (`danger`).
- A state is a dot and a word, with no capsule around it.
- A count on the corner of an icon is a count badge: neutral, and red only where the count means trouble. No other colour.
- Forms are settings lists: a label, its value, a hairline. A field gets a box of its own only when it is somewhere to write at length.
- A step in a conversation is a row down a rule, not a card. Cards are for containers and for things waiting on you.
- Spacing follows a 4px step. `space-2` is the default gap, `space-4` pads dialog bodies and settings rows, `space-5` pads list rows.
- Edges are 1px `border` hairlines. Shadows are for floating layers only; nothing on the page itself casts one. There are three steps: `shadow-sm` for tooltips, `shadow-lg` for popovers and buttons that float over content, `shadow-2xl` for dialogs, sheets, menus, panels and toasts.

## States and motion

- Focus: a 2px solid `foreground` outline, offset 2px. Inputs instead take an `accent` border and a 3px ring of `accent` at 15%; a box that wraps an input takes the same when the input has focus.
- Hover: buttons and rows fill with `elevated`; a button's border steps to `border-strong`.
- Disabled: 50% opacity, no pointer events.
- Motion is short and functional: 140 to 220ms, ease-out, opacity and small offsets only. Honour reduced motion.
- Backdrops dim the page with black at one of two strengths: 60% behind a dialog, which must be answered; 30% behind a sheet, a side panel or the phone drawer, where the page stays readable. The full-screen image viewer alone uses 85%.

## Iconography

- Icons are Lucide (the `lucide-react` package in the web app): 24px grid, 2px stroke, round caps. Draw them at 14px in buttons and 16px in menus and callouts.
- The Icons asset group holds the Lucide files the repository commits for the iOS app. They are single-ink black, so tint them with a mask or use the package for other colours.
- Program and provider marks come from Simple Icons and each vendor's own file; they are not part of this system.
- The Outpost mark has a light and a dark version. Show the light one in Boring light and the dark one in Boring dark, 32px with a 21% corner, beside the word "Outpost" in `wordmark`. Never recolour or redraw it.

## Components

One note per component is in [components/](components/). Each names its source file in `web/src` and what you give it:

- In `web/src/ui/components/`: [Button](components/Button.md), [Input](components/Input.md), [Dialog](components/Dialog.md), [DropdownMenu](components/DropdownMenu.md), [Segmented](components/Segmented.md).
- In `web/src/components/`: [StatusPill](components/StatusPill.md), [CountBadge](components/CountBadge.md), [Callout](components/Callout.md), [Logo](components/Logo.md), [ListCard](components/ListCard.md) (with the rows that sit on the page), [PageHeader](components/PageHeader.md), [SettingsList](components/SettingsList.md), [FormSection](components/FormSection.md).

## Not in tokens.json

- `--color-success-strong`, `--color-danger-strong` and `--color-info-strong`, which are mixed with `color-mix()`, and the `--color-*` Tailwind aliases, which only repeat the tokens.
- Spacing is Tailwind's default scale as the code uses it; `index.css` declares no spacing variables.
- Shadows, backdrops, heights and motion timings are rules on this page, not tokens.
- The marketing site's separate palette in `site/src/styles/base.css` (16 `light-dark()` variables).
- Fonts are the five TTF files committed for the iOS app; the web app loads the same faces from `@fontsource`.
- Third-party marks (`web/public/harness`, `web/public/brand/google-g.png`, the iOS provider and Simple Icons sets), app icon PNG sets, and screenshots under `docs/` and `site/`.

## Toasts

Source: `web/src/main.tsx`. The dismiss control is placed in `web/src/index.css`.

A toast for something made out of sight can offer the one action that shows it: "Group created" with Show groups, while Activity is grouped by status. The action never happens unasked, and it is left out when there is nothing to switch. A toast waits for a dialog to close; under one it could not be pressed.

A toast can be dismissed. An X sits in the row, after Open when the toast has one, with the accessible name Dismiss. It is the small icon-button shape, `radius-lg`, never a circle. Loading toasts have no dismiss control; they leave when the work finishes. Swiping the toast away still works. Dismissing it does not remove the note from Inbox.

## Ahead of the design system

- Add and Edit agent share the wider Profile dialog, with Create for a new agent and schedules available after creation. Edit keeps one inline schedule list in Triggers, independent saves and wakes on global Triggers. See [Dialog](components/Dialog.md#edit-agent).

The owner decided these after the export of 2026-12-09. The code follows them, and the next export should carry them.

- A pick can end with one action that makes a new choice, under a hairline, and New session's Group picker ends with "New group…": [SettingsList](components/SettingsList.md) (2026-12-22).
- New group… from New session opens the name dialog over it, the one place a dialog opens over another: [Dialog](components/Dialog.md#new-session) (2026-12-22).
- An open session's menu has Move to group after Rename, the same as an Activity row's: [DropdownMenu](components/DropdownMenu.md) (2026-12-22).
- A group made away from Activity is announced by a "Group created" toast, with Show groups while Activity is grouped by status: [Toasts](#toasts) (2026-12-22).
- An open question in Inbox can be handed to the one agent chosen in Preferences, from a button with that agent's name; handed over it reads "With Navi" and offers only Take back: [Sidebar navigation](sidebar-navigation.md#inbox-labs) (2026-12-18).
- An open question in Inbox has Snooze, with a session reminder's times; snoozed, it leaves the waiting list and the count until then: [Sidebar navigation](sidebar-navigation.md#inbox-labs) (2026-12-18).
- With Inbox on in Labs, the Inbox icon carries one `info` count of open questions plus unread notes (`99+` above 99, growing away from the icon) in place of the 6px spot, and CountBadge gains the `info` tone for it: [CountBadge](components/CountBadge.md), [Sidebar navigation](sidebar-navigation.md#inbox-labs) (2026-12-18).
- The Inbox icon's count is `warning` while a question is open and `info` when only unread notes are waiting, and CountBadge gains the `warning` tone for it: [CountBadge](components/CountBadge.md), [Sidebar navigation](sidebar-navigation.md#inbox-labs) (2026-12-19).
- A named agent's question is a card in Inbox under a Questions filter, answered with radios, a note and an explicit Answer, never on a pick: [Sidebar navigation](sidebar-navigation.md#inbox-labs) (2026-12-18).
- In the asker's chat a filed question is an "Asked you" row on its own rule, and its answer is a bubble from "You" with what the agent received folded under it: [Conversation messages](conversation-messages.md#a-question-from-the-agent) (2026-12-18).
- With Claude artifacts on in Labs (off by default, 2026-12-28), a call that makes or changes a Claude artifact is a "Created artifact" row on its own rule, with its title and "Open on claude.ai", not the tool's JSON; web only so far: [Conversation messages](conversation-messages.md#an-artifact-from-the-agent) (2026-12-22, awaiting the owner's decision).
- With Claude artifacts on in Labs, an artifact has a Preview of what it was made from, drawn in a sandboxed frame in a tall dialog, and a session's side pane lists its artifacts in an Artifacts tab, with the machine setting named when there are none: [Conversation messages](conversation-messages.md#the-preview) (2026-12-22, awaiting the owner's decision).
- Tool call inputs and responses that are JSON objects or arrays render in a readonly syntax-highlighted folding tree with Raw/Tree and Copy controls: [Conversation messages](conversation-messages.md#tool-json) (2026-12-17).
- On iOS, Inbox questions follow the web: the tray carries one count (`warning` while a question
  is open, `info` for unread notes alone), All, Questions and Unread sit in the segmented picker,
  and a question page stacks its options as outline rows (sage outline and text when picked) with
  a note and an outline Answer; several questions on one card are stacked, not tabbed. Snooze,
  hand-over and Drop are in the toolbar's More menu: [Sidebar navigation](sidebar-navigation.md#inbox-labs) (2026-12-19).
- On iOS, Inbox is a tray in the drawer foot in place of the Notes bell, a native list with
  neutral swipes to mark read and dismiss, and a note page with its actions in the glass toolbar:
  [Sidebar navigation](sidebar-navigation.md#inbox-labs) (2026-12-18).
- With Inbox on in Labs, Inbox is an icon in the sidebar footer row between Triggers and Machines, with a 6px `info` spot while notes are unread, not a heading at the top of the sidebar: [Sidebar navigation](sidebar-navigation.md#inbox-labs) (2026-12-17).
- A toast has a Dismiss control, an X in the row after Open, so it can be put away without waiting or opening it: [Toasts](#toasts) (2026-12-15).
- With Inbox on in Labs, Inbox replaces the footer Notes bell and holds durable agent notifications, review notes and fired reminders (with read messages kept for 7 days and unread count on the badge) while approvals stay in Needs you and unread idle worker sessions keep their `info` spot on Activity and the sidebar: [Sidebar navigation](sidebar-navigation.md#inbox-labs) (2026-12-15).
- In New session on web and iOS, the agent usage hint shows the tightest window's reset time (`· resets in …`) alongside its remaining percentage when available: [Dialog](components/Dialog.md#new-session) (2026-12-15).
- A sent info note shows the bell and “Notified you” in `info`, with the message and rule still neutral. See [Conversation messages](conversation-messages.md#a-note-from-the-agent) (2026-12-15).
- On iOS, Activity cards from 768pt up have no ⋯ button: their actions are the long-press menu: [ListCard](components/ListCard.md#cards-on-activity) (2026-12-13).
- On iOS, editing surfaces (New session, the agent editor, Preferences) are native forms of system controls, and the workspace collapses to a drill-in row rather than an Expand toggle: [Dialog](components/Dialog.md#new-session) (2026-12-14).
- On iOS, a native form's page is `elevated` in Boring light, so its white groups stand clear without hairlines; it stays `background` in Boring dark: [SettingsList](components/SettingsList.md#on-ios) (2026-12-14).
- On iOS the sidebar foot is one glass capsule of Usage, Notes and a Settings menu holding Triggers, Machines and Preferences, and the iPad sidebar has no rail: [Sidebar navigation](sidebar-navigation.md#footer) (2026-12-12).
- Arrange on Activity on a phone: an inverted toggle in the header that shows grips on rows and group headings, which drag on first touch: [ListCard](components/ListCard.md#arranging-on-a-phone) (2026-12-12).
- New session gives the prompt an 800px dialog on desktop and the full visible window on phones, with a collapsible workspace. See [Dialog](components/Dialog.md#new-session) (2026-12-12).

- A neutral "Last seen" divider and a local reading position per conversation in the web and desktop canvas: [Conversation messages](conversation-messages.md#last-seen) (2026-12-11).

- Seven text colours were moved to reach 4.5:1 contrast: `muted-foreground`, `faint-foreground`, `success`, `warning`, `danger`, `plum` and `term-note`; nine values across the two themes (2026-12-09).
- Rows, fields and menu items are 44px tall below 768px (2026-12-09).
- A count badge for counts on icons: [CountBadge](components/CountBadge.md) (2026-12-09).
- Shadows come in three steps, by kind of floating layer (2026-12-09).
- Backdrops come in two strengths, 30% and 60% (2026-12-09).
- A segmented control for a choice of one from a few: [Segmented](components/Segmented.md) (2026-12-10).
- Sage also marks the chosen thing, what is working now, and the first colour in a meter or chart. Icons and labels that are simply there (a folder, a machine's mark, an agent's initial) are grey, and hover never turns a border sage (2026-12-10).
- No button is fully round (2026-12-10).
- A control is never in the faint grey (2026-12-10).
- Below 12px there are four type sizes, small labels are in sentence case, and no corner is smaller than 4px (2026-12-10).
- A field's text is 13px at every width (2026-12-10).
- Button labels were cut to an icon or one word, with the full phrase kept as the accessible name (2026-12-10).
- The icon tile is no longer a component. A list row starts with a plain mark, with no tinted box behind it (2026-12-10).
- Tinted fills are 5%, 10% or 30% only (2026-12-10).
- A choice of agent is an `AgentPick` menu with each agent's mark, Most headroom first above a hairline, in settings rows too: [SettingsList](components/SettingsList.md) (2026-12-10).
- Machine software has a compact Update action beside the Outpost version, followed by a restart confirmation: [Button](components/Button.md#machine-updates) (2026-12-10).
- Outpost wakes use the agent-message layout with a clock, "Outpost" and "Wake", showing and copying the reminder without its notification envelope: [Conversation messages](conversation-messages.md) (2026-12-11).
- The time under a message adds the date once the message is from another day: [Conversation messages](conversation-messages.md) (2026-12-29).
- A `notify_operator` call is drawn as the note, on its own rule outside the folded run: [Conversation messages](conversation-messages.md#a-note-from-the-agent) (2026-12-11).
- Sidebar agents sit together above Activity: the Agents heading, all favorites centered three per row, active agents, then a divider chevron for idle agents (down to expand, up to collapse). Selecting an idle agent reveals it by expanding the list, without promoting it among active agents: [Sidebar navigation](sidebar-navigation.md) (2026-12-11).
- The sidebar stays one width. Its footer is one row of icon controls — Usage, Triggers, Machines, Preferences and Notes — with hover and focus tooltips. The phone drawer shares the row: [Sidebar navigation](sidebar-navigation.md#footer) (2026-12-11).
- The Terminals menu is pinned above the footer and grows upward, so its chevron points up to expand and down to collapse. Agents stays down to expand and up to collapse. Hide the entire section when there are no open terminals or discoverable tmux sessions: [Sidebar navigation](sidebar-navigation.md#terminals) (2026-12-11).
- With Activity grouped by Groups, the sidebar's Activity list shows each group with something open under a heading that folds with the page, its chevron down to expand and up to collapse: [Sidebar navigation](sidebar-navigation.md#activity-groups) (2026-12-11).

Two things in the export were left out of this copy because the code had already caught up: its notes on the Outpost palette and on the older button style. The spacing notes in `tokens.json` were corrected to the current button (6px gap and 10px padding; 4px and 8px for small).
- Activity can be grouped by status or by the person's own groups, from a Group menu on its header whose button shows the current choice ("Status", "Groups") with no chevron. Sessions in no group come first without a heading. A group's heading carries a summary on its right, a menu, and a waiting dot while folded: [ListCard](components/ListCard.md#rows-on-the-page) (2026-12-11).
- A menu can open one level of submenu, with what makes a new choice last: [DropdownMenu](components/DropdownMenu.md) (2026-12-11).
- Activity can show sessions as cards, from a Rows/Cards toggle on its header, from a tablet up. It is the one exception to "rows, not cards": [ListCard](components/ListCard.md#cards-on-activity) (2026-12-11).
- A session can be dragged onto a group on Activity: the whole row is the handle, the copy that follows has a `border-strong` hairline and no shadow, and the group under it fills with `elevated`: [ListCard](components/ListCard.md#dragging-into-a-group) (2026-12-11).
- Groups on Activity are in the person's order: a group's heading is dragged by a hover grip in its gutter, a 2px `foreground` line shows where it lands, and its menu has Move up, Move down and Complete all…. A group's heading shows no time: [ListCard](components/ListCard.md#reordering-groups) (2026-12-12).
- An Activity card leads with the agent's mark, with the same working dots, ! and task count as a row, and keeps the flag on the right beside its menu. A session whose machine is reconnecting shows no working dots, on rows and cards: [ListCard](components/ListCard.md#cards-on-activity) (2026-12-11).
