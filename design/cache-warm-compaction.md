# Cache-warm compaction for scheduled named agents

Draft design for review, 2026-12-11. This file is temporary and is removed before anything is
built. It follows Competitive-Analysis's proposal from 10 December (from T3 Code #51064) and was
checked against `main` at 8295f087.

## The idea

A named agent with a schedule runs, finishes its turn and sleeps until the next run. That next
run usually comes after the prompt cache has expired (5 minutes, or 1 hour on some accounts). So
the next run's first call pays to write the whole conversation back into the cache, and every
later call in that run re-reads it. If the conversation is big, Outpost should ask the harness to
compact it just after the run ends, while the cache is still warm. Compacting then reads the
history at the cache price. The next run starts from a short summary.

## What it does

Compaction is an opt-in checkbox on a schedule, "Compact after this run", not an agent-wide
setting. A named agent that is mostly a conversation, such as SRE, never has the box ticked and
is left alone; Claude's own auto-compaction still applies to it as now. When a turn started by a
ticked schedule (`trigger: 'scheduled'`) ends, the host waits a 60-second settle period and then checks the rules below again under the session lock. If
they all still hold, it sends the harness a compaction turn (for Claude Code, `/compact` with
Outpost's instructions). The chat shows the existing `compaction` row, marked as done by Outpost.

- **Feature switch:** `warm_compaction`, a per-user Labs switch that is off by default
  (`featureDefs`, `PerUser: true`). Like OpenCode, it reaches the host in
  `directory.snapshot.warmCompaction`. With it off, nothing below runs.
- **Per-schedule checkbox:** "Compact after this run" in the schedule editor on the Triggers
  page and the agent's profile, off by default. Unticking it is the per-agent off switch. Only
  turns started by that schedule qualify: a wake, a person's message or another agent's message
  never causes a compaction. A one-off wake can't carry the box in v1; wakes count only as the
  next known run for rule 2.
- **Size threshold:** nothing happens below **100K tokens** of context in use. This is a host
  setting (`OUTPOST_WARM_COMPACT_MIN`). The number comes from the break-even point in the cost
  section (about 65K), with a margin. The host reads the size from the harness
  (`get_context_usage`, already used by `session.inspect`). The process is still running at
  that point, so the read costs nothing.

## The six trigger rules

| # | Proposed rule | Verdict | Reason |
|---|---|---|---|
| 1 | A turn has just ended, with no background tasks and no open request | **Keep, narrowed** to turns started by a ticked schedule, with the skip conditions folded in | A conversational turn is exactly where compaction intrudes, so it never qualifies. `Busy()` already defines what's live. Also skip if the turn failed (that includes usage limits), and skip if the chat was compacted since its last real turn, so there's no double compaction and no retry loop. |
| 2 | The next known run is past the cache lifetime | **Keep, and require a known next run** | The next run is the earlier of `ScheduleState.NextAt` (not paused) and the first pending `Wake.At`. If no run is known, skip in v1: the next turn could be a person returning in two minutes. The cache lifetime is measured rather than set (see failure modes); 5 minutes is the default until it's measured. |
| 3 | The conversation is big | **Keep**, as the size threshold | 100K, not T3 Code's 200K. Claude Code compacts by itself at about 155K in a 200K window, so a 200K threshold would never fire there. |
| 4 | The agent is Claude | **Replace** with an adapter capability | v1 sets it only for Claude Code. The claim that "Codex's cache doesn't expire" doesn't match OpenAI's documented behaviour, where caches clear after minutes to an hour. A harness opts in once we've confirmed it compacts on request and its cache expires. |
| 5 | Nobody is looking (no presence lease) | **Merge into the settle check** | The host can't see presence leases: they're per account and held at the relay. What it can check is that no client is subscribed to this session (`Service.Subscribe`) and that nothing was queued or sent by a person or another agent during the settle period. That's a closer signal than presence anyway. |
| 6 | It's switched on for the agent | **Replace** with the per-schedule checkbox | An agent-wide default would reach chatty agents like SRE that already manage their own context. Ticking the box on a schedule is a deliberate choice for that one run, and the Labs switch sits over it. |

## What's kept

Compaction shrinks only the model's working context. Outpost's own record of the chat in the
session store is untouched, so the person still sees the whole history on every device.

- **Standing prompt and identity:** these go in through `--append-system-prompt-file`
  (`sess.Instructions`), outside the message history. Compaction can't touch them.
- **Memory files:** `CLAUDE.md` files and Claude's auto-memory are reloaded after compaction
  (they appear in `ContextDetail.MemoryFiles`). So anything an agent must not lose belongs in a
  file or in Chalk, not only in the chat. That's already the advice for scheduled agents. The
  compaction instruction reminds the agent of this. It doesn't make it write anything first,
  because an extra turn would cost more than it saves.
- **Instructions sent with `/compact`:** keep the latest assignment and its report almost word
  for word, open commitments and questions to the person, IDs, watermarks and links named in
  the last two runs, and any instruction the person gave that's still in force. Drop tool output
  and anything already settled.
- **Recent turns:** Claude Code summarises everything, including the last turn, and there's no
  "keep the last N verbatim" option. The instruction above is how recent work survives. If an
  agent needs exact text, turn the setting off for that agent.

## Where it lives

All of it runs on the **host**. The host already owns the schedule, the wakes, the busy state,
the harness process and the context size, and it runs while the relay is unreachable. The server
owns only the Labs switch, as it does for OpenCode. New code goes in
`internal/host/session/warmcompact.go`, called from the place where a turn's end is committed.

## Wire and contract changes

- `directory.snapshot`: optional `warmCompaction` bool (absent means off).
- `AgentSchedule` (the schedule set and read through `agents.*` and the MCP `agent_schedule`
  tool): an optional `compactAfter` bool, absent meaning off. A host advertises
  `agents.compactAfter` the way it advertises `agents.pauseSchedule`, and clients don't offer
  the checkbox to a host without it (an older host would drop the field).
- The `compaction` item body gets `by: "outpost"` and the sizes before and after, so the chat
  can say "Compacted by Outpost: 182K → 24K".
- `docs/contract.md` gains a short section, and `wire/host.openrpc.json` is regenerated. Nothing
  changes on the relay.

## Cost and benefit

The figures below are in input-token equivalents, using API price ratios: cache read 0.1×,
cache write 1.25× (5-minute cache) or 2× (1-hour cache), output 5×. The example is a daily agent
with 180K of context (about 30K of it system prompt and tools) that makes 20 model calls per
run.

| | Compaction call | Next run's first call (cold) | 19 later calls | Total per day |
|---|---|---|---|---|
| Without | none | 180K × 1.25 = 225K | 19 × 18K = 342K | **~567K** |
| With warm compaction | 18K read + 6K summary × 5 = 48K | 36K × 1.25 = 45K | 19 × 3.6K = 68K | **~161K** |

That's about 70% less per run. With a 1-hour cache, cold writes cost 2×, so the saving is
larger. For each run, compaction costs about 0.1U + 30K. It saves about 1.25 × (U − 36K) on the
cold write, plus the cheaper later reads. Considering only the write, it breaks even at about
U ≈ 65K, and lower once the later reads count too. That's where the 100K threshold comes from.

On subscription accounts the cost is quota, not dollars. How quota counts cache reads isn't
published, so measure it on our accounts before assuming the same ratio. Without this feature,
Claude would also compact by itself at about 155K, in the middle of a later run and against a
cold cache: the most expensive time.

## Failure modes

- **The cache is actually cold:** the TTL was misjudged, or the settle period was too long. The
  compaction then pays for a full cold read, which is worse than doing nothing. To avoid that,
  the host checks the compaction turn's own usage. If `cacheRead` is near zero, it records that
  the cache was cold and doubles its settle margin. Each turn's `Usage` already gives the data
  to measure the real TTL per machine.
- **A person writes during the settle period or during compaction:** in the settle period, the
  message cancels the compaction. During compaction, it's queued as now. The cost is up to about
  a minute of extra wait.
- **A summary loses something the agent needed:** the agent asks again or redoes work. The
  checkbox and memory files cover this. Leave it in Labs until a week of trial runs
  shows this isn't happening.
- **Compaction fails or the host restarts mid-way:** the failed row is shown, the chat counts as
  attempted at that turn, and there's no retry until a new real turn. A restart is handled like
  any other interrupted turn.
- **The standing prompt changes, or the agent is deleted, during the settle period:** the
  checks are repeated under the session lock (like `DeleteAgent`) and the compaction is skipped.
- **Usage limit:** a failed turn skips compaction. A compaction that hits the limit just fails.
- **A host update is held back:** a compaction is a turn, so the restart waits for it, but only
  for a minute or so.

## Testing

- **Unit:** the decision is a pure function of the session, its schedule and wakes, the context
  size, its subscribers, the last-turn result and the settings. A table test covers each rule
  and each skip, including a turn from an unticked schedule, a wake or a person, a paused schedule, a wake inside the TTL, no known next run, an open
  question, a background shell, a turn that failed, the chat having just been compacted, and a
  harness without the capability.
- **Host integration:** use the stand-in Claude CLI (`FAKE_CLAUDE_LOG`) to check that a turn's
  end with the rules met sends `/compact` with the instructions, and that a message in the
  settle period, a subscriber or a deleted agent stops it.
- **Live:** run the Claude test gated by `OUTPOST_LIVE_CLAUDE=1`. Build a chat past a lowered
  threshold, end a turn, and check that the compaction turn's `cacheRead` is most of the
  context (proof it ran warm) and that the next turn's context is under 20% of the size before.
- **Trial:** turn it on for Competitive-Analysis and one other daily agent for a week. Compare
  per-run usage with the week before, and read each run's report for missing context.

## Decisions for Andrew

1. Opt-in checkbox per schedule (proposed, after Andrew's SRE point), rather than an agent-wide
   setting? The checkbox is a new control, so it needs a mock in both themes before it's built.
2. Skip agents with no known next run in v1, as proposed?
3. 100K threshold, and 60-second settle period?
