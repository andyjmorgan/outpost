// How much an agent may do on its own. The same choices for every agent (docs/contract.md,
// section 7); Codex has no separate planning mode.

import type { Harness, SessionMode } from "@wire/hostWire";

export interface Mode {
  id: string;
  label: string;
  hint: string;
  mode: SessionMode;
  plan?: boolean;
  yolo?: boolean;
}

// Full access comes first: it is the default unless the account's preferences say otherwise.
export const MODES: Mode[] = [
  {
    id: "full-access",
    mode: "full-access",
    label: "Full access",
    hint: "Never asks. Every tool call runs without approval.",
    yolo: true,
  },
  {
    id: "auto",
    mode: "auto",
    label: "Auto",
    hint: "Decides for itself what is safe to run, and asks about the rest.",
  },
  {
    id: "accept-edits",
    mode: "accept-edits",
    label: "Accept edits",
    hint: "File edits go through on their own. Other tools still ask.",
  },
  {
    id: "ask",
    mode: "ask",
    label: "Ask",
    hint: "Asks before the first use of each tool that can change things.",
  },
  {
    id: "plan",
    mode: "ask",
    plan: true,
    label: "Plan",
    hint: "Reads and plans. Changes nothing until you say so.",
  },
];

/**
 * The permission modes a harness offers on a machine. When the machine advertises a restricted
 * permissionModes list (for instance an older host that only runs Gemini in full-access, or an
 * older CLI without Auto), follow that list; Plan is available whenever a Gemini host supports Ask.
 * Grok goes by its list the same way: a host that can run it advertises all four, so Plan too.
 */
export function modesForHarness(harness: Harness, permissionModes?: readonly SessionMode[]): Mode[] {
  if (harness === "claude") return MODES;
  if (harness === "codex") return MODES.filter((m) => !m.plan);
  if (permissionModes?.length) {
    const canPlan = permissionModes.includes("ask");
    return MODES.filter((m) => (m.plan ? canPlan : permissionModes.includes(m.mode)));
  }
  return MODES;
}

/**
 * What a new named agent starts in until someone picks: the most permissive mode its machine offers
 * for the harness. Agents run unattended, so one that asks would stall at its first prompt.
 */
export function agentStartMode(modes: readonly Mode[]): Mode | undefined {
  return modes.find((m) => !m.plan);
}

/**
 * Pick the active permission mode from a requested mode id (user selection or account default).
 * Falls back safely without ever escalating a restricted choice into full-access.
 */
export function resolveMode(modes: readonly Mode[], requestedId: string): Mode | undefined {
  const direct = modes.find((m) => m.id === requestedId);
  if (direct) return direct;
  const requested = MODES.find((m) => m.id === requestedId);
  if (requested) {
    const base = modes.find((m) => !m.plan && m.mode === requested.mode);
    if (base) return base;
  }
  return modes.find((m) => m.id === "ask") ?? modes.find((m) => !m.yolo);
}
