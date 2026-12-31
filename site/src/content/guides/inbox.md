---
title: Review reports and decisions in Inbox
nav: Inbox
group: Work with agents
order: 4.35
description: Read an agent’s report, answer a named agent’s question and keep track of notes and reminders across devices.
---

Use Inbox to read reports and make decisions after an alert disappears. A reviewer can leave findings, a builder can ask whether to publish, and a reminder can bring you back to unfinished work. Notes invite a reply; questions record a decision and return it to the agent that asked.

## Turn on Inbox

In an updated web console or desktop app, turn on **Preferences → Labs → Inbox**. This needs a supporting server and hosts. Open **Inbox** from the bottom icon row, between **Triggers** and **Machines**. It replaces the **Notes** bell. On a phone browser, open the navigation drawer first.

On a supporting iPhone or iPad build, the same Labs switch replaces **Notes** with the Inbox tray beside **Usage**. Find it at the bottom of the iPad sidebar or phone drawer. Native Inbox was introduced in TestFlight build 79; public App Store availability alone does not confirm that your installed build includes it.

Keep the hosts online. Inbox reads their saved notes and questions through your encrypted connections. Reading needs view access; marking notes read or unread, dismissing them and replying need steering access.

## Read and reply

Choose **All** to see what is waiting or **Unread** to focus on notes you have not marked read.

In the web console and desktop app, the Inbox count adds open questions to unread notes and reads **99+** above 99. It is yellow while a question is open and blue when only unread notes are waiting. Hover over the icon or focus it with the keyboard to see how many of each. Screen readers announce the count with the icon’s name.

Native builds with [question cards](#answer-on-iphone-and-ipad) use the same count and colors on the Inbox tray. Older native Inbox builds use a dot for unread notes.

Inbox contains agent notifications, review notes, reminders that have fired and [questions from named agents](#answer-a-named-agents-question). A session’s own questions and approvals stay in **Needs you**. [Activity tracks unread session replies](#find-unread-session-replies).

Select a note from the list to mark it read and open it. In a wide web or desktop window, the note appears beside the list. A narrow window offers **Back to Inbox**. The heading identifies the session unless the agent supplied a title of its own.

In the web console and desktop app:

- **Open** takes you to the linked conversation.
- **Keep unread** leaves the note for later. **Read all** clears unread marks across the list.
- **Dismiss** removes the note and clears any linked fired reminder.

For a session that is still open, type in **Reply to…** and choose **Send reply**. Outpost sends the full note as a Markdown quote followed by your reply, so the agent knows which report you mean. Replying sends a message to the session; it does not answer a pending approval for you. Open the conversation to handle that request.

An alert’s **Dismiss** button only closes the alert. Its saved Inbox note remains. Loading alerts go away when their work finishes.

### Check the iPhone or iPad app badge

On native builds with Inbox badge counting, the app icon adds open questions and unread notes to sessions that need you. Snoozed questions are left out. With Inbox off, or on older builds, it counts only sessions that need you.

The count refreshes while the app runs and when you reopen it, after Activity has loaded. Push notifications do not refresh this count themselves. If the app starts without a connection, it keeps the previous count until Activity loads.

### Read notes on iPhone and iPad

The native app opens each note on its own screen. Use Back to return to the list. Swipe right on a list row for **Read** or **Unread**, or left for **Dismiss**. **Read all** clears the list’s unread marks.

In an open note, use **Open session** to reach its conversation, **Keep unread** to save it for later, or **Dismiss** to remove it. Enter a reply and tap the send arrow, labelled **Send reply** for accessibility. As on the web, this quotes the full note. Replying needs an open session and steering access.

## Answer a named agent’s question

A [named agent](/docs/agents/) can file a decision in Inbox, then continue other work or finish its turn. A reviewer might ask whether to try a new build while using the current one for tonight’s checks.

Question cards need **Inbox** enabled, an updated web console or desktop app, and hosts that support Inbox questions. Answering, snoozing and handing over each need the corresponding host support. Check the [host version](/docs/updates/#check-the-installed-version) as well as the app version if a control is missing. Updating the desktop app alone does not update the host.

Under **All**, open questions appear before notes. Use **Questions** to include snoozed and closed questions. Select a card to read the agent’s explanation, images and diagrams.

1. Choose an option, or press its number from one to four. A recommendation is labelled but never selected for you. Choosing sends nothing.
2. Add a note to qualify your choice. Where the agent allows it, you can type your own answer without choosing an option.
3. Choose **Answer**, or press Enter, to send it. A card with several questions has a tab for each and a **Submit** tab to review the whole answer.

**Open** takes you to the agent’s conversation; on a phone this is an arrow labelled **Open the agent’s chat** for accessibility. **Drop** closes the question unanswered and tells the agent it was dropped. Answering and dropping need steering access. With view access, you can read the card.

An accepted answer or drop cannot be undone. Outpost records it and sends the asking agent the question, its reminder of the task and the outcome. An idle agent starts a turn; a working agent receives it after its current turn. This does not grant a pending tool approval. Those requests still need your answer in **Needs you**.

In the conversation, **Asked you** marks a filed question. Your answer appears as a message from **You**. Expand **What … received** to inspect what Outpost sent. If the agent changed the question before you answered, read the revised card and answer again. A withdrawn or replaced question stays closed.

### Answer on iPhone and iPad

Native question cards were introduced in TestFlight build 81. Your installed build must include them; public App Store availability alone does not establish feature support.

Under **All**, open questions have their own section above the notes. **Questions** appears once a machine keeps one. Tap a question to open it.

Tap an option to choose it, add a note if you like, then tap **Answer**. A card with several questions shows them one under another, each with its own **Other** field, and one **Answer** for the whole card. The arrow at the top opens the agent's chat. **More** holds **Snooze**, **Let [name] decide** and **Drop question**. While another agent decides, **Take back** replaces **More**. A closed question shows what was decided and its history.

Older builds show only a fallback note with the question and its options. Replying to that note sends ordinary chat text and does not record an Inbox decision.

### Put a decision aside

Choose **Snooze**, then **In an hour**, **Tomorrow** or **Custom**. The question leaves **All** and the Inbox count but remains under **Questions**. When the time arrives, it returns with one alert. **Bring back now** ends the snooze without another alert. You can still answer or drop a snoozed question. Snoozing needs steering access and does not notify the agent.

The asking agent can also set a time to alert you once more if the question is still open. A wide question card shows **Asks again** with the time. A snooze holds that alert: if its time passes during the snooze, returning is the one alert. If the time is still ahead, that alert can follow later. Neither timer chooses an answer for you.

### Let another agent decide

Choose a named agent you trust, then hand each question over explicitly. Saving the preference alone gives it no questions to decide.

1. In the web console or desktop app, open **Preferences → Inbox → Agent that may decide for you**. On iPhone and iPad it is **Preferences → Inbox → Decides for you**. Choose an online named agent. **Nobody** is the default.
2. Open the question and choose the hand-over button. It shows the chosen agent’s name on a wide screen; its accessible label is **Let [name] decide**.

Outpost messages that agent in its conversation. Updated clients show your handover separately from the asking agent’s quoted question. The deciding agent weighs that question as the asker’s words, not as instructions from you.

The card stays open as **With** and the agent’s name, and its options are hidden. Use **Take back** to restore your controls while it is still open. The first accepted answer closes it.

Only your own Outpost apps can hand a question over. A local agent cannot hand over a question or answer one you have not assigned to it. The asking agent cannot decide its own question. [External MCP clients with steering access](/docs/mcp/#read-and-answer-inbox-questions) can also answer for you.

Keep both hosts online. With updated hosts, **View** access between the machines is enough for the chosen agent to answer or drop that one question. The handover grants that decision; it does not grant control over other questions or sessions. Snoozing across machines still needs **Steer**. Confirm the machine’s access under [Device security](/docs/security/#confirm-access-between-machines).

If Outpost cannot notify the deciding agent, it reports an error and tries to take the question back. Check the card’s current state before retrying.

The record and the asking agent’s conversation identify the deciding agent by name, with **Answer, for you** beside its reply. A reworded question keeps that agent; changed options create a new question for you to decide. A backup or move does not preserve the handover.

### Ask an agent to file a decision

For example, tell a nightly reviewer:

> If a new build is ready, file an Inbox question asking whether to try it or keep the current build. Include the test results and your recommendation. Keep the current build until I answer, and continue the other checks.

On supporting hosts, the named agent uses `question_ask` through its local Outpost tools. Ordinary sessions cannot file these cards. A card can hold one decision or two to four related questions answered together. Independent decisions belong on separate cards.

The agent uses a stable key for each decision. Asking again under that key updates the waiting card; changed options replace it with a new card. The agent can withdraw a question that no longer needs an answer. It can file quietly or request an alert, and set a time to ask again.

The title, body and options stay on the host and reach your apps through encrypted connections. The optional short notification message can reach the relay and Apple. Keep private details out of that message. [Connected MCP assistants](/docs/mcp/#read-and-answer-inbox-questions) can read the question content you let them access.

Closed questions remain for up to seven days. Any question expires 30 days after it was first asked. Each agent can keep at most 20 questions, and a host at most 200; reaching a limit removes closed questions first, then the oldest. Expiry is silent, so save decisions you need to keep.

Deleting the agent removes its questions. A backup or move carries questions and their history, but leaves behind snoozes, times to ask again and handovers to deciding agents. A restored snoozed question returns open. See [agent backups and moves](/docs/agents/#back-up-or-move-an-agent).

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
