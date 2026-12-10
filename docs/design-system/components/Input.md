# Input

A single-line text field on an `elevated` fill: 32px tall, and 44px below 768px. Its text is 13px at every width. Source: `web/src/ui/components/input.tsx`.

## When to use

Use it where someone writes a value: a session name, a branch, a search. For choosing or toggling a setting, use a SettingsList row instead, which has no box.

## What you provide

- Any input attribute: `value`, `onChange`, `placeholder`, `disabled`, `readOnly`, `type`.
- A visible label or an `aria-label`. The component draws none.
- `inputClassName` is exported for elements that need the same look.

## States

Focus shows an `accent` border and a 3px ring of `accent` at 15%. Placeholders use `faint-foreground`. Disabled is 50% opacity.

## Do and don't

- Don't enlarge the text on phones. The page asks the browser not to zoom when a field takes focus.
- A box that wraps an input (an icon and a search field, say) takes the same border, fill and focus ring, on the box.
