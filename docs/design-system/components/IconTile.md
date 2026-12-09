# IconTile

The 36px leading icon box on a list row. Source: `web/src/components/IconTile.tsx`.

## When to use

Use one at the start of a list row to say what kind of thing the row is and, through its tone, how it is doing (a machine that is online or offline).

## What you provide

- `icon`: a Lucide icon component, drawn at 16px.
- `tone`: `success | warning | danger | info | accent | muted`. Default `accent`. Toned tiles fill with the tone at 10%; `muted` uses `elevated`.
- `className` for layout, for example hiding it on phones.

## Do and don't

- Pair a toned tile with a StatusPill or text; the tint alone is not a status.
- Don't use it as a button.
