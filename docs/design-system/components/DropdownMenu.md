# DropdownMenu

A floating menu of actions on a `card` surface. Source: `web/src/ui/components/dropdown-menu.tsx` (Radix Dropdown Menu).

## When to use

Use it for the secondary actions on a row or a page (pin, flag, remind, fork, mark complete), opened from an ellipsis button or a value that can change.

## What you provide

- `DropdownMenu` with a `DropdownMenuTrigger` (use `asChild` on your own button) and a `DropdownMenuContent`.
- `DropdownMenuContent`: `align`, `sideOffset` (default 6) and a width class. Minimum width is 224px.
- `DropdownMenuItem`: a label in 14px, optionally one 16px Lucide icon before it and a mono hint pushed right. `onSelect` handles the choice. `danger` draws an item that removes or turns something off in `danger`, icon included.
- `DropdownMenuRadioGroup` and `DropdownMenuRadioItem`: a choice of one. The chosen item is weight 500 with a sage tick on the right.
- `DropdownMenuLabel` for a group caption and `DropdownMenuSeparator` between groups.
- `DropdownMenuSub` with a `DropdownMenuSubTrigger` and a `DropdownMenuSubContent`: a submenu, for a choice among a list that can grow (Move to group). The trigger is an item with a chevron on its right and stays filled while its menu is open; the submenu is the same surface, beside it, and scrolls past 384px.

## Appearance

`radius-xl` corners, a `border` hairline, 4px padding and `shadow-2xl`. An item has `radius-lg` corners and fills with `elevated` when highlighted. Below 768px every item is at least 44px tall.

## Do and don't

- Group related items and separate groups with a hairline.
- End a label with an ellipsis when it opens a dialog: "Fork…".
- Don't put a destructive action first.
- One level of submenu at most. An action that makes a new choice goes last in the submenu, under a hairline: "New group…".
- Move to group is the same in every menu that has it, the Activity row's and an open session's own (`MoveToGroup` in `web/src/session/SessionRowMenu.tsx`): a submenu from 768px up, and below that the groups listed in the menu under a hairline and a `small-label`. In the session's menu it follows Rename, and it is offered for ordinary sessions only.
