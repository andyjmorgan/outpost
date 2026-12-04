# Gemini in Outpost

The host adapter uses the personal Google sign-in in Antigravity CLI. Its wire ID is `antigravity`. Users see **Gemini**. The first release supports a session on the host's default Google login with explicitly selected Full access. The host rejects other permission modes and Plan before recording a new session. The usual terminal-scope check still applies.

## Web changes

| Slice | Placement and behavior | Acceptance check |
| --- | --- | --- |
| 1. Harness picker | Add Gemini to the Agent row in New session. Read the selected machine's `host.info`, require `antigravity.permissionModes` to include `full-access`, then load `models.list` for that harness. Picking Gemini requires an explicit permission choice before Create. | Switching from Ask on Claude or Codex leaves Create unavailable until the operator picks Full access. Changing machines clears stale availability and model selections. A host without the capability continues to offer its existing agents. |
| 2. Usage | Read `usage.read` for the Google login. With one or two subscriptions, show labeled bars in the expanded menu. From three onwards, show a single row of provider icons and wheels, using the collapsed rail’s visual style. Count accounts after grouping. Give Gemini one ring per model pool, showing the most-used window in each. The Usage dialog shows every measured window under its provider-supplied group, including reset times when available. | A partner model reaching its weekly limit affects the partner row. Missing readings show an unavailable state. Without a verified shared account ID, readings from different machines stay distinct. |
| 3. Routing and defaults | Add Gemini to Preferences and lowest-usage selection once the host can explicitly associate a model with a quota pool. Compare the tightest applicable window across eligible choices. Keep an explicit permission choice when applying defaults. | A Claude model served by Google consumes the Google partner pool. A direct Claude subscription has its own limits. An unknown model-to-pool mapping is ineligible for automatic routing. |

The controls in the figures are proposals. Percentages and reset times are illustrative. The branch includes the Gemini glyph and label for incoming sessions, plus a Full access filter in their settings. The picker, sidebar data loading and routing are separate web changes.

### New session

On phones, tapping anywhere in the Agent row opens the native picker for Claude Code, Codex and Gemini. The closed row shows the selected agent and the limiting quota window for its selected model. In the 360 px mock the row has a 60 px tap target. Choosing Gemini leaves Permissions as a separate explicit choice.

![Mobile Agent dropdown with Gemini selected and permissions awaiting a choice](mobile-agent-dropdown.png)

On wider layouts, keep the three agents visible for one-tap switching when their labels fit. [Inline picker mock](harness-picker.png)

### Usage

The expanded menu shows labeled usage bars for one or two subscriptions. With three or more subscriptions, group the icon-and-wheel buttons at the left of the row. Leave 4 px between an icon and its wheel and 8 px between subscriptions. Each pair has a tap target of at least 44 × 44 px. In the 256 px drawer mock the usage section measures 123 px high with two subscriptions and 53 px with three. Gemini counts once even though its subscription has four windows.

![Expanded menu with two subscriptions in bars and three subscriptions in a single row of wheels](subscription-wheels.png)

In the same 256 px menu, the gap between provider pairs falls from 27 px to 8 px. The visible group spans 160 px, down from 204 px. [Three-subscription spacing comparison](three-subscriptions-spacing-comparison.png)

Tap a wheel to open Usage at that subscription. Give each button the account or profile name on focus and hover and an accessible label. Keep the row within the drawer when there are more accounts than fit by reserving the last slot for a `+N` button that opens the full list. Gemini’s outer ring summarizes its own models and the inner ring summarizes its partner models. All four window percentages and reset times are available in the detail view. [Gemini usage detail, right panel](usage.png)

## Host verification

On the v0.1.318 source base, the opt-in tests started an isolated host against the personal CLI. Antigravity 1.5.24 returned eight models and four quota windows. The host started a session, received the requested text, reloaded its native conversation and forked its latest turn to a distinct native ID. A separate test held a real loopback MCP tool call until the host journal recorded the steer at the CLI. The resulting single turn included both the tool receipt and the steered instruction.

```sh
go test ./internal/host/harness/antigravity ./internal/host/agent
OUTPOST_LIVE_GEMINI=1 go test -count=1 -run '^TestLiveAntigravity' -v ./internal/host/agent
```

The live command uses the machine's Google sign-in and consumes subscription capacity. The default tests use a deterministic fake CLI. They exercise overlapping replies, cancellation, stale steers, native form answers, process loss, identity checks, chunked output and quota conversion.

Further parity work includes child-agent canvas controls, dedicated edit-diff cards, background wake events, restricted permissions and named Google subscription profiles. Flat native form questions are supported. The adapter declines unsupported forms and cancels exceptional ACP permission requests. The MCP named-agent creation tool defaults to Ask, so its Gemini creation path requires separate product work.
