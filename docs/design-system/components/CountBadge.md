# CountBadge

A small count on the corner of an icon. Source: `web/src/components/CountBadge.tsx`. Added to this copy on 2026-12-09, ahead of the design system.

## When to use

Use it where an icon stands for several things and the number matters: filters applied, background jobs on a session, machines offline, changed files on a tab. A count beside a word is plain text, not a badge.

## What you provide

- `children`: the number.
- `tone`: `neutral` (the default) or `danger`. Use `danger` only where the count means trouble, such as machines offline.
- `ground`: `background` (the default) or `sidebar`, the surface behind the badge, so the gap around it matches.
- `className` for position. The parent must be `relative`.

## Appearance

14px tall and at least 14px wide, fully round, mono 9px at weight 600. Neutral is an `elevated` fill with a `border-strong` hairline and `foreground` text. Danger is a `danger` fill with `on-accent` text.

## Do and don't

- Don't give it another colour. Sage, blue and the other status hues are not badge colours.
- Keep the icon's accessible name carrying the count; the badge itself is usually `aria-hidden`.
