// How much an agent may do on its own. The same choices for every agent (docs/contract.md,
// section 7); Codex has no separate planning mode.

export interface Mode {
  id: string;
  label: string;
  hint: string;
  mode: "ask" | "accept-edits" | "auto" | "full-access";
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
