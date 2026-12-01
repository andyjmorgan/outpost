import type { Item } from '../outpost/sessions'

/** The kinds of step that count as using a tool. Thinking, plans and approvals do not. */
export const TOOL_KINDS = ['command', 'file_change', 'web_search', 'tool'] as const
export type ToolKind = (typeof TOOL_KINDS)[number]

export type RankedTool = { kind: ToolKind; count: number; failed: boolean }

const isTool = (type: string): type is ToolKind => (TOOL_KINDS as readonly string[]).includes(type)

/**
 * The three tools a run used most, most used first. A tie goes to the tool used first, so the
 * order only changes when one tool really overtakes another. A tool is failed once any of its
 * calls failed.
 */
export function rankTools(items: Item[]): RankedTool[] {
  const seen = new Map<ToolKind, RankedTool & { first: number }>()
  items.forEach((item, n) => {
    if (!isTool(item.type)) return
    const entry = seen.get(item.type) ?? { kind: item.type, count: 0, failed: false, first: n }
    entry.count++
    if (item.status === 'failed') entry.failed = true
    seen.set(item.type, entry)
  })
  return [...seen.values()]
    .sort((a, b) => b.count - a.count || a.first - b.first)
    .slice(0, 3)
    .map(({ kind, count, failed }) => ({ kind, count, failed }))
}
