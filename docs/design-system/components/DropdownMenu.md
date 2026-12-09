# DropdownMenu

A floating menu of actions on a `card` surface. Source: `web/src/ui/components/dropdown-menu.tsx` (Radix Dropdown Menu).

## When to use

Use it for the secondary actions on a row or a page (pin, flag, remind, fork, mark complete), opened from an ellipsis button or a value that can change.

## What you provide

- `DropdownMenu` with a `DropdownMenuTrigger` (use `asChild` on your own button) and a `DropdownMenuContent`.
- `DropdownMenuContent`: `align`, `sideOffset` (default 6) and a width class. Minimum width is 224px.
- `DropdownMenuItem`: a label, optionally one 16px Lucide icon before it and a mono hint pushed right. `onSelect` handles the choice.
- `DropdownMenuLabel` for a group caption and `DropdownMenuSeparator` between groups.

## Do and don't

- Group related items and separate groups with a hairline.
- End a label with an ellipsis when it opens a dialog: "Fork…".
- Don't put a destructive action first.
