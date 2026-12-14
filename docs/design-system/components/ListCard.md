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
- `RowGroup`: rows under a heading that folds. `label`, `count`, `open` and `onToggle`; the page keeps whether it is open. `aside` is a short summary at the heading's right in `faint-foreground` ("1 open PR"), never a time, which would change with every session in the section, `menu` a `RowMenu` after it for a section the person made, and `waiting` puts a `warning` dot and "2 waiting" after the count while the section is folded.
- `PageRow`: one row. `mark` (a plain mark in a 36px box, with no tinted fill), `title`, optional `sub`, `narrow` (the line shown under the title when the list is narrower than 700px), `columns` (`RowColumn` elements, shown from 700px), `status` (a tone and a word, drawn as a StatusPill) and `menu`. Give it `to` for a link or `onOpen` for a button, and a `label` that says what following it does.
- `RowColumn`: a column of a wide list. `fixed` makes a narrow one.
- `RowMenu`: the row's actions behind an ellipsis button, 28px and 44px below 768px. `title` names the row; children are DropdownMenu items.

A row under the pointer fills with `elevated`. A resting row can be dimmed to 60% with `dim`.

## Dragging into a group

Grouped by the person's groups, an Activity row or card can be dragged onto a group, or onto the sessions in no group at the top. Source: `web/src/session/useRowDrag.tsx`.

- The whole row is the handle, with no grip. A press that moves 3px or more is a drag; less is a click. Mouse and pen only; on touch Move to group in the row's menu does the same. Escape cancels.
- While dragging, a copy of the title follows the pointer: 14px weight 500 on `card`, a `border-strong` hairline, `radius-lg`, and no shadow.
- The section under the pointer fills with `elevated`, as a row under the pointer does, with `radius-xl` corners and no outline.

## Reordering groups

Groups on Activity are in the person's own order, the same on every device; a new group goes first. Source: `web/src/session/useGroupDrag.tsx`.

- A group's heading is the handle. On hover a `grip-vertical` (14px, `muted-foreground`) shows in the gutter to its left, without moving the heading. A press that moves 3px or more is a drag; less folds or opens the group, as before. Mouse and pen only; Escape cancels.
- While dragging, the group stays in place at 40% opacity, and a copy of its heading follows the pointer: the grip and the name, 14px weight 500 on `card`, a `border-strong` hairline, `radius-lg`, no shadow.
- Where it would land is a 2px `foreground` line, fully rounded, across the list between two groups. Not sage: nothing is chosen yet.
- The group's menu has Move up and Move down (Lucide `arrow-up`, `arrow-down`) after Rename…, each left out at its end of the list. That is the way on touch.
- Complete all… in the same menu completes everything open in the group after a confirmation that says how many, names what is waiting on the person or working, and that each can be reopened. Its button is `primary`: nothing is lost.

## Arranging on a phone

Below 768px, grouped by the person's groups, Activity's header has Arrange (Lucide `grip-vertical`, icon only) to the left of Group. Source: `web/src/pages/ActivityGroupBy.tsx`.

- Arrange is a toggle. Off, it is an outline button like its neighbours. On, it is inverted: a `foreground` fill and border with `background` text. This is the one filled button, kept for a toggle that changes what the page does.
- While on, every row and group heading leads with a `grip-vertical` (16px, `muted-foreground`, a 28 by 44px target) and the row and heading menus are hidden. A drag starts the moment a grip is touched, with no hold, so iOS never offers to select text. The grips turn off text selection and the iOS callout.
- Rows drop onto groups and headings reorder as on desktop: the same copy, fill and line.
- Not shown when grouped by status.

## Cards on Activity

Activity can show its sessions as cards instead of rows, from a Rows/Cards `Segmented` of two icons (Lucide `rows-3` and `layout-grid`) first among the header's actions, as tall as its buttons. Phones have no toggle and always show rows. It is the one place where things that aren't waiting on the person are cards. Source: `web/src/session/SessionCard.tsx`.

- `SessionCards`: a grid of as many columns as fit at 280px or more, 12px apart.
- `SessionCard`: 112px tall, a `border` hairline on `card`, `radius-xl`, filling with `elevated` under the pointer. Three lines: the agent's mark (as on a row, with its working dots, ! and task count), the title and its marks (pinned, a reminder with its time) with the flag and the ⋯ menu on the right; the state as a dot and a word with the short time on the right in mono; and at the foot the machine, the first repository and the latest pull request as compact chips, each followed by `+n` in `faint-foreground` mono for the rest. The whole card opens the session.
- iOS (`ios/Outpost/Sources/Screens/ActivityCards.swift`): the same card from 768pt up, with the Rows/Cards toggle before Group. It has no ⋯ button; the row's actions are its long-press menu, and a long press also lifts it to drag into a group.

## Do and don't

- Keep column heads to one word.
- Put the state in a StatusPill cell and times in mono.
- Don't add a heading above the card; the page title and the bar are enough.
