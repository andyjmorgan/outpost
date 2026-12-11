# ListCard

The list "table": a bordered card whose rows are grids sharing one column template. Source: `web/src/components/ListCard.tsx`.

Below the breakpoint each row stacks and its cells show their own labels, so one markup path serves desktop and phone.

## When to use

Use the card for a table inside a page that has other content, such as the sessions on a machine's page. A page that is one list (Activity, Agents, Machines, Triggers) uses rows on the page instead, described below.

## What you provide

- `ListCard`: the card. Children in order: `ListBar`, `ListHead`, `ListRows`.
- `ListBar`: a count on the left, filters or search on the right.
- `ListHead` and `ListRow`: the same `cols` string (a CSS grid template such as `minmax(0,1.6fr) 130px minmax(0,1fr) 150px`) and the same `at` breakpoint (`md` or `lg`).
- `ListRow`: `onClick` makes the whole row a button with hover and keyboard support.
- `Cell`: `label` is the column name shown when the row is stacked.
- `Primary`: `title`, optional `subtitle`, and `mono` for a mono subtitle. The usual first cell.
- `ListEmpty`: `icon`, `title`, optional `hint` and `action`, shown when there are no rows.

## Rows on the page

Activity, Agents, Machines and Triggers list their rows on the page itself, with no card around them. The same file holds those parts.

- `PageRows`: the list, with a hairline between rows.
- `RowGroup`: rows under a heading that folds. `label`, `count`, `open` and `onToggle`; the page keeps whether it is open. `aside` is a short summary at the heading's right in `faint-foreground` ("1 open PR · active 2m"), `menu` a `RowMenu` after it for a section the person made, and `waiting` puts a `warning` dot and "2 waiting" after the count while the section is folded.
- `PageRow`: one row. `mark` (a plain mark in a 36px box, with no tinted fill), `title`, optional `sub`, `narrow` (the line shown under the title when the list is narrower than 700px), `columns` (`RowColumn` elements, shown from 700px), `status` (a tone and a word, drawn as a StatusPill) and `menu`. Give it `to` for a link or `onOpen` for a button, and a `label` that says what following it does.
- `RowColumn`: a column of a wide list. `fixed` makes a narrow one.
- `RowMenu`: the row's actions behind an ellipsis button, 28px and 44px below 768px. `title` names the row; children are DropdownMenu items.

A row under the pointer fills with `elevated`. A resting row can be dimmed to 60% with `dim`.

## Do and don't

- Keep column heads to one word.
- Put the state in a StatusPill cell and times in mono.
- Don't add a heading above the card; the page title and the bar are enough.
