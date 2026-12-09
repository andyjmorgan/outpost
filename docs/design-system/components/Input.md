# Input

A single-line text field, 32px tall on an `elevated` fill. Source: `web/src/ui/components/input.tsx`.

## When to use

Use it where someone writes a value: a session name, a branch, a search. For choosing or toggling a setting, use a SettingsList row instead, which has no box.

## What you provide

- Any input attribute: `value`, `onChange`, `placeholder`, `disabled`, `readOnly`, `type`.
- A visible label or an `aria-label`. The component draws none.
- `inputClassName` is exported for elements that need the same look.

## States

Focus shows an `accent` border and a 3px ring of `accent` at 15%. Placeholders use `faint-foreground`. Disabled is 50% opacity.
