# Segmented

A choice of one from a few, shown side by side. Source: `web/src/ui/components/segmented.tsx`. Added to this copy on 2026-12-10, ahead of the design system.

## When to use

Use it for two to four short options where seeing them all at once helps: Changes or File, the operating system, an agent's harness, Today, Tomorrow or Next week. With more options, or long ones, use a menu.

## What you provide

- `Segmented`: an `aria-label` naming the choice; `size` (`default` or `sm`); `wide` to fill the row with equal segments.
- `Segment`: `selected`, `onClick` and the label. It is a button, so one segment can open a dialog (the "Date…" choice opens a calendar).

## Appearance

A `background` strip with a `border` hairline, `radius-lg` corners and 2px padding. Each segment is 12px text at weight 500 in `muted-foreground` with `radius-md` corners. The chosen segment has an `elevated` fill, a `border-strong` hairline and `foreground` text. The default size is 32px tall, and 44px below 768px. `sm` is 24px tall with 11px text, for a panel's header.

## Do and don't

- Don't mark the chosen segment with sage or a tick; the fill says it.
- Don't build a choice from separate buttons or a hand-made strip.
