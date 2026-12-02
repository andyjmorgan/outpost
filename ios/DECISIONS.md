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
- **Project generation:** `ios/project.yml` is the source, built with xcodegen. The generated `Outpost.xcodeproj` isn't checked in, so it can't drift from the YAML or cause merge conflicts.
- **Live transport tests:**
  - `OutpostTransportLiveTests` runs against a dev relay only when `OUTPOST_DEV_RELAY` is set; otherwise every test is skipped.
  - It checks each outcome in the captured-traffic note against the real host agent.
  - To run it, start the §6 relay and host, then run `OUTPOST_DEV_RELAY=http://127.0.0.1:18080 swift test` in `ios/OutpostKit`.
- **Toasts:** the connection manager emits `ToastEvent`s as data, with the web's ids, copy and durations. The app shows them with a plain stand-in until the design-system banner exists in slice 3.
- **First reconnect toast:** the 600 ms grace on try 1 is implemented as the spec prescribes. A reconnect that finishes inside it shows neither the loading toast nor the success toast.
- **Swift wire types come from a small emitter, not quicktype.**
  - The addendum asked for quicktype. Its Swift `--just-types` output has no `CodingKeys`, so fields renamed for Swift (`class`, `protocol`) never decode. Its full output adds `JSONAny` helper classes that are neither `Sendable` nor `Equatable`.
  - `ios/scripts/gen-wire-swift.py` instead reads the same bundled schema and emits structs with explicit coding, plus the typed method catalogue.
  - The spec's tolerance rules are built in: unknown enum values are kept, arrays that are null or missing decode as empty, an element that fails to decode is dropped, and open objects are `JSONValue`.
  - Proof: every exchange in `wire.golden` and in the three contract captures decodes as its method's type.
- **Fixtures are committed, extracted copies.**
  - `ios/scripts/sync-fixtures.py` copies `internal/e2e/testdata/*.golden` and extracts the vault's `.json.md` capture wrappers byte for byte into `OutpostWireTests/Fixtures`.
  - The tests then run anywhere, CI included, without the vault. Rerun the script when the golden files or captures change.
- **Colours live in code, not an asset catalog.**
  - The colour-tokens note overrides the handover here: the palette is a second axis chosen at run time, so `OutpostColors` resolves palette × scheme and is injected through `\.op`.
  - Increase Contrast swaps faint to muted and border to border-strong.
- **Plex fonts:**
  - The five faces the web uses are copied from the owner's DonkeyWork-Sandbox repo, with their OFL licence. Only the font files were taken from that repo.
  - Their PostScript names are `IBMPlexSans`, `IBMPlexSans-Medm`, `IBMPlexSans-SmBld`, `IBMPlexMono` and `IBMPlexMono-Medm`, which answers the typography note's open question.
  - The four extra faces the spec asks for (Sans Italic and SemiBold Italic, Mono SemiBold and Italic) aren't bundled yet. Until they are, italics and Mono SemiBold are synthesised, as on the web.
- **App icon:** built from the brand-mark SVG on a full-bleed 916 × 916 square. The chip stays on the top edge and the extra 33 units go at the bottom, rather than centring the bounding box, which would float the chip off its edge. There are default, dark and tinted variants.
- **Text fields use a modifier, `.opField()`, not a `TextFieldStyle`.** Swift 6 rejects the style's configuration crossing to the main actor.
- **Measured-width layout:** `\.layoutIsRegular` is set at the root from the window's width (at least 768 pt), never from `horizontalSizeClass`. Components read it instead of the size class the spec snippets use.
- **Phone navigation is a drawer, not tabs.**
  - The spec disagrees with itself here. Section 05's navigation note prescribes a `TabView`; section 14 says the drawer becomes a stack's root list; the handover's non-negotiable 3 says "drawer and stack navigation".
  - I followed the handover: below 768 pt the hamburger opens the same 256 pt navigation the web's drawer has, over one `NavigationStack`.
  - The question is raised with the owner in the exchange folder.
- **The regular layout is a custom sidebar plus a detail stack, not `NavigationSplitView`.** `NavigationSplitView` collapses to one column whenever the size class is compact, which is what a landscape iPhone reports at 874 pt. The rule is measured window width, safe-area insets included.
- **Badges:** the Activity and Agents rows carry the spec's iOS-only badge, showing how many of their sessions are waiting.
- **The dev agent needs the fake CLIs' log variables.** `FAKE_CLAUDE_LOG` and `FAKE_CODEX_LOG` must be set when starting `outpost-host` with the stand-in CLIs, or every turn fails. Handover §6 leaves them out.
- **The request-card note's `questionmark.shield` symbol doesn't exist.** The card uses the shipped lucide `shield-question` mark instead, which the iconography note already lists as shipped.
- **Conversation scrolling:** iOS 18's `defaultScrollAnchor(_:for: .sizeChanges)` anchors to the bottom while the view is within 80 pt of the end, and to the top otherwise. New items and the pinned card coming or going keep the end in view, and nothing moves under someone who has scrolled up. Without this, `LazyVStack` left the conversation offset when the bottom inset shrank.
- **Drafts persist per machine and session across launches** (the spec's proposal), in `UserDefaults`.
- **Markdown uses a small in-house block parser for now.**
  - The spec prescribes Apple's `swift-markdown`, but adding it means downloading a dependency, which needs the owner's go-ahead.
  - `OutpostModel/MarkdownBlocks.swift` splits replies into headings, paragraphs, nested and task lists, quotes, fenced code, aligned tables and rules. Inline formatting uses Foundation's Markdown parser.
  - Swapping in `swift-markdown` later changes only the parser.
- **The canvas gallery** is a debug screen under Preferences › Developer that draws every item shape from fixed data, as the handover asks.
- **Sidebar and drawer status uses a trailing symbol, not the spec's ring (owner's call).** The 1 px warning or danger outline around the session mark is replaced by a 14 pt symbol at the row's end: the request kind's icon in `warning` when the session needs you, `exclamationmark.circle` in `danger` when it failed. It is a separate commit so it can be reverted alone.
