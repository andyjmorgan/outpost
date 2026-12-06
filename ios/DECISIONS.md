# Outpost iOS: decisions

## Design direction (owner, 2026-12-02)

Terse over verbose, outline over full colour, small and crisp over bubbles. Every screen from here follows it:

- **Colour:** actions are coloured text in a coloured outline (sage to go, red to stop or delete, neutral to cancel). No filled blocks or coloured side bars; a faint tint only while pressed.
- **Words:** the fewest that work ("Stop", "Submit", "Done", one-line hints). An icon alone where it's clear; no icon beside a label that already says it.
- **Size:** 12–13 pt in panels, cards and controls; 28 pt buttons whose 44 pt tap area adds no height; natural width, never stretched. Labels stay on one line and stack rather than wrap.
- **Shape:** plain rows with hairlines over cards, bubbles and peeks.
- **Collapse by default:** resolved requests, the composer until focused, runs.
- **Grouping:** related extras in one fly-up panel, text left and icon right on links, one swipe action per state, tap away to close.
- **Gallery:** every new control gets a gallery case.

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
- **Phone navigation is a drawer, not tabs (owner confirmed: Claude and ChatGPT do the same).**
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
- **Activity, owner's calls:** rows have no complete checkmark and no long-press preview. Swiping left shows one action: Stop for an active session, Mark complete for an idle one, Delete for a complete one (after the spec's "Delete this session?" confirmation, a long swipe included). A long swipe runs it. Rows sit on the page with inset hairlines instead of a bordered card, at 48 pt minimum height.
- **Session screen on iPhone, owner's calls:** the machine, folder and branch sit under the title in the navigation bar instead of in a row of their own. The harness · model · mode line under the composer is gone.
- **iPhone is portrait only (owner's call).** iPad keeps all four orientations. A landscape Pro Max no longer reaches the sidebar layout; the 768 pt switch now only matters on iPad.
- **Work phrases are on with no preference yet.** The spec's "Spicy status messages" toggle is an account preference; it lands with Preferences in slice 7. The italic is synthesised, since the Plex italic face isn't bundled.
- **Request buttons are outlines, and "Deny and stop" reads "Stop" (owner's calls).** Allow and Answer are sage text in a sage outline, Deny is neutral, and Stop is red; none is filled. The host's `cancel` option already denies and ends the turn, so the app shows its "Deny and stop" label as "Stop". The resolved row still says "Denied and stopped".
- **Question form: "Submit"; sign-in links: "Done"; resolved requests collapse; jump to latest is an icon (owner's calls).** The accept button on a multi-question form reads "Submit", not the spec's "Submit answers". A resolved request starts as its one-line outcome and opens the original card, read-only, with what was chosen.
- **Sub-agents can't be messaged from iOS yet.** The child canvas shows the conversation and Stop, with a note in place of the input, until the host exposes a delivery path the app can use.
- **Composer (owner's calls):** the status line is back as the spec draws it (agent mark, model, effort, mode, context ring). Send and Stop are outlines, not fills. There is no focus ring. The box is one line until the field is selected; selected, the text takes the full top row and Attach, Settings, Stop and Send sit on a row below.
- **The soft keyboard's Return is a newline; Send sends** (the spec's prescribed deviation from the web). A hardware Return or ⌘Return sends, and Shift-Return is a newline.
- **Composer Stop shows only while the session is starting or running (owner's call).** The spec also shows it while waiting; a waiting session's request card has Stop instead.
- **The session ⋯ menu opens Details, Changes and Files as sheets**, on iPad as well, until there is an inspector pane. "Show every step" follows the account `quiet` preference.
- **The composer has one + that opens a fly-up panel instead of Attach and a settings cog (owner's call).** The panel holds a Photos tile, then Model, Reasoning and Permissions rows with pickers that apply at once; it replaces the settings sheet.
- **Permission hints are one short line each (owner's wording),** not the spec's sentences: "Tools run without approval", "Asks only when unsure", "Edits run, other tools ask", "Asks before changing things", "Plans only, changes nothing".
- **New session, to the design direction:**
  - Rows are plain lines with hairlines in the app's small type, not an inset-grouped form; values draw their own menu labels.
  - The usage line reads "58% left · Fable 93%" rather than "58% remaining | Fable 93% remaining".
  - Permission hints use the composer's one-liners ("Tools run without approval"), and Start from's are "Fetches the latest on Create" / "Uses this machine's commit".
  - The folder picker's confirm button is "Use" (VoiceOver "Use this folder"); its toolbar is icons only.
  - Cancelling with a typed name, prompt or image asks "Discard this session?" (Discard / Keep editing), and swipe-down is disabled while there is a draft.
- **Last folder per machine:** kept in `UserDefaults` as `outpost.lastFolder` (the web's `localStorage` equivalent); the last model per agent goes to the account's `defaultModel`.
- **Machines, owner's calls and mine:**
  - Rename and Remove are in the row's long-press menu and the machine page's ⋯ menu; the spec has neither because the web has neither.
  - Remove calls `DELETE /api/v1/devices/{id}` after a small sheet ("Remove {name}?", one line, Cancel and a red-outlined Remove). It closes the connection without the reconnect cycle and forgets the pinned key and local name.
  - Rename goes to the server (`PATCH /api/v1/devices/{id}`), as the web's does, so the name follows the account. It shows here at once and goes back if the server refuses it; a name set by an older build stays on this device until the machine is renamed again. Clearing the field goes back to the hostname.
  - The list and the page are plain rows with hairlines, not cards; the row mark is a bare server symbol in sage or faint, with no tile. Section titles are small uppercase words with no icon.
  - Software shows `2.1.333 → 2.1.334` beside a sage-outlined "Update" instead of "Update to 2.1.334".
  - While a chart is scrubbed, the tile's headline shows the value and how long ago in place of the readout chip the spec puts over the chart.
  - The key-changed callout is two short lines ("This machine's key has changed" / "Expected if you reinstalled the agent. If you didn't, don't connect.") and "Connect anyway" in a red outline, then a confirm sheet, as the spec's iOS addition asks.
  - The Add sheet keeps one hint line and one footnote instead of the three steps; Copy and Share are icons beside the command.
  - The machine page leaves out Files and Terminal until those screens exist.
- **Preferences, owner's calls and mine:**
  - Mode stays on this device with Match system, Dark and Light and no hint (owner). There is no Server section, transport check, design catalog, Sign out row or version line; Sign out stays in the account menu.
  - The palette is now the account's, as the spec says. The store writes it to `outpost.palette`, which the root already reads, so the first frame after launch uses the last value.
  - Hints are one line or none: "One line for each stretch of work.", "Goes into the turn under way." / "Waits for the turn to end.", "MCP clients you sign in with can reach your machines.", "Read only." / "Can start, message, answer and stop sessions." The MCP note drops its second sentence.
  - Switches are a small sage outline (30 × 18) and the whole row toggles, instead of the system's 51 pt switch. Pickers draw their value in the app's 13 pt type, as the composer's settings rows do.
  - MCP machine rows have no server icon. A small spinner beside the section title shows while a change is applied.
  - "Show wire debug view" is left out: the spec's reference build has no such row and iOS has no Debug tab.
  - The reported outlines open in place, as on the web, rather than on a pushed screen.
  - Developer › Preferences gallery draws a refused save and every machine status from fixed data.
- **Diagrams, code and images in replies:**
  - Mermaid 12.3 is bundled as `Resources/Diagrams/mermaid.min.js` (MIT, licence beside it) rather than fetched, so diagrams draw offline and no page can be swapped in.
  - One offscreen WKWebView draws every diagram. It loads Mermaid only on first use, blocks all network loads with a content rule list, runs Mermaid in strict mode with HTML labels off, and refuses diagrams with image nodes, as the web does. An SVG is drawn only as an image, so none of it runs.
  - Each diagram is rasterised once per source and theme to a PNG at screen scale and cached in memory and under Caches. Scrolling, re-rendering and relaunching show the cached bitmap, and nothing is drawn twice. A fence still being written shows "Drawing…" until it closes.
  - Code is coloured by a small tokenizer in `Highlight.swift` (keywords, strings, numbers, comments, types, markup and diff lines) instead of a grammar engine, cached per block. The language label and copy icon sit above the code, small and muted.
  - Images an agent points at, and images sent with a message, are read with `files.read` from the machine, as the web reads them. A web address stays a link.
  - Plex italic isn't bundled, so emphasis slants the upright face.
- **Canvas steps, git cards, sign-in links and keys:**
  - Git cards and step rows follow the outline direction: hairline border and no fill when things went well; warn and danger keep a faint tint. The sha is plain mono text, not a chip.
  - Tool input prints with sorted keys, because the wire `JSONValue` keeps objects as dictionaries.
  - The sign-in link card has Open, Copy and paste-and-Finish. The spec's WKWebView interception is left out: credentials would be typed into a web view the app controls, which RFC 8252 rules out, and Google refuses embedded views.
  - Keyboard shortcuts are menu commands driven by focused values, so they show in the hold-⌘ overlay. New Window, the quick switcher, the terminal and inspector keys are left out until those exist.
  - Smart dashes stay on in the composer: SwiftUI's field has no switch for them, and a UIKit-backed composer is a larger change.
- **Green only where it means something (owner):** the app-wide tint is the foreground colour, so system buttons, alerts, menus and Cancel are neutral. Accent is used on purpose: a confirm check that can run, a toggle that is on, progress and the current selection. Success and danger keep their colours. In the Boring palette the accent itself is neutral (near-black in light, near-white in dark), where the web keeps sage.

## The sidebar collapses to a rail (owner's call, 2026-12-02)

The spec's iOS note replaces the web's 64 pt icon rail with the system sidebar toggle. The owner asked for the web's rail: the toggle sits beside Preferences and collapses the sidebar to icons, with a divider before Agents and one usage wheel per account; in the rail the toggle moves below Preferences. ⌃⌘S stays on the toggle, which is now on every screen.

- **Presence:** the app tells the server when it is in front, as a lease it renews every 15 seconds (`PresenceReporter`, `AppPresence`), and gives the lease up when it leaves the front.
  - In front means the scene is `.active`. The app switcher and a notification pulled over the app are not.
  - The lease is named by the install's push installation id.
  - The app does not yet say which requests it showed (`seen`), so the server takes it that whoever has it in front sees everything there. That is what it assumed from the open connection before.
  - A note an agent sends itself (`notify_operator`) gets its system banner even while the app is in front, because the app shows it nowhere else. Requests and finished sessions still get none: "Needs you" shows them in place.
