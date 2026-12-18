---
title: Review agent notes in Inbox
nav: Inbox
group: Work with agents
order: 4.35
description: Read an agent’s report, answer a named agent’s question and keep track of notes and reminders across devices.
---

Use Inbox to return to an agent’s report after its alert disappears. A release reviewer can leave its findings for you, a builder can send a screenshot for review, and a session reminder can bring you back to unfinished work.

## Turn on Inbox

In an updated web console or desktop app, turn on **Preferences → Labs → Inbox**. This needs a supporting server and hosts. Open **Inbox** from the bottom icon row, between **Triggers** and **Machines**. It replaces the **Notes** bell. On a phone browser, open the navigation drawer first.

On a supporting iPhone or iPad build, the same Labs switch replaces **Notes** with the Inbox tray beside **Usage**. Find it at the bottom of the iPad sidebar or phone drawer. Native Inbox was introduced in TestFlight build 79; public App Store availability alone does not confirm that your installed build includes it.

Keep the hosts online. Inbox reads their saved notes through your encrypted connections. Reading needs view access; marking notes read or unread, dismissing them and replying need steering access.

## Read and reply

Choose **All** to see what is waiting or **Unread** to focus on notes you have not marked read. In the web console and desktop app, a blue count on the Inbox icon adds open questions to unread notes, and reads **99+** above 99. Hover over the icon or focus it with the keyboard to see how many of each. In the native app a dot marks unread notes. Screen readers announce the count with the icon’s name.

Inbox contains agent notifications, review notes, reminders that have fired and [questions from named agents](#answer-a-named-agents-question). A session’s own questions and approvals stay in **Needs you**. [Activity tracks unread session replies](#find-unread-session-replies).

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

## Answer a named agent’s question

A named agent that needs a decision can file a question and carry on with other work. A nightly agent might ask whether to switch to a new build, then finish tonight’s run on the old one while it waits for you.

In the web console and desktop app, open questions lead the list under **Questions**, and the **Questions** filter also keeps closed ones for seven days. Select a question to read what the agent wrote, with its images and diagrams.

- Choose an option, or press its number. Choosing sends nothing.
- Add a note if you want to qualify the choice. Where the agent allows it, you can type your own answer and choose no option.
- Choose **Answer**, or press Enter, to send it. A card with several questions asks for each in turn, then shows your answers for review before **Answer**.
- **Snooze** puts the question aside until a time you choose. It leaves **All** and the count on the Inbox icon, stays under **Questions**, and comes back with one alert. Choose **Bring back now** from the same menu to end the snooze early. The agent is not told about a snooze.
- **Drop** closes the question without an answer and tells the agent to stop waiting.
- **Open** takes you to the agent’s conversation.

Answering, snoozing and dropping need steering access to the agent’s machine. With view access you can read the question and its options.

### Let another agent decide

You can let one of your named agents decide a question for you, one question at a time.

1. In **Preferences**, under **Inbox**, choose the **Agent that may decide for you**. **Nobody** is the default.
2. An open question then has a button with that agent’s name. Choose it to hand the question over.

Outpost tells that agent in its conversation, as a message from you. The question stays in the list as **With** and the agent’s name, and its card shows who is deciding in place of the options. Choose **Take back** to decide it yourself after all.

The agent’s answer is recorded under its own name, never as yours. The card says **Answered by** that agent, the asking agent is told the answer came from a delegate, and its conversation shows the answer under that agent’s name with **Answer, for you**.

- Only the question you hand over can be answered by that agent. Every other question refuses it, and no agent can hand a question over or choose itself.
- The agent that asked cannot be handed its own question.
- If the asking agent changes the options, that is a new question and it comes back to you.
- When the two agents live on different machines, the deciding agent’s machine needs **Steer** access to the asking agent’s machine, under **Preferences → Device security**.
- The choice in Preferences keeps where the agent lives, not its name.

Outpost then starts a turn for the agent with the question, the agent’s own reminder of what it was doing, and your answer. In the agent’s conversation the question appears as **Asked you** and your answer as a message from **You**. Open **What … received** under it to see the text the agent was sent.

If the agent changes the question while you are reading it, Outpost refuses the answer and asks you to read it again. An agent can also withdraw a question or replace it with a new one; the closed card says which.

To ask for this, tell a named agent, for example:

> If you are unsure whether to renew the certificate early, file a question in my Inbox with the options and your recommendation, then carry on with the rest of the run.

An agent can also name a time to ask again. If the question is still open then, you are alerted once more, and the card shows the date under its options. Outpost never answers for you, and a question does not repeat its alert otherwise.

On supporting hosts the agent uses `question_ask`. The title, body and options stay on the host. Only the optional short lock-screen line leaves it, as with a note. Questions follow the same limits as notes: a closed question stays for seven days, any question expires 30 days after it was asked, and deleting the agent removes its questions.

The native app does not draw question cards yet. There the alert leaves a note with the question and its options, and you answer from the web console or desktop app.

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
