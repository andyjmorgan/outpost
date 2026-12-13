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

## New session

The New session layout in Labs can use up to 800px on desktop. Below 768px it fills the visible window above the keyboard. Keep the title and optional name in the header, permissions and actions in the footer, and scrolling inside the body.

Keep the machine, group and Folder/GitHub choice visible when available. Start with the workspace open for a first session. For a remembered workspace, show the location and branches in a summary that opens for editing. Give the space back to the prompt when it receives focus. Keep invalid choices open until resolved.

Use the shared settings rows, segmented control, switches, input focus and primary action in both themes. Keep the agent, model, subscription, usage and attachment control with the prompt.

On iOS (`ios/Outpost/Sources/NewSession/NewSessionSheet.swift`) the sheet keeps Cancel in its bar and the optional name as its first row. The folded workspace is one row of the location in mono over the branches in `muted-foreground`, with a chevron. The agent, subscription and model rows sit under the prompt. A footer bar above a hairline holds the Permissions menu and an outlined Start.
