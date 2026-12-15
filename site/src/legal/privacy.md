## Summary

Outpost keeps account and connection information so you can use coding agents on your own machines. Its cloud relay cannot read the encrypted session traffic between your device and a host.

Outpost is a service for watching and steering coding agents, such as Claude Code, Codex and Gemini, that run on computers you own. It includes the web dashboard, desktop app, iOS and iPadOS app, host agents and the server that connects them. This policy covers all of them. Outpost is run by Andrew Morgan, 190 Corbawn Wood, Shankill, Dublin D18 K026, Ireland, referred to here as "we".

This policy explains the data we handle:

- we keep your name, email address, an account ID, a list of your machines and devices, your settings, and the tokens needed to send you notifications and reach GitHub for you
- your host stores conversations, files and session history; the app and browser reach them through an encrypted connection
- optional hosted MCP access and notification messages have separate data flows, explained below
- we do not sell your data, show ads or track you across other apps and websites
- you can ask us to delete your account at any time

## What we collect

We handle the following account and service information:

| What | Examples | Where it comes from |
| --- | --- | --- |
| Account details | Your name, email address and an account ID | The sign-in provider you choose: Apple, GitHub, Google or Microsoft |
| Your machines | Each machine's name, the name you give it, its operating system and processor type, the Outpost agent version, its public key, when it was added and when it last connected, and the access level you set | The Outpost agent on that machine, and you |
| Your devices | A public key for each browser or phone you use, so your machines can recognise it | The app or dashboard, when you first connect to a machine |
| Notification details | A random installation ID and the Apple push token for each iPhone or iPad that has notifications turned on | The iOS app, if you allow notifications |
| Notification messages | Fixed session alerts, or the short status message an agent explicitly sends | Your host, when it requests a notification |
| Notification sender | An agent’s name and icon URL, or the coding tool’s name for an ordinary session | Your host, on a phone alert from an agent |
| Notification routing | A random client ID, app type, temporary activity status, and confirmation that an app displayed a request, with machine, session and request IDs | Your app or browser |
| Settings | Your choices in Preferences, such as appearance, default permissions and quiet mode | You |
| GitHub connection | Your GitHub username and the access token GitHub gives us | GitHub, only if you connect it |
| Agent schedules and wakes | When an agent or session on one of your machines should next run | Your machines |
| Session groups | Group names and the machine and session IDs belonging to each group | You or an authorized MCP client |
| Optional diagnostics | The field names and types of messages Outpost could not display, never their contents | Your machines, only if you turn on "Report messages Outpost cannot show" |
| Server logs and counts | Request times, IP addresses and error details in our logs, and totals such as how many machines are connected | Our server, as it runs |

Your favourite agents are stored on each agent's home machine. They sync to your devices through the encrypted channel and are not stored in your account settings.

## What stays on your machines

Your host stores conversations, code, files, terminal sessions and attachments on your own machines.

Supporting hosts also save agent notes, fired reminders and their read state. [Inbox](/docs/inbox/) shares them with connected clients through the encrypted channel. A note’s separate title and Markdown body stay on the host; only the short alert message follows the notification path described below. Read notes expire after seven days from being marked read, and all notes after 30 days from creation. Limits of 20 notes per session and 200 per host can remove older notes sooner. Dismissing a note removes it. Completing or deleting a session removes all its Inbox notes.

When you use the app or dashboard, each device opens an end-to-end encrypted channel to your machine. The cloud relay forwards that traffic without the keys to read it.

If you enable the hosted Outpost MCP service for an external agent, that service acts as an authorized client. It decrypts the session information it returns to that agent. Your MCP access settings control what it can read or do. See [MCP access and permissions](/docs/mcp/).

The coding CLI on your host also sends requests to its model provider under your account and settings. The provider handles those requests under its own terms and privacy policy.

Automatic session notifications use fixed wording, such as "A session has a question for you", and a session ID. An agent can also send an explicit note with a short message. Our server receives that message even when it is shown only in an app. Apple receives it when it is sent through push notifications. Keep private information out of notification messages.

A phone alert from an agent includes the sending agent’s name and any icon URL, which our server and Apple receive. Ordinary sessions send the coding tool’s name, never the session title. Your phone fetches the icon from the agent’s chosen icon host, which can see its IP address. This is separate from the encrypted session connection.

To decide whether to alert your phone, clients report temporary activity; supporting clients also confirm when they display a request. These reports contain no conversation text or keyboard and mouse events. The relay still forwards encrypted session traffic without the keys to read it. Activity reports keep no history. Desktop notification text goes to your computer’s notification service. Automatic request text comes from the encrypted session connection; an agent’s explicit note also passes through the relay as described above.

If you use dictation in the native iOS app, it asks for microphone and speech recognition permission. It uses on-device recognition where supported; otherwise, recognition may use Apple’s speech service. The transcribed text becomes your draft prompt. Review it before sending it to the agent.

We do not use advertising IDs, and we do not use your data to train AI models.

## How we use it

We use your data only to run Outpost for you.

| Use | Data used | Legal basis (UK and EU) |
| --- | --- | --- |
| Signing you in and keeping your account | Account details | Providing the service you asked for (contract) |
| Connecting you to your machines and showing which are online | Your machines, your devices | Contract |
| Sending session and agent notifications | Notification details, messages, routing reports and optional sender details | Contract, and your consent to notifications on your device |
| Returning session information to an external agent you connect | Session information allowed by your MCP settings | Contract, when you enable hosted MCP access |
| Remembering your settings across devices | Settings | Contract |
| Organizing related sessions across machines | Session groups you create | Contract |
| Listing your repositories and branches when you start a session | GitHub connection | Contract, and only once you connect GitHub |
| Starting scheduled agents and session follow-ups | Agent schedules and wakes | Contract |
| Fixing messages the app cannot display | Optional diagnostics | Your consent, which you can withdraw in Preferences |
| Keeping the service secure and working | Server logs and counts | Our legitimate interest in running a safe, reliable service |

We do not use your data for advertising, profiling or tracking.

## Who we share it with

We do not sell your data. We share it only with the services Outpost needs to work.

| Service | What they receive | Why |
| --- | --- | --- |
| Your sign-in provider (Apple, GitHub, Google or Microsoft) | The sign-in request; they tell us your name and email address | To confirm who you are |
| Apple Push Notification service | Your push token and notification wording; sender names and icon URLs when you enable that option | To deliver notifications to your iPhone or iPad |
| An agent’s icon host | Your phone’s IP address and a request for the icon | To display the sender’s icon when you enable that option |
| Apple speech recognition | Microphone audio when on-device recognition is unavailable and you use native iOS dictation | To turn speech into a draft prompt |
| GitHub | Requests made with your GitHub token | To list your repositories and branches, only if you connect GitHub |
| Cloudflare | Your connection to our server passes through Cloudflare's network | To reach our server securely |
| Datadog | Operational logs, error details and metrics through its EU service | To monitor availability and investigate failures |

We may also share data if the law requires it, for example to answer a valid court order.

## Where it is stored and how long we keep it

Our servers, account database and database backups run on infrastructure operated by Andrew Morgan in Ireland. The service providers listed above process the information described in their rows. Their processing is not necessarily limited to Ireland.

Updated servers encrypt machine names, GitHub usernames and tokens, Apple push tokens and internal relay tokens with a server-held key. Optional group names use the same kind of encryption; group memberships contain machine and session IDs. This protects stored data, but the service can read it. It is not end-to-end encryption and does not cover every account field or setting.

We keep account information while you have an account. Deleting the account removes it from the active service. Backup copies follow their backup retention cycle.

If you remove a machine or turn off notifications on a device, we delete its details. If you disconnect GitHub, we delete your GitHub token and ask GitHub to revoke it.

We are verifying the server-log retention period before publishing a fixed number of days. For current retention details, contact [andrew@andrewmorgan.ie](mailto:andrew@andrewmorgan.ie).

### Deleting your account

To request account deletion, email [andrew@andrewmorgan.ie](mailto:andrew@andrewmorgan.ie). If your app shows **Preferences → Account → Delete account**, you can also use that option. If it reports an error, retry or contact us.

Deletion removes your account details, registered machines, devices, settings, notification details, GitHub connection and session groups. It signs you out everywhere and cannot be undone.

We temporarily keep a one-way hash of your account ID to block old sign-in tokens. We erase the hash after the time allowed for those tokens to expire.

Deleting your account does not delete conversations or files on your hosts. To remove Outpost's local history, uninstall the host and delete its data folder on each machine. Manage your project files separately.

## Your rights

You can ask us at any time to see, correct, export or delete the data we hold about you.

You can also object to how we use it, or ask us to limit it. Where we rely on your consent, you can withdraw it at any time, and that does not affect what we did before. To use any of these rights, email [andrew@andrewmorgan.ie](mailto:andrew@andrewmorgan.ie). We will answer within one month.

If you are unhappy with how we handle your data, you can complain to your data protection authority. In Ireland that is the [Data Protection Commission](https://www.dataprotection.ie), and in the UK the [Information Commissioner's Office](https://ico.org.uk).

## Children

Outpost is not meant for anyone under 16, and we do not knowingly collect data from them. If you think a child has given us data, email [andrew@andrewmorgan.ie](mailto:andrew@andrewmorgan.ie) and we will delete it.

## Changes to this policy

If we change this policy, we will update the date at the top. If a change affects how we use your data, we will tell you in the app or by email before it takes effect.

## Contact

Andrew Morgan, 190 Corbawn Wood, Shankill, Dublin D18 K026, Ireland, [andrew@andrewmorgan.ie](mailto:andrew@andrewmorgan.ie).
