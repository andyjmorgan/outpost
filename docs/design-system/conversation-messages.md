# Conversation messages

Source: `web/src/session/controls.tsx`. iOS uses `UserMessageView` in
`ios/Outpost/Sources/Session/CanvasItems.swift`.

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
