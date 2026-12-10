# Dialog

A centred modal in three bands: a header with title and close button, a scrolling body, and a footer for actions. Source: `web/src/ui/components/dialog.tsx` (Radix Dialog).

## When to use

Use it for a short task that needs an answer before work continues: confirming, naming, forking. Long forms scroll inside the body, never the page.

## What you provide

- `Dialog`: `open` and `onOpenChange`.
- `DialogContent`: the panel. Caps at 512px wide (`max-w-lg`); pass a class for a narrower one.
- `DialogHeader`: holds `DialogTitle` and an optional `DialogDescription`. It adds the close button itself.
- `DialogBody`: the content, 16px padding, 16px between children.
- `DialogFooter`: the actions, right-aligned. Put a destructive action first with `mr-auto` to park it left.
- `SheetOverlay`: the dimmed backdrop for side and bottom sheets, black at 30%. A dialog's own backdrop is black at 60%.

## Do and don't

- Title in sentence case, no full stop: "Fork session".
- Put the confirming `primary` button last, after `outline` Cancel.
- Don't nest dialogs. Don't put a second close control in the footer.
