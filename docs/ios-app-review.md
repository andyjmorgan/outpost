# Submitting the iOS app for App Review

The app itself is ready for review: it has a privacy manifest, a purpose string for every permission it can ask for, push for production, and no debug screens in Release. Four things are still missing before a submission can pass, and only the owner can supply them.

## What blocks approval

1. **Sign in with Apple, or another private sign-in (guideline 4.8).** An app that uses a third-party sign-in must also offer one that limits data to name and email and lets people hide their email. Sign in with Apple meets that, and the app now offers it beside Google, GitHub and Microsoft: Keycloak's Apple identity provider is set up, and its button follows Apple's rules for a logo-only button (Apple's own logo artwork, black on white, the same size as the others). What is left is to complete one sign-in with an Apple Account on a device. Nothing else tests the signing key.
2. **Deleting an account from inside the app (guideline 5.1.1(v)).** Signing in creates an account, so the app must offer a way to delete it. The server has no account deletion endpoint yet. The proposal: `DELETE /api/v1/account` removes the user, their devices, push installations and GitHub link, and revokes their tokens. Then Preferences → Account gets a Delete account button behind a confirmation.
3. **A way for the reviewer to use the app (guideline 2.1).** The app does nothing without a signed-in account and an online machine. The reviewer needs a demo account whose sign-in works without a code sent to a phone, and at least one machine left online during review, with a session or two in it.

   Set `OUTPOST_FEATURE_PASSWORD_SIGNIN=true` on the server. The sign-in screen then shows "Use a password", which opens Keycloak's own page. Its password form sits under "Use a password" there too. Keycloak has no registration, so make the demo account by hand in the `outpost` realm: verified email, a password, no required actions and no one-time code.
4. **A privacy policy URL.** App Store Connect requires one, and the site has no privacy page yet.

## App Store Connect answers

App Privacy: data collected, all linked to the user, none used for tracking, all for app functionality:

- name and email address, from the sign-in provider
- user ID
- device ID: the push installation ID and its APNs token

Messages and photos are not collected. The app sends them to the person's machine inside a Noise channel that is end-to-end encrypted, and the relay holds no keys (`internal/securechannel`). Sessions are stored only on the machine, and the server's tables hold no session content. Push alerts use fixed text and an opaque session ID. Machines that opt in send message outlines without values, and the app does not send them.

Export compliance: `ITSAppUsesNonExemptEncryption` stays `false`. The channel is `Noise_IK_25519_ChaChaPoly_SHA256` and `Noise_KK_25519_ChaChaPoly_SHA256`, which use only standard algorithms. On iOS every primitive comes from CryptoKit, and the relay connection uses URLSession TLS. The app has no proprietary or non-standard cryptography and ships no crypto library of its own. That makes it a mass-market product, and since 2021 those need no yearly self-classification report.

Other fields:

- Category: Developer Tools.
- Age rating: 4+. There is no user-generated content shared between people, and the browser is limited to the person's own machines.
- Support URL: the site's home page or the GitHub repository.
- Screenshots: iPhone 6.9-inch and iPad 13-inch.

## Notes for the reviewer

> Outpost lets you watch and steer coding agents (Claude Code, Codex, Gemini) that run on your own computers. Tap "Use a password" on the sign-in screen, then "Use a password" again, and sign in with the demo account below. The machine "review-box" stays online during review and has sessions to open. Tap a session to read it, send a message from the composer, and open Machines to see the computer's status, terminal and files.
>
> Demo account: <email> / <password>
>
> The terminal and files views connect only to the person's own machines, through an agent they install themselves. The app downloads no code.
