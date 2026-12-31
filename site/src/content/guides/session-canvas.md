---
title: Inspect tool output, diagrams and images
nav: The session canvas
group: Work with agents
order: 4.1
description: Inspect tool results and MCP App views, open Claude artifacts, read diagrams and images, and fork a conversation.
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

## See when Claude changes model

When Claude Code retries a flagged message on another model, supporting hosts and apps show a divider naming the change. A switch for a background task is labelled separately; it does not change the main session’s model.

For an ordinary session, a session-wide switch also updates its displayed model. A named agent keeps your saved model choice. Any partial reply already shown stays in the conversation. This display needs an updated web or desktop app, or a supporting native iOS build.

## Inspect a tool result

In an updated web console or desktop app, expand a tool step to read its input and result. JSON objects and lists appear as a read-only tree. For example, expand a session-list result to inspect one session without reading every entry.

Use the arrows to open or fold branches. Load more entries in batches of up to 100. Choose **Raw** to read formatted JSON text, **Tree** to return, or **Copy JSON** to copy the full value. Raw and copied JSON are formatted for reading; they do not preserve the original spacing.

If copying fails, switch to **Raw** and select the text. Plain text and JSON that cannot be parsed stay in ordinary code blocks. The viewer does not edit the result or run the tool again.

## View an MCP App

Some MCP tools return a view alongside their text result, such as a chart of the data you asked for. With a supporting service, host and web or desktop app, turn on **Preferences → Labs → MCP Apps** to see it below the completed tool call. The option starts off.

Claude Code can show a view included in the tool result or fetch one that the server advertises separately. Codex needs the view included in the result. Separately fetched views load as you scroll near them, so keep the host connected. If a view cannot be shown, expand the tool step to read its text result.

### Use a view’s controls

In Claude Code, a view can call tools that its own server makes available to views, such as pricing an order. This needs steering access and supporting host and Claude Code versions.

The session’s permissions apply when a tool is also available to Claude and is not marked read-only. Tools reserved for views or marked read-only by their server need no extra approval.

When a view proposes a text message, it appears below the view for you to review. Choose **Send** to send it as your message to the agent, or **Don't send** to dismiss it. Sending requires steering access; the view cannot send the message by itself.

Outpost displays views in a restricted frame. The frame cannot open external links, download files or connect directly to the network. Views that need those actions may not work fully, and a view that is too large may not be shown.

MCP App views are separate from [Claude artifacts](#open-a-claude-artifact) and have their own Labs option. They are not shown in the native iPhone and iPad app.

## Open a Claude artifact

Turn on **Claude artifacts** under **Preferences → Labs**. It starts off, and your choice follows your account. Without it, artifact calls show as ordinary tool steps, with no artifact rows, previews or **Artifacts** tab.

With it on, when a Claude Code session creates a page on claude.ai, supporting web and desktop versions show **Created artifact** outside folded tool steps. Later changes show **Updated artifact**. For example, you can reopen an interactive chart without searching through the tool output.

Claude Code does not offer artifact tools in Outpost’s default setup. Their current availability depends on an unsupported Claude Code configuration that can change with CLI updates. An **Artifacts** tab alone does not mean your session can create artifacts.

Choose **Open on claude.ai** to open the artifact in a separate tab. On a wide screen, the session’s **Artifacts** tab lists artifacts from its recorded steps, newest change first. It does not list everything in your Claude account. On a phone browser, use the artifact’s row in the conversation.

### Preview the page in Outpost

Choose **Preview** beside an artifact when the control is available. It shows the source file on the host as it is now, or the HTML sent for that version. It can differ from the page on claude.ai. Some updates have no source to preview.

A file preview needs the host connected and the source file still present. Files larger than 8 MiB cannot be previewed. References to other files beside the page do not load.

The preview runs in a restricted frame. Connectors, databases and artifact downloads do not work there; use **Open on claude.ai** for those features.

These artifact rows, previews and the tab are not part of the native iPhone and iPad app.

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
