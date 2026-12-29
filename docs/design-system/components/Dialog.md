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

The New session dialog uses up to 800px on desktop. Below 768px it fills the visible window above the keyboard. Keep the title and optional name in the header, permissions and actions in the footer, and scrolling inside the body.

New group… in the Group picker opens the group's name dialog over New session. It is the one place a dialog opens over another. Escape, Cancel and Enter act on the name dialog only: the prompt, attachments and other choices stay, a group that is made becomes the choice, and focus goes back to the picker.

Keep the machine, group and Folder/GitHub choice visible when available. Start with the workspace open for a first session. For a remembered workspace, show the location and branches in a summary that opens for editing. Give the space back to the prompt when it receives focus. Keep invalid choices open until resolved.

Use the shared settings rows, segmented control, switches, input focus and primary action in both themes. Keep the agent, model, subscription, usage and attachment control with the prompt. The agent's usage hint pairs the tightest window's remaining percentage with its reset time (`· resets in …`) when available, before any Fable allowance.

On iOS (`ios/Outpost/Sources/NewSession/NewSessionSheet.swift`) the layout is a native form, as are the agent editor and Preferences: system pickers, text fields, toggles and drill-in rows in sections, with a row's explanation as its subtitle. Close and Create are the navigation bar's glass buttons. Name, machine and group come first; then a segmented Folder or GitHub choice over the folder or repository as a drill-in row, which is the iOS form of the collapsed workspace; then agent with its usage under it, model and permissions together; then the prompt. Forms use Plex at the control size, on `elevated` in Boring light and `background` in Boring dark (see [SettingsList](SettingsList.md#on-ios)).

## Edit agent

Add an agent and Edit agent share a dialog up to 1,040px on desktop. Profile has a narrow settings column beside the standing instructions; it stacks below about 880px of dialog width. Appearance starts collapsed and instructions offer Edit/Preview immediately, without an Expand mode. The Agents directory is unchanged.

Add keeps machine and harness editable, with a compact harness picker that fits the settings column, and ends with Create. It has no tabs; schedules are available after creation. Edit retains Profile and Triggers tabs and its existing field permissions.

Triggers is one list of recurring schedules. One row expands inline, with its own Save/Cancel and collapsed history. Profile saves independently. Keep drafts across tabs and guard dismissal inside this dialog. Pending wakes belong on the global Triggers page. Below 768px the editor fills the visible window above the keyboard, with scrolling inside and actions reachable. Native iOS uses a schedule list and separate Form screens with navigation Save/Cancel.
