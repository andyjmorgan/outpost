# ListCard

The list "table": a bordered card whose rows are grids sharing one column template. Source: `web/src/components/ListCard.tsx`.

Below the breakpoint each row stacks and its cells show their own labels, so one markup path serves desktop and phone.

## When to use

Use it for any collection of like things with a few columns: machines, sessions, agents.

## What you provide

- `ListCard`: the card. Children in order: `ListBar`, `ListHead`, `ListRows`.
- `ListBar`: a count on the left, filters or search on the right.
- `ListHead` and `ListRow`: the same `cols` string (a CSS grid template such as `minmax(0,1.6fr) 130px minmax(0,1fr) 150px`) and the same `at` breakpoint (`md` or `lg`).
- `ListRow`: `onClick` makes the whole row a button with hover and keyboard support.
- `Cell`: `label` is the column name shown when the row is stacked.
- `Primary`: `title`, optional `subtitle`, and `mono` for a mono subtitle. The usual first cell, often after an IconTile.
- `ListEmpty`: `icon`, `title`, optional `hint` and `action`, shown when there are no rows.

## Do and don't

- Keep column heads to one word.
- Put the state in a StatusPill cell and times in mono.
- Don't add a heading above the card; the page title and the bar are enough.
