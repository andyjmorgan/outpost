---
title: Review diagrams and images in a session
nav: The session canvas
group: Work with agents
order: 4.1
description: Ask your agent to show its work in the web console. Read a diagram, inspect a local image or fork the conversation from a reply.
---

## Pick up where you left off

The web console remembers your place in each conversation on this browser. When you return,
it restores the message you were looking at. A **Last seen** line marks where new content
begins. If a reply was still being written, or you had only seen part of it, the line appears
above that reply. The line stays in place while you catch up.

Scroll to the bottom or select the down arrow to follow new replies. Images and diagrams
loading above your reading position keep the message in place. Each browser profile keeps
its own progress; clearing browser storage forgets it. The desktop app uses the same canvas
and keeps its progress locally too. Supporting iPhone and iPad builds keep their own progress
on the device in the same way.

## Read a note from your agent

When an agent sends you a notification, updated web and desktop apps show its message in the conversation, outside folded tool steps. **Notified you** marks an information note; **Needs you** marks one asking for attention. See [notification states and delivery rules](/docs/notifications/#read-a-note-in-the-conversation).

## Ask for a diagram

Try “Draw the steps from a browser login to the first API call as a Mermaid sequence diagram.” Ask the agent to put the diagram in a fenced `mermaid` block in its reply. The web console renders it in your browser when the block is complete. Select the diagram to enlarge it.

For a custom drawing, ask for a complete SVG inside a fenced `svg` block. The browser displays the drawing inline. These formats work directly in the conversation, including in an Android browser.

## See an image from the machine

Ask the agent to take a screenshot of a page it can open, or to plot test results and save the chart as a PNG. Have it embed the file in its reply using Markdown. For example, a file in the session’s project folder would use the following image reference.

```markdown
![Checkout screen at phone width](artifacts/checkout-mobile.png)
```

Outpost reads the file from the connected machine and displays it beside the reply. Tap or click the image to inspect it at a larger size. Relative paths start in the session folder. Absolute paths and paths starting with `~/` also work. A web image URL appears as a link.

When a supported image-generation tool returns an image, it replaces the waiting step with the result. Select it to enlarge it and inspect any revised prompt. A failed generation stays visible as a step with its error.

## Copy or save an image

In an updated desktop app, right-click an image in a reply and choose **Copy image** or **Save image…**. Copy puts a PNG on the clipboard. Save opens the app’s save dialog and keeps the original format, including SVG drawings. If copying fails, save the image instead.

This menu covers images and SVG drawings shown as images. Mermaid diagrams keep their existing controls. A web browser uses its own image menu; the native iOS app has separate controls.

## Fork from a reply

Suppose an agent has diagnosed a failing test and you want to explore two fixes. Select **Fork from here** beside an eligible reply, give the new session a name and confirm **Fork**. Send the second assignment there. The **Forked from** link takes you back to the original conversation.

The new session inherits the conversation through that turn, the agent, its settings and its working directory. Both sessions can edit the same files. For separate checkouts, [start sessions in separate Git worktrees](/docs/github/).

In an updated web console or desktop app, a fork also joins the original session’s [Activity group](/docs/web-console/#group-related-work). If adding it fails, the fork still exists; move it into the group from Activity.

Native iOS builds with [Activity groups](/docs/ios/#group-related-sessions-on-ios) also put forks in their source’s group. If the new session is ungrouped, use its **Move to group** action.

Codex can fork from eligible completed turns. Claude Code, Grok and Pi offer their latest completed reply while the session is idle. Grok and Pi copy the whole conversation and cannot fork an earlier reply. The fork control requires steering access.
