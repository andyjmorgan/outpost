# Outpost iOS: decisions

Choices I made where the spec and handover were silent. Each one can be reversed.

## 2026-12-02

- **Repository:** the app lives in `ios/` in `andyjmorgan/outpost`, on a feature branch. The handover left this blank and named this as one option. It keeps the app next to `wire/host.openrpc.json`, which the models are generated from.
- **Spec location:** `~/Documents/Obsidian Vault/Projects/Outpost/iOS App Spec`.
- **Package before app:**
  - Transport and model code goes in a Swift package, `ios/OutpostKit`. The Xcode app target is added at slice 3 or 4.
  - The package runs under `swift test` on macOS in seconds, so CI doesn't need a simulator for the protocol tests.
  - The package declares macOS 15 only so it can be tested; the app's minimum stays iOS 18.
- **Swift Testing over XCTest:** for the package's unit tests. `@Test(arguments:)` runs every vector once per pattern.
- **Handshake intermediates:**
  - `NoiseInitiator` records named intermediate values only when the internal `recordsTranscript` flag is set, and only tests set it.
  - This is how the tests check every intermediate value, as the spec asks.
  - Production code never sets the flag, so key material isn't copied anywhere else.
- **Ephemeral key "zeroing":** CryptoKit has no way to wipe a private key. The initiator drops its reference after message 2, which is the closest equivalent to the web's `fill(0)`.
