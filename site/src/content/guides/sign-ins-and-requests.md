---
title: Handle sign-in links and tool requests
nav: Sign-ins and tool requests
group: Work with agents
order: 4.2
description: Finish a remote CLI sign-in from your own browser and answer an MCP tool in the same conversation.
---

## Open a sign-in link

When a CLI on your machine opens a sign-in URL through Outpost’s browser helper, a sign-in card appears in the session. Choose **Open** and sign in on the provider’s page. For a device-code flow, confirm the code the provider shows. The CLI on the machine can then continue.

Some tools finish at a `localhost` or `127.0.0.1` address. On your phone, that address points to the phone while the CLI is waiting on the remote machine. Copy the full final address from the browser, return to the sign-in card, paste it in the callback field and select **Finish**. Outpost delivers it to the waiting CLI. This lets you complete the sign-in without opening a terminal on that machine.

On a supporting iOS build, you can paste Safari’s copied callback even if it omits `http://`. Keep the port, path and everything after `?` intact. Outpost accepts only an HTTP loopback address on the port expected by that sign-in; an unrelated address will not work.

## Sign in to an MCP server

For a Claude Code session in the web console or desktop app, open **Details**, then find the server under **Tool servers**. Choose **Sign in** when offered, then **Open** or the copy button labelled **Copy link**. This server sign-in stays in Details; it does not add a card to the conversation.

If signing in on another device ends at a localhost address, paste that final address into the callback field in Details and choose **Finish**. When the server’s sign-in ends on the provider’s site instead, return to Details and choose **Reconnect** when offered.

These are sign-ins to a tool’s service. If Outpost asks you to sign in again when connecting to a new host, follow the [device-pairing instructions](/docs/security/#why-a-new-host-may-ask-you-to-sign-in-again).

## Answer a tool request

An MCP tool can pause to ask you for information. MCP calls this an elicitation. For example, a deployment tool might ask for an environment, a replica count and a region. Fill in the request beside the conversation and select **Submit**. The tool receives your choices and can resume its work.

A tool can also ask you to visit a URL. Review the destination, open it and finish the step on the provider’s site. Back in the session, choose **I’m done, continue** to tell the tool you finished. Opening the link alone leaves the request pending. Use **Decline** or **Cancel** when offered if you want to stop there.

Grok supports forms in its main conversation, but not MCP URL requests. Outpost cancels unsupported requests and shows a notice. Its child agents have [separate input limits](/docs/grok/#follow-background-work).

Codex can ask a question while continuing other work. You can still answer that question after its current turn finishes.

For a [decision filed in Inbox](/docs/inbox/#answer-a-named-agents-question), use its question card instead. This lets a named agent continue independent work while the decision waits; it is separate from the coding tool’s question or approval request.

## Answer Gemini’s questions

When Gemini’s standard question tool asks several questions, a supporting host shows them one at a time. Choose an option or type your own answer. When several choices are allowed, you can select more than one and add text.

Review your answers on the **Submit** tab. Select an answer there to edit it, then choose **Submit** to send the set. **Skip** declines the request. Other tools can still show a standard form.

## Review an approval

Read the action and its working folder before choosing **Allow** or **Deny**. Allow becomes available after a brief pause. For a long command, scroll to the end first. These checks help prevent an accidental approval before you have seen the whole command.

Outpost makes hidden control characters visible in command text. If the command differs from what you expected, discuss it with the agent or deny it. Opening a request never approves it.

## Read a blocked step

A step marked **Blocked** was refused by a rule, hook or automatic approval reviewer. Expand the step to read the reason. This differs from a request you chose to deny. A command step may show a short description; expand it to inspect the full command and result.
