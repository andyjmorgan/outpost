# SettingsList

Settings rows: a label, its value, a hairline. Source: `web/src/components/SettingsList.tsx`.

## When to use

Use it for every form that sets preferences or options. A field gets a box of its own only when it is somewhere to write at length.

## What you provide

- The group around the rows. It is not a component: give a `div` the classes `divide-y divide-border rounded-xl border border-border bg-card` (a `card` surface, a `border`, `radius-xl` corners and a hairline between rows). Inside a dialog, which is already on `card`, leave out `bg-card`.
- `Row`: `label` (13px, `muted-foreground`), optional `hint` (one sentence, shown under the row in `hint`), and the value as children, right-aligned.
- `Pick`: a boxless native select. `label` (for screen readers), `value`, `onChange`, `options` as `[id, text]` pairs, and `disabled`, `danger` or `mono`.
- `FilterPick`: the same props. Past 8 options it opens a menu with a filter box; the chosen option has an `accent-subtle` fill and a tick.
- `action` on either: one thing that makes a new choice, as a `label` ending in an ellipsis and `onSelect`. It comes last, under a hairline: "New group…". In the native select it is an option after an `<hr>`; in the menu it is an item with a plus, below the list, and stays in view while the list scrolls. Choosing it never changes the value.
- `AgentPick` (`web/src/components/AgentPick.tsx`): a choice of agent, used in place of `Pick` wherever one is chosen. The row shows the chosen agent's mark and name; the menu lists each agent with its mark, and Most headroom first, with a grey gauge, above a hairline.
- `Switch`: `label`, `on`, `onChange`, `disabled`. 32 by 18px; `accent` when on, `border-strong` when off.
- `plain`: the class for a right-aligned boxless text input in a row.

## On iOS

Editing surfaces on iOS (New session, the agent editor, Preferences) are a native `Form` of system controls through `outpostForm` in `ios/Outpost/Sources/Design/Colors.swift`, in place of these rows. iOS draws no hairline around a form's group, so in Boring light the page under the groups is `elevated`, which leaves the white groups clear of it, as in the system's own Settings. In Boring dark the page stays `background`. This is the one place a page sits on `elevated`.

## Do and don't

- Labels are short and sentence case: "Quiet mode", "Permissions".
- A hint says what the setting does, not how to use the control.
- Don't put a bordered input in a row.
- At most one `action` on a pick, and only for making a new choice of the kind the pick lists.
