# UX to build

Tracked here so it is not lost while the contract and adapters are built. The bar is a polished,
quiet session view. Each section says what is built; anything not built yet
is marked so.

## Defaults

- **Full access (YOLO) is the default permission mode.** It is a user preference (`defaultMode` in
  docs/contract.md, section 10a), changeable per session in the New session dialog.

## Sub-agents

The parent conversation, desktop Agents pane and mobile Sub-agents sheet use the same card.
The title starts with a status symbol. Working uses the activity-green dot, Complete a check,
and explicitly Idle a hollow circle. Waiting, Failed and Stopped have distinct symbols and
accessible names. Below the title are the provider mark, reported model and optional role.
The bottom row shows the three most-used tool icons with the conversation's existing bump
animation, total calls, and an opposing-arrows icon with the turn count. Elapsed time and a
separate Stop control sit on the right. Completed cards retain their totals and final duration.
A dash means unavailable. A count with a plus is the observed lower bound for older data.

Opening the card selects the child's own canvas. On desktop it occupies the Agents pane while
the parent remains usable. A phone presents it full-screen. Back returns to the originating
mobile sheet or conversation. The child's history follows Quiet mode, including expandable
runs and actionable requests. Its composer names the recipient and how a message goes. A Codex
child that takes direct input gets a new turn or a steer, with images. A working native Codex
child gets text queued in its mailbox, shown as **Queued for agent**: queued, not read, and
nothing later claims it was. A Claude agent, or a Codex child
that is idle or done, is reached through the parent: the composer says **Send via parent…**,
offers no images, and a status line follows the turn carrying the parent's message: queued,
requested (its turn is starting or running), the parent replied (check it passed it on), the
parent stopped (it may not have), or not given to the parent. The message's intent is not read:
it stays queued after its turn starts. None of them says the agent got it. A
send that could not be confirmed says so, keeps the draft, and says so again however often it is
sent unchanged; changing it sends a new message. A machine that
predates these routes offers only direct sends and asks to be updated for the rest. A harness or
connection without any route shows a disabled input with the reason. Stop targets only the
selected child.

A completed session asks to be reopened before its agents can be messaged. Sending via the
parent waits until the parent's own parked question is answered or dismissed. If an answer to
a child's question needs a parent turn, the question stays open and the error points to
**Send via parent** in that child's conversation.

The floating control counts working agents and independent background tasks. Its halves open
the corresponding tabs. Join Claude agent tasks to conversation cards by item or native agent
identity. A task-only agent opens its own transcript; ended task-only agents stay under **Just
finished** for a minute. Background commands are listed under **Running** and **Recent**, each
with its status and time. One opens to its command, folder when known, exit code when reported,
and the output the machine kept: followed while it runs, with copy, download and a link to the
originating item. A wide pane shows list and details side by side, a narrow one one at a time,
and a phone opens the details full screen with **All tasks** to go back. Stop is on each running
row and in its details, and stops only that task. It is left off the row, and disabled with a
note in the details, when the harness can't stop that task alone. A command
that ended without the harness saying how is **Outcome unknown**, never done. Recent commands
are the host's (`recentTasks`), so they survive a reload. Codex background terminals come from
the app-server's terminal list when available.

## Quiet mode

A user preference (`quiet`, default on). The mechanics of a turn stay hidden until you ask for them.

- **While working:** one line, "Working for 2m 26s", in place of a stream of tool calls and thinking.
- **The run line** (asked for on 2026-12-01) reads "Working for 2m 26s" then "9 steps", with no
  separator between them, and ends with overlapping 28px tool icons, up to five on phones and fifteen on desktop web. The most used tool
  sits in front. Ties go to the tool used first. As usage changes, tools enter the stack, change
  rank or hop on a repeat call. Icons keep their usual color. Expand the run to see which step failed. A finished run in the history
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
  `command`, `file_change`, `web_search`, `tool`, `image_generation`, `plan`, `subagent`, `request`, `notice`,
  `compaction`, `conversation_reset`), in each status it can have (running, waiting, completed, failed, interrupted,
  declined, blocked). Each request kind (`command`, `file_change`, `tool`, `question`, `elicitation`, `plan`),
  pending and resolved. Each session and turn status, including failed with a usage limit.
- **A gallery page** (`/gallery`, built) in the web client that renders all of them from fixed
  data, with no machine needed, and is the first place a new shape is drawn. It is drawn in the
  app's current theme and width; showing each control in light and dark and at phone width side by
  side is not built yet.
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

## Machine view: folder browser and floating terminal (built)

Asked for on 2026-11-30. Both start from the machine page.

- **Folder browser.** The Files button browses the machine's folders and files, using the directory
  tree ported from Fabric (`web/src/fabric/DirectoryTree.tsx`) in the full-screen panel the New
  session dialog uses.
- **Floating terminal.** A terminal on the machine, desktop only. Docked, it fills the main area;
  detached, it is a window you can drag, resize and minimise over whatever page is open
  (`web/src/terminal/FloatingTerminals.tsx`).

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
- **Lists:** sessions are grouped under folding headings (Active, Idle, Complete, the last folded),
  and a row repeats the state only where the group does not already say it.
- **A list row** (Activity, Agents, Triggers, Machines) sits on the page, not in a card: no border around the
  list, no column header row, no uppercase labels. Rows are divided by a faint hairline
  (`divide-border/60`) and lift to `bg-elevated` on hover. Left to right:
  - the mark: the agent's or harness's own icon (`SessionIcon`), a coloured letter or image with
    no tile behind it;
  - the name in semibold, with one muted line under it (an agent's job, a schedule's repeat, a
    wake's message);
  - at 700px and wider, the machine in muted text, then a time in mono (`2 minutes ago`,
    `tomorrow 09:00`); narrower, they join the second line as `machine · time`;
  - a state as a dot and a word (`StatusPill`), or a `Switch` where the row can be turned on and
    off in place;
  - actions in a kebab (`EllipsisVertical`, a 44px ghost icon button) opening a menu, with
    destructive items last and in red. A row never carries a bordered or filled button.
  - A row that is off or paused is dimmed, not hidden.

  The bordered `ListCard` with a header row (`ListHead`) is for tables of settings-like records
  (access), not for lists of sessions, agents or machines. A machine's mark is its server glyph,
  accent while online; its row carries the system where an agent's carries the machine.
- **No narration:** titles without subtitles; a section says something only when it is empty.
