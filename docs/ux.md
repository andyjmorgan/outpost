# UX to build

Tracked here so it is not lost while the contract and adapters are built. The bar is T3 Code: its
session view is the reference for polish. None of this is built yet.

## Defaults

- **Full access (YOLO) is the default permission mode.** It is a user preference (`defaultMode` in
  docs/contract.md, section 10a), changeable per session in the New session dialog.

## Sub-agents on the canvas (from T3 Code)

- **A card per sub-agent, inline in the conversation.** It shows a status dot, the task title, the
  state ("Working", "Completed"), the elapsed time, and a second line with the harness mark, model and
  effort. A running card shows the one thing the agent is doing now ("Running Outline EventSink"); a
  finished card shows the start of its result. A chevron opens the sub-agent's own conversation.
- **A floating pill at the bottom of the session** with a people icon and a count of done over total
  ("1/5"). Tapping it lists the sub-agents and jumps to one.
- **"Waiting on a subagent"** as the session's own status line while it is blocked on one.

Contract support: `subagent` items with `parentItemId` nesting, `childSessionId`, and status per item.
The "doing now" line is the latest running child item's title.

## Quiet mode

A user preference (`quiet`, default on). T3 hides the mechanics of a turn until you ask for them.

- **While working:** one line, "Working for 2m 26s", in place of a stream of tool calls and thinking.
- **Expanded:** a compact list, one row per step, each with an icon for its kind (an eye for a read, a
  terminal for a command) and a one-line summary truncated with an ellipsis. Each row has its own
  chevron for the full input and output.
- **Thinking** is folded into the same group, not shown as its own blocks.
- **Always shown, never folded:** the assistant's messages, anything waiting for you, errors, and
  file changes.
- **Quiet off:** every tool call and reasoning block is shown as it happens.

Contract support: nothing extra. Grouping is a rendering choice over `item.updated` events; the host
sends the same items either way.

## Still to rebuild for the phone

- The session view: markdown, text that streams as it arrives, a composer that behaves with the
  on-screen keyboard, approvals reachable with a thumb.
- The New session dialog uses Fabric's directory tree; the machine cards, the worktree section and the
  frame are still Outpost's own.
