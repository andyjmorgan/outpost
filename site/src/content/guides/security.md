---
title: How the encrypted connection works
nav: End-to-end encryption
group: Manage machines
order: 9
description: Learn which endpoints decrypt your session, what Outpost Cloud can see and what to check when a machine’s identity changes.
---

<span id="from-browser-to-machine"></span>

## From your device to the host

Each host opens an outbound connection to Outpost Cloud. When you select a machine, your app or browser establishes an encrypted channel with that host. This covers prompts, replies, diffs and terminal input and output. Each endpoint holds the keys for its side of the connection.

Updated clients can carry several hosts’ channels over one relay connection. Each host still has its own encrypted channel and keys. Sharing the transport does not share session contents between hosts.

With a compatible desktop app and host on the same computer, their encrypted session traffic takes a direct local path. Other machines use the relay. The local path still authenticates the device and encrypts the session; see [desktop connections](/docs/desktop/#connect-to-the-host-on-this-computer).

Session history lives in a SQLite database on the machine. The coding CLI still sends requests to its model provider under your existing account and settings.

## What Outpost Cloud sees

Outpost Cloud forwards encrypted session records. It can see which account and machine connect, the connection times and how much traffic passes. It cannot decrypt the session content. Optional integrations have their own data flows. Connecting GitHub, for example, authorizes access to repository information.

The service also keeps machine names, account settings and optional integration details. Updated servers encrypt machine names, GitHub usernames and tokens, and push tokens at rest with a server-held key. This protects stored data; the service can still read it. It is separate from the end-to-end encryption of your conversations.

Optional [session groups](/docs/mcp/#keep-related-sessions-in-a-group) also live on the server. Their names are encrypted at rest; membership records contain machine and session identifiers. Group order, folded groups and [Activity layout choices](/docs/web-console/#group-related-work) are saved with your account too. This information is readable by the service, not end-to-end encrypted session content.

## How a browser trusts a machine

On first connection, the browser remembers the machine’s public key supplied by Outpost Cloud. The host verifies a signed identity token binding the account to the browser’s key. Later connections use the remembered keys for a mutual Noise handshake.

This design relies on the identity provider, the first host key and the server that delivers the web console. If Agent Outpost says the machine’s identity changed, verify that you reinstalled the host before accepting its new key.

## Why a new host may ask you to sign in again

Being signed in to Outpost and being trusted by a particular host are separate checks. Before accepting a new app or browser, the host verifies signed proof that links your account to that device’s encryption key. The encrypted handshake also proves that the device holds the corresponding private key. This establishes who is at the other end of the end-to-end encrypted connection.

That pairing proof has an expiry time. Outpost can still show you as signed in after it expires, and hosts that already trust your device can keep recognizing it. A newly added host may need you to sign in again to issue fresh proof. The same can happen when you use a new browser or phone, or clear a browser’s site data.

Use the same Outpost account when the prompt opens. On iPhone or iPad, choose **Sign in again** on the machine page; the server’s sign-in page offers the available providers. The web console may redirect you through sign-in automatically. If your identity provider still has an active session, it may return you without asking you to type your credentials again.

After signing in, return to **Machines** and open the host. You do not need to reinstall it for this check. A warning that the host’s identity has changed is a different situation: verify the host before accepting a new key.

## Confirm access between machines

Your hosts do not trust each other just because the relay lists them under your account. From a browser that already trusts the hosts, open **Preferences → Device security**. Review each source machine’s **View** or **Steer** level, then choose **Apply** for machines waiting for confirmation.

View allows reading sessions, folders and status on your other machines. Steer also allows starting and controlling sessions, including full-access sessions, and using terminals, files and Git. Confirm Steer only for a machine whose agents should have that access.

If you explicitly [hand an Inbox question to a named agent](/docs/inbox/#let-another-agent-decide), updated hosts let that agent answer or drop it at View. This grants only that decision. Snoozing across machines still needs Steer; other questions remain outside the grant.

After older hosts update, their cross-machine calls may stop until you apply this confirmation once. New hosts also need confirmation. The browser sends the trusted machine identities over the encrypted channels, so the relay cannot grant itself access by changing its directory. This is separate from signing in again to pair your phone or browser with a new host.

## When you enable MCP

When another agent delegates a coding task, the Agent Outpost MCP server is the endpoint that decrypts the session information it returns to that agent. Outpost Cloud forwards encrypted traffic between the MCP server and your machine. You choose whether clients can read session summaries or start and steer coding sessions. See [MCP setup and permissions](/docs/mcp/).

Agents inside Outpost use `outpost-local` without signing in to the external service. Calls to your other machines use an encrypted connection between the two machines. **Preferences → Device security** controls how far agents on each source machine can reach.

## Notification messages

To route alerts, the relay receives temporary app activity and confirmation that a request was displayed, including machine, session and request identifiers. These reports contain no conversation text or keyboard and mouse events. The relay forwards encrypted session traffic but cannot decrypt it. See [notification routing](/docs/notifications/).

Desktop notification text is passed from the app to your operating system’s notification service. It comes from the encrypted session connection and does not pass through the relay as readable text, except for the message in a note an agent sends with `notify_operator`.

Native iOS push notifications are separate from the encrypted session channel. If an agent includes a message in `notify_operator`, the relay receives that text, and Apple does too when the note is sent to a phone. Omit private details or use the generic alert. See [iPhone notifications](/docs/ios/#use-native-app-notifications).

A supporting host can also store a separate title and Markdown body for an [Inbox review note](/docs/inbox/). Those fields stay on the host and travel to your app through its encrypted connection; they are not sent in the push notification. The short alert message remains subject to the relay and Apple rules above.

A phone alert from an agent also carries the sender’s name and any icon URL to the relay and to Apple. The phone fetches the icon from its host, which can see the phone’s IP address. Session titles are never included. See [notification sender details](/docs/notifications/#show-who-sent-an-iphone-notification).

## Delete your account

To request deletion, email [andrew@andrewmorgan.ie](mailto:andrew@andrewmorgan.ie). If **Preferences → Account → Delete account** is available in your client, you can also use its confirmation dialog. Deletion removes your account, registered machines, settings, notification details and GitHub connection. It cannot be undone. Conversations and files remain on your own machines.

If the app reports an error, retry or contact us. Deletion is complete only when the operation succeeds. See the [privacy policy](/privacy/) for data handling and deletion details.
