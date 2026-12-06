# Gemini in Outpost

The [control mockups](controls/README.md) propose richer tool rows, diffs, plans and a revised Gemini mark. They include an interactive preview and phone/desktop screenshots for review; they do not change live sessions.

The host adapter uses the personal Google sign-in in Antigravity CLI. Its wire ID is `antigravity`. Users see **Gemini**. The first release supports a session on the host's default Google login with explicitly selected Full access. The host rejects other permission modes and Plan before recording a new session. The usual terminal-scope check still applies.

## New session

On phones, tap the Agent row to open the native picker. On desktop, select an agent directly. Gemini appears on machines that advertise Full access support for Antigravity. Select Gemini, choose Full access, and pick a model from the machine’s catalog or use the CLI default. Switching away from Gemini clears the permission choice. The picker shows the remaining capacity of both Google pools.

Most headroom compares the tightest native Gemini quota window with the Claude and Codex subscription windows. When Gemini wins, the picker selects an available native Gemini model. Partner pools are visible under Usage and manual model selection includes partner models.

## Machine software

Open a machine in the web dashboard to see its installed Gemini CLI version. The host checks Google's Antigravity release manifest for its platform. When a newer version is available, the Update button runs `agy update` on that machine and shows the version the CLI reports afterward.

## Sidebar usage

Click Usage in the expanded sidebar or phone drawer to see every subscription together. One or two subscriptions have labeled bars. Three or four have a single centered row of provider icons and wheels. Each 18 px provider icon sits 4 px from its 26 px wheel, with 8 px between subscriptions. Three subscriptions span 160 px. From five subscriptions, the fourth button shows how many are hidden and opens the complete list. The collapsed desktop rail stacks the accounts vertically.

![Centered Claude, Codex and Gemini subscription buttons in the mobile drawer, captured from the running app with test subscriptions](centered-subscriptions-mobile.png)

Each provider button moves to that subscription in the same list, with its measured windows and reset times. Google contributes one button on each machine that reports its subscription. The outer ring shows the higher usage of the five-hour and weekly Gemini windows. The inner ring does the same for the partner-model windows. A shared seat is grouped across machines when the provider supplies an account ID.

The earlier [mobile picker](mobile-agent-dropdown.png), [desktop picker](harness-picker.png), [usage dialog](usage.png) and [spacing comparison](three-subscriptions-spacing-comparison.png) are design studies.

## Host verification

On the v0.1.318 source base, the opt-in tests started an isolated host against the personal CLI. Antigravity 1.5.24 returned eight models and four quota windows. The host started a session, received the requested text, reloaded its native conversation and forked its latest turn to a distinct native ID. A separate test held a real loopback MCP tool call until the host journal recorded the steer at the CLI. The resulting single turn included both the tool receipt and the steered instruction.

```sh
go test ./internal/host/harness/antigravity ./internal/host/agent
OUTPOST_LIVE_GEMINI=1 go test -count=1 -run '^TestLiveAntigravity' -v ./internal/host/agent
```

The live command uses the machine's Google sign-in and consumes subscription capacity. The default tests use a deterministic fake CLI. They exercise overlapping replies, cancellation, stale steers, native form answers, process loss, identity checks, chunked output and quota conversion.

Further parity work includes child-agent canvas controls, dedicated edit-diff cards, background wake events, restricted permissions and named Google subscription profiles. Flat native form questions are supported. The adapter declines unsupported forms and cancels exceptional ACP permission requests. The MCP named-agent creation tool defaults to Ask, so its Gemini creation path requires separate product work.
