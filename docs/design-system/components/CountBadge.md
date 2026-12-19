# CountBadge

A small count on the corner of an icon. Source: `web/src/components/CountBadge.tsx`.

## When to use

Use it where an icon stands for several things and the number matters: filters applied, background jobs on a session, machines offline, changed files on a tab. A count beside a word is plain text, not a badge.

## What you provide

- `children`: the number.
- `tone`: `neutral` (the default), `danger`, `warning` or `info`. Use `danger` only where the count means trouble, such as machines offline. Use `warning` and `info` only on the Inbox icon: `warning` while a question is open there, `info` when only unread notes are waiting.
- `ground`: `background` (the default) or `sidebar`, the surface behind the badge, so the gap around it matches.
- `className` for position. The parent must be `relative`.

## Appearance

14px tall and at least 14px wide, fully round, mono 9px at weight 600. Neutral is an `elevated` fill with a `border-strong` hairline and `foreground` text. Danger is a `danger` fill with `on-accent` text. Warning is a `warning` fill with `on-accent` text. Info is an `info` fill with `on-accent` text.

A count above 99 reads `99+`. On the Inbox icon the badge is held by its left edge, so a wide count grows away from the icon and does not cover it.

## Do and don't

- Don't give it another colour. Sage and the other status hues are not badge colours, and yellow and blue are the Inbox icon's alone.
- Keep the icon's accessible name carrying the count; the badge itself is usually `aria-hidden`.
