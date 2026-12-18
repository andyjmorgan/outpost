---
title: Review agent notes in Inbox
nav: Inbox
group: Work with agents
order: 4.35
description: Read an agent’s report, reply with context and keep track of notes and reminders across devices.
---

Use Inbox to return to an agent’s report after its alert disappears. A release reviewer can leave its findings for you, a builder can send a screenshot for review, and a session reminder can bring you back to unfinished work.

## Turn on Inbox

In an updated web console or desktop app, turn on **Preferences → Labs → Inbox**. This needs a supporting server and hosts. Open **Inbox** from the bottom icon row, between **Triggers** and **Machines**. It replaces the **Notes** bell. On a phone browser, open the navigation drawer first.

On a supporting iPhone or iPad build, the same Labs switch replaces **Notes** with the Inbox tray beside **Usage**. Find it at the bottom of the iPad sidebar or phone drawer. Native Inbox was introduced in TestFlight build 79; public App Store availability alone does not confirm that your installed build includes it.

Keep the hosts online. Inbox reads their saved notes through your encrypted connections. Reading needs view access; marking notes read or unread, dismissing them and replying need steering access.

## Read and reply

Choose **All** to see saved notes or **Unread** to focus on those you have not marked read. A dot on the Inbox icon marks unread notes. In the web console or desktop app, hover over the icon or focus it with the keyboard to see the count. Screen readers announce it with the icon’s name, including in the native app.

Inbox contains agent notifications, review notes and reminders that have fired. Questions and approvals stay in **Needs you**. [Activity tracks unread session replies](#find-unread-session-replies).

Select a note from the list to mark it read and open it. In a wide web or desktop window, the note appears beside the list. A narrow window offers **Back to Inbox**. The heading identifies the session unless the agent supplied a title of its own.

In the web console and desktop app:

- **Open** takes you to the linked conversation.
- **Keep unread** leaves the note for later. **Read all** clears unread marks across the list.
- **Dismiss** removes the note and clears any linked fired reminder.

For a session that is still open, type in **Reply to…** and choose **Send reply**. Outpost sends the full note as a Markdown quote followed by your reply, so the agent knows which report you mean. Replying sends a message to the session; it does not answer a pending approval for you. Open the conversation to handle that request.

An alert’s **Dismiss** button only closes the alert. Its saved Inbox note remains. Loading alerts go away when their work finishes.

### Read notes on iPhone and iPad

The native app opens each note on its own screen. Use Back to return to the list. Swipe right on a list row for **Read** or **Unread**, or left for **Dismiss**. **Read all** clears the list’s unread marks.

In an open note, use **Open session** to reach its conversation, **Keep unread** to save it for later, or **Dismiss** to remove it. Enter a reply and tap the send arrow, labelled **Send reply** for accessibility. As on the web, this quotes the full note and needs an open linked session and steering access.

## Ask for a review note

For example, ask a builder:

> When the checkout fix is ready, send an Inbox note titled “Checkout fix ready for review”. Put the test results and a phone screenshot in the note body. Keep the short notification message generic, and wait for my review before publishing.

On supporting hosts, `notify_operator` accepts a title and a Markdown body, including local images and Mermaid or SVG diagrams. The body can be up to 32 KiB. Local images are read from the session’s machine when you view the note, so keep those files available.

The title and body stay on the host and reach your app through its encrypted connection. The separate short notification message can reach the relay and Apple. Keep private details out of that short message. See [notification privacy](/docs/security/#notification-messages) and [where alerts appear](/docs/notifications/#ask-an-agent-to-notify-you).

## Keep what matters

Inbox notes and their read state live on each host and sync to connected clients. Supporting hosts save these notes even when the Inbox view is off. This differs from the older Notes bell, whose history belongs to one app or browser.

Read notes remain for up to seven days after being marked read. All notes, including unread ones, expire after 30 days from creation. A host keeps at most 20 notes per session and 200 in total; newer notes can evict older ones sooner. Dismissing a note removes it immediately. Completing or deleting a session removes all its Inbox notes. Save lasting reports before completing the session.

## Find unread session replies

With Inbox enabled, a blue dot in Activity or its sidebar marks an idle ordinary session with unseen output. Named agents do not use this unread-session marker. Folded groups show unread counts separately from the count waiting for your answer.

Actively viewing the latest reply clears the marker when you have steering access. You can also use **Mark as read** or **Mark as unread** in the session’s Activity menu. Replying to or completing the session clears its unread state. These markers help you catch up; they do not add the conversation to Inbox or replace the **Needs you** requests.

Supporting native iOS builds also show unread ordinary sessions in Activity. Use the session row’s **Mark as read** or **Mark as unread** action. Inside the conversation, **Keep unread** preserves its unread state during that visit, even while you read the latest reply.
