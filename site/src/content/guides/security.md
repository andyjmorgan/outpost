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

Session history lives in a SQLite database on the machine. The coding CLI still sends requests to its model provider under your existing account and settings.

## What Outpost Cloud sees

Outpost Cloud forwards encrypted session records. It can see which account and machine connect, the connection times and how much traffic passes. It cannot decrypt the session content. Optional integrations have their own data flows. Connecting GitHub, for example, authorizes access to repository information.

## How a browser trusts a machine

On first connection, the browser remembers the machine’s public key supplied by Outpost Cloud. The host verifies a signed identity token binding the account to the browser’s key. Later connections use the remembered keys for a mutual Noise handshake.

This design relies on the identity provider, the first host key and the server that delivers the web console. If Agent Outpost says the machine’s identity changed, verify that you reinstalled the host before accepting its new key.

## When you enable MCP

When another agent delegates a coding task, the Agent Outpost MCP server is the endpoint that decrypts the session information it returns to that agent. Outpost Cloud forwards encrypted traffic between the MCP server and your machine. You choose whether clients can read session summaries or start and steer coding sessions. See [MCP setup and permissions](/docs/mcp/).

Agents inside Outpost use `outpost-local` without signing in to the external service. Calls to your other machines use an encrypted connection between the two machines. **Preferences → Device security** controls how far agents on each source machine can reach.

## Notification messages

Native iOS push notifications are separate from the encrypted session channel. If an agent includes a message in `notify_operator`, the relay and Apple receive that text. Omit private details or use the generic alert. See [iPhone notifications](/docs/ios/#use-native-app-notifications).

## Delete your account

To request deletion, email [andrew@andrewmorgan.ie](mailto:andrew@andrewmorgan.ie). If **Preferences → Account → Delete account** is available in your client, you can also use its confirmation dialog. Deletion removes your account, registered machines, settings, notification details and GitHub connection. It cannot be undone. Conversations and files remain on your own machines.

If the app reports an error, retry or contact us. Deletion is complete only when the operation succeeds. See the [privacy policy](/privacy/) for data handling and deletion details.
