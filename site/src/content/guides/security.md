---
title: How the encrypted connection works
nav: End-to-end encryption
group: Manage machines
order: 9
description: Learn which endpoints decrypt your session, what Outpost Cloud can see and what to check when a machine’s identity changes.
---

## From browser to machine

Each host opens its own outbound connection to Outpost Cloud. When you select a machine, your browser establishes an encrypted channel with that host through Outpost Cloud. Each endpoint encrypts the messages it sends and decrypts the ones it receives. This covers prompts, responses, diffs and terminal input and output.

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

In supported client and server versions, open **Preferences → Account → Delete account** and review the confirmation. Deletion removes your account, registered machines, settings, notification details and GitHub connection. It cannot be undone. Conversations and files remain on your own machines.

If the option is missing or the server cannot complete deletion, contact [andrew@andrewmorgan.ie](mailto:andrew@andrewmorgan.ie). An error can require a retry; do not assume the account was deleted until the operation succeeds. See the [privacy policy](/privacy/) for data handling and deletion details.
