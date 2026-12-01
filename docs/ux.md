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

- **The Agents sheet** (asked for on 2026-11-30, from T3 Code on a phone). The pill opens a bottom
  sheet titled "Agents" with a grab handle and a round close button. One row per sub-agent: a status
  dot, the task title, the state as coloured text ("Working"), the elapsed time, a chevron into its
  conversation, and a second line with the harness mark and model ("Claude · Fable 5.2"). Each running
  row has its own large round stop button at the right edge, reachable with a thumb.

- **A sub-agent is a canvas, with no result box** (decided 2026-11-30). Sub-agents can be spoken to
  again and can talk back and forth with their parent, so a "final result" is wrong as soon as that
  happens. The card shows what the sub-agent was told and what it did and said, in order, and its
  state follows its own turns (working again when spoken to again). Waiting is not a step.

Contract support: `subagent` items with `parentItemId` nesting, `childSessionId`, and status per item.
The "doing now" line is the latest running child item's title. The per-row stop is `task.stop`.

## Quiet mode

A user preference (`quiet`, default on). T3 hides the mechanics of a turn until you ask for them.

- **While working:** one line, "Working for 2m 26s", in place of a stream of tool calls and thinking.
- **The run line** (asked for on 2026-12-01) reads "Working for 2m 26s · 9 steps" and ends with the
  run's three most used tools as overlapping icons, most used in front (ties go to the tool used
  first; thinking, plans and approvals do not count). A new tool flies in and knocks the stack, a
  change of rank shuffles them like lotto balls, another call to a tool hops its icon, and a tool
  whose call failed turns red. That red replaces a "1 failed" count. A finished run in the history
  sits still. A command is drawn by its program (Python, Git, GitHub, Go, text search, packages,
  containers, network; a terminal otherwise), and an MCP tool by its server's own icon when the
  server sends one (Obsidian and Telegram do), else a wrench. Steps that look alike count together.
- **A cheeky line beneath a working run** ("Hoarding GPUs…"): typed out, held 20 seconds, struck
  through and faded for the next; struck out when the run ends. The list is in
  web/src/session/phrases.ts. The `workPhrases` preference turns it off.
- **Expanded:** a compact list, one row per step, each with an icon for its kind (an eye for a read, a
  terminal for a command) and a one-line summary truncated with an ellipsis. Each row has its own
  chevron for the full input and output.
- **Thinking** is folded into the same group, not shown as its own blocks.
- **Always shown, never folded:** the assistant's messages, anything waiting for you, and errors.
  File changes fold with the rest (changed 2026-11-30: an edit is a step like any other; its row
  says the file and how many lines went in and out).
- **Quiet off:** every tool call and reasoning block is shown as it happens.

Contract support: nothing extra. Grouping is a rendering choice over `item.updated` events; the host
sends the same items either way.

## A control for every shape, and a gallery to see them

Asked for on 2026-11-30. Every shape the contract can send needs a control that is drawn, rendered and
looked at, so we know it works and what it looks like before it turns up in a real session.

- **One control per shape.** Each item type (`user_message`, `assistant_message`, `reasoning`,
  `command`, `file_change`, `web_search`, `tool`, `plan`, `subagent`, `request`, `notice`,
  `compaction`), in each status it can have (running, waiting, completed, failed, interrupted,
  declined). Each request kind (`command`, `file_change`, `tool`, `question`, `elicitation`, `plan`),
  pending and resolved. Each session and turn status, including failed with a usage limit.
- **A gallery page** in the web client that renders all of them from fixed data, with no machine
  needed. It shows each control in light and dark and at phone width, and is the first place a new
  shape is drawn.
- **Fed by real data.** The gallery's fixtures are items produced by running the recorded transcripts
  through the adapters, so the controls are checked against what the harnesses really send, not
  against invented examples.
- **Checked in tests.** The browser tests open the gallery and fail if any shape renders as the
  fallback "unknown" control or throws, so a shape cannot be added to the contract without a control.
- **Unknown shapes** get a plain fallback control that shows what arrived, and are reported through
  the shape flywheel (docs/contract.md, section 13).

This is Fabric's shape-stories idea, applied to the new contract.

## Still to rebuild for the phone

- The session view: markdown, text that streams as it arrives, a composer that behaves with the
  on-screen keyboard, approvals reachable with a thumb.
- The New session dialog uses Fabric's directory tree; the machine cards, the worktree section and the
  frame are still Outpost's own.

## Machine view: folder browser and floating terminal

Asked for on 2026-11-30. Both live on the machine page.

- **Folder browser.** Browse the machine's folders and files from its page, using the directory tree
  already ported from Fabric (`web/src/fabric/DirectoryTree.tsx`) in the full-screen panel the New
  session dialog uses.
- **Floating terminal.** A terminal on the machine in a floating window with the machine's name in its
  title bar. Port how Fabric does its floating CLI window (drag, resize, minimise) rather than
  inventing one. Deferred until after the folder browser; the agent already has the terminal and tmux
  services.

## Fork from a reply (built 2026-11-30)

Under an agent's reply, beside copy, a fork button. It opens a dialog with a name already filled in
(the session's, with "(fork)"), and confirming lands in the new session, which opens with the
conversation up to that reply and a "Forked from" line that links back. The button is on the last
reply of each turn the agent can branch at: every finished turn for Codex, the latest for Claude Code
(docs/contract.md, "Forking"). It is not offered inside a sub-agent's canvas or to a view-only browser.

## Density and shape (decided 2026-11-30)

Outpost runs tighter and squarer than the am.ai family default, because the first design read as
"bubbly": every field in its own rounded box, tracked uppercase labels, 40px controls and large icons.

- **Corners:** 4 / 6 / 8 / 10px for md / lg / xl / 2xl (set once, in `index.css`). Only dots, switches
  and avatars are fully round. A state is a dot and a word, with no capsule around it.
- **Controls:** 32px buttons and inputs, 28px small, 14px icons, 13px text. Labels are small and
  sentence case.
- **Forms are settings lists:** a label, its value, a hairline. A field gets a box of its own only
  when it is somewhere to write at length.
- **The canvas:** 13px text. A step is a row down a rule, not a card. Cards are for containers (a
  sub-agent) and for things waiting on you, which carry a coloured left edge.
- **Lists:** sessions are grouped under folding headings (Active, Idle, Archived, the last folded),
  and a row repeats the state only where the group does not already say it.
- **No narration:** titles without subtitles; a section says something only when it is empty.
