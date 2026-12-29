# Conversation messages

Source: `web/src/session/controls.tsx`. iOS uses `UserMessageView` in
`ios/Outpost/Sources/Session/CanvasItems.swift`.

The time under a message is the clock alone while the message is from today, in mono and
`faint-foreground`. On any other day it also carries the date, `28 Dec 13:21`, and the year
when that is not this year. The full timestamp stays on the tooltip.

An Outpost wake uses the same incoming message layout as an agent-to-agent message: right aligned,
at most 85% wide, with an `elevated` fill, a `border` hairline and the existing message actions below.

The header has a neutral clock icon, "Outpost" and the secondary label "Wake". The reminder
follows as plain text, with its line breaks preserved. On the web, links remain clickable.
Copy and Share use the reminder alone. Time and queued-message actions work as for agent messages.

Only the exact wake envelope emitted by the host is hidden. Quoted, malformed and unknown
notification blocks keep their ordinary message rendering. The stored message and what the
agent receives are unchanged.

## A note from the agent

Source: `web/src/session/operatorNote.ts` and `web/src/session/controls.tsx`. iOS uses
`OperatorNoteView` in `ios/Outpost/Sources/Session/CanvasItems.swift`.

A `notify_operator` tool call is drawn as the note, not as the call. It stands on its own rule,
outside the folded run of steps. The stored item stays a tool call. The toast, the desktop
notification and the phone are unchanged.

The header is 12px medium. An info note shows the bell and "Notified you" in `info`. The
message and rule stay neutral. A steer note has a 6px warning dot and says "Needs you" in
`warning`. While the call is running, the bell is `faint-foreground` and "Notifying you" is
`foreground`. When it fails, is blocked, is stopped or is refused, the bell and "Not sent"
are `danger`, and the tool's own error follows in 12px `danger`.

The message is 13px with 20px line height, plain text, line breaks kept, links clickable on the
web. "Notification queued." is not shown. A call with no message shows the header only. Kind
left out is steer, as the tool itself treats it.


## A question from the agent

Source: `web/src/session/questionRows.ts` and `web/src/session/controls.tsx`.

A `question_ask` tool call is drawn as the question, not as the call, on its own rule outside
the folded run of steps, like a note. The header is 12px medium in `muted-foreground`: the
`message-circle-question` icon and "Asked you". While the call runs it says "Asking you" in
`foreground` with a `faint-foreground` icon; when it fails, "Not asked" in `danger` with the
tool's own error in 12px `danger`. Under the header is the title in 13px, then one 12px
`muted-foreground` line: "3 options · recommended Switch tonight · asks again on 20 Dec", or
"2 questions". The time to ask again is always a date, never "tomorrow".

When the question is closed, the message Outpost wrote for the agent is drawn as a message
bubble on the right: the `user-round` icon and "You", then "Answer" or "Dropped" in
`muted-foreground` (another agent that answered shows its mark and name, and "Answer, for
you"). Under it: the question's title in 12px `muted-foreground`, the chosen option in 13px
semibold after a `success` check, and the person's words in 13px. Several questions each show
their heading and answer. Below a hairline, "What <agent> received" is a disclosure, closed by
default, holding the text the agent was sent in 12px `muted-foreground`. The row has the time
and Copy, and no queued-message menu.

## An artifact from the agent

Source: `web/src/session/artifactRow.ts` and `web/src/session/controls.tsx`.

A call to Claude Code's artifact tools that makes or changes a page on claude.ai
(`publish_files`, `publish_version` or `edit_version` on the `claude-artifacts` server) is drawn
as the artifact, not as the call, on its own rule outside the folded run of steps, like a note.
The stored item stays a tool call. The server's other tools stay ordinary steps.

All of this section (the row, its Preview and the Artifacts tab) is the Claude artifacts switch
in Labs, off by default. With it off, such a call is an ordinary tool step (2026-12-28).

The header is 12px medium in `muted-foreground`: the `app-window` icon and "Created artifact", or
"Updated artifact" when the call named an artifact that existed. While the call runs it says
"Creating artifact" or "Updating artifact" in `foreground` with a `faint-foreground` icon; when
it fails, is blocked, is stopped or is refused, "Not created" or "Not updated" in `danger`, with
the tool's own error in 12px `danger`. It says created, never published, which reads as shared.

Under the header is the artifact's title in 13px, then "Open on claude.ai", a 12px link in
`foreground` with the accent underline, opening in a tab of its own. A change that carries no
title puts the link on the header line. The link is offered only for an address of the form
`https://claude.ai/artifact/…` or `https://claude.ai/code/artifact/…` found in the result, and
never while the call runs or after it failed. The result's JSON is not shown.

Beside the link, "Preview" (the same 12px link style, a button) opens what the artifact was made
from, where the call says: the file named `index.html` among its files, read from the machine as
it is now, or the HTML the call sent. A change that names neither has no Preview.

### The preview

Source: `web/src/session/ArtifactPreview.tsx` and `web/src/session/HtmlPreview.tsx`.

A dialog as tall as the window and up to `max-w-5xl`. Its header has the artifact's title and one
12px `muted-foreground` line saying what is shown, "The file on the machine, as it is now." or
"The page as it was sent.", then "Open on claude.ai". The page is drawn on white in both themes,
as claude.ai draws it. While the file is read, and when it is gone, too large (over 8 MiB) or
not text, the body says so in 12px `muted-foreground`.

The HTML is never put into Outpost's own page. It is drawn in a frame the server sandboxes with a
policy of its own (`internal/webapp`, `PreviewFramePolicy`): an origin of its own, no
connections, and only the libraries and fonts a Claude artifact may load.
`web/tests/html-preview.mjs` checks that in a browser.

### The Artifacts tab

Source: `web/src/session/ArtifactsPanel.tsx` and `web/src/session/SidePane.tsx`.

The side pane of a Claude Code session has an Artifacts tab (the `app-window` icon) after Files,
and so does any session that made one. It lists each artifact the session made once, newest
change first: plain rows with hairlines, the title in 13px, then "Open on claude.ai", "Preview"
where there is something to preview, and "Updated once" or "Updated 3 times" in
`muted-foreground`. With none it says "No artifacts yet." and, in the same 12px
`muted-foreground`, the setting a machine needs before Claude Code offers a session its artifact
tools, in inline code.

## Last seen

Source: `web/src/session/LastSeen.tsx`. The web canvas (also used by the desktop app) remembers
the reading position and seen boundary locally per account, machine and conversation. iOS does
the same (`ios/Outpost/Sources/Session/ConversationReading.swift`), anchored on the block at the
top of the screen. Reopening
restores the message and the offset within it. Images loading above it preserve that position.

The boundary from the previous visit is a centred "Last seen" caption, 12px in
`muted-foreground`, between two 1px `border` hairlines. It has 24px of space above and below,
12px between the caption and each line, and no coloured fill or icon. It sits before the first
unseen row and stays at that boundary for the visit. A partially seen reply, or one that changed
while away, gets the marker before the reply. A collapsed run stays together.

Only content visible while the app is in use advances the saved seen boundary. Rereading moves
the reading position without moving that boundary backwards. Returning to the bottom, sending
a message or pressing the existing down arrow resumes following the latest message. A new
browser profile has no reading history; clearing its storage forgets it.

## Tool JSON

Source: `web/src/components/JsonTree.tsx` and `web/src/session/controls.tsx`.

Tool call inputs and responses that are JSON objects or arrays (structured or stringified, up to
2 MiB) render in a readonly folding tree on `code` in `code-foreground` (`11.5px` mono). Keys use
`foreground`, strings `success`, numbers `info`, booleans `plum`, and `null` and punctuation
`faint-foreground`. Scalar JSON values (`"42"`, `"true"`, `"null"`) and invalid or truncated text
stay plain code blocks.

Compact payloads (up to 40 nodes) open through four levels so small calls and responses read at a
glance; larger payloads fold deeper objects and arrays to `{ N keys }` or `[ N items ]` and
paginate long lists in steps of 100. Error JSON keeps syntax highlighting inside a 20% `danger`
hairline. Quiet corner controls (shown on hover, focus and touch) toggle between `Raw` formatted
text and `Tree`, and copy formatted JSON.
