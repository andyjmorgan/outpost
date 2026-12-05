## Summary

Outpost keeps the information needed to sign you in and connect you to your own machines. Its cloud relay cannot read encrypted session traffic.

Outpost is a service for watching and steering coding agents, such as Claude Code, Codex and Gemini, that run on computers you own. It includes the web dashboard, desktop app, iOS and iPadOS app, host agents and the server that connects them. This policy covers all of them. Outpost is run by Andrew Morgan, 190 Corbawn Wood, Shankill, Dublin D18 K026, Ireland, referred to here as "we".

In short:

- we keep your name, email address, an account ID, a list of your machines and devices, your settings, and the tokens needed to send you notifications and reach GitHub for you
- your conversations, code, files, terminal sessions and photos stay on your own machines, and they travel through our server encrypted so that we cannot read them
- we do not sell your data, show ads or track you across other apps and websites
- you can ask us to delete your account at any time

## What we collect

We collect the following, and nothing else.

| What | Examples | Where it comes from |
| --- | --- | --- |
| Account details | Your name, email address and an account ID | The sign-in provider you choose: Google, GitHub or Microsoft |
| Your machines | Each machine's name, the name you give it, its operating system and processor type, the Outpost agent version, its public key, when it was added and when it last connected, and the access level you set | The Outpost agent on that machine, and you |
| Your devices | A public key for each browser or phone you use, so your machines can recognise it | The app or dashboard, when you first connect to a machine |
| Notification details | A random installation ID and the Apple push token for each iPhone or iPad that has notifications turned on | The iOS app, if you allow notifications |
| Settings | Your choices in Preferences, such as appearance, default permissions and quiet mode | You |
| GitHub connection | Your GitHub username and the access token GitHub gives us | GitHub, only if you connect it |
| Agent schedules | When a scheduled agent on one of your machines should next start | Your machines |
| Optional diagnostics | The field names and types of messages Outpost could not display, never their contents | Your machines, only if you turn on "Report messages Outpost cannot show" |
| Server logs and counts | Request times, IP addresses and error details in our logs, and totals such as how many machines are connected | Our server, as it runs |

Which agents you mark as favourites is stored on each agent's own machine and reaches your devices through the encrypted channel, so it is never sent to us.

## What stays on your machines

Your host stores conversations, code, files, terminal sessions and attachments on your own machines.

When you use the app or dashboard, each device opens an end-to-end encrypted channel to your machine. The cloud relay forwards that traffic without the keys to read it.

If you enable the hosted Outpost MCP service for an external agent, that service acts as an authorized client. It decrypts the session information it returns to that agent. Your MCP access settings control what it can read or do. See [MCP access and permissions](/docs/mcp/).

Automatic session notifications use fixed wording, such as "A session has a question for you", and a session ID. An agent can also send an explicit status notification with a short message. Our server and Apple receive that message for delivery to your lock screen. Keep private information out of notification messages.

We do not use advertising IDs, and we do not use your data to train AI models.

## How we use it

We use your data only to run Outpost for you.

| Use | Data used | Legal basis (UK and EU) |
| --- | --- | --- |
| Signing you in and keeping your account | Account details | Providing the service you asked for (contract) |
| Connecting you to your machines and showing which are online | Your machines, your devices | Contract |
| Sending notifications when a session needs you | Notification details | Contract, and your consent to notifications on your device |
| Remembering your settings across devices | Settings | Contract |
| Listing your repositories and branches when you start a session | GitHub connection | Contract, and only once you connect GitHub |
| Starting scheduled agents on time | Agent schedules | Contract |
| Fixing messages the app cannot display | Optional diagnostics | Your consent, which you can withdraw in Preferences |
| Keeping the service secure and working | Server logs and counts | Our legitimate interest in running a safe, reliable service |

We do not use your data for advertising, profiling or tracking.

## Who we share it with

We do not sell your data. We share it only with the services Outpost needs to work.

| Service | What they receive | Why |
| --- | --- | --- |
| Your sign-in provider (Google, GitHub or Microsoft) | The sign-in request; they tell us your name and email address | To confirm who you are |
| Apple Push Notification service | Your push token and the notification wording | To deliver notifications to your iPhone or iPad |
| GitHub | Requests made with your GitHub token | To list your repositories and branches, only if you connect GitHub |
| Cloudflare | Your connection to our server passes through Cloudflare's network | To reach our server securely |
| Datadog | Operational logs, error details and metrics through its EU service, without encrypted conversation content | To monitor availability and investigate failures |

We may also share data if the law requires it, for example to answer a valid court order.

## Where it is stored and how long we keep it

We keep your data while you have an account, and delete it when you delete the account.

- Our servers, account database and database backups run on infrastructure operated by Andrew Morgan in Ireland. Service providers listed above process the information described in their rows; this does not mean all provider processing takes place in Ireland.
- If you remove a machine or turn off notifications on a device, we delete its details.
- If you disconnect GitHub, we delete your GitHub token and ask GitHub to revoke it.
- Server logs are deleted after [number] days.

### Deleting your account

You can delete your account in the iOS app or web dashboard under Preferences, then Account, or by emailing [andrew@andrewmorgan.ie](mailto:andrew@andrewmorgan.ie). Deleting it removes your account details, machines, devices, settings, notification details and GitHub connection, and signs you out everywhere. It cannot be undone.

We temporarily keep a one-way hash of your account ID to block old sign-in tokens. We erase the hash after the time allowed for those tokens to expire.

Your conversations and files stay on your own machines, because we never had them. To remove them, uninstall the Outpost agent and delete its data folder on each machine.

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
