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
