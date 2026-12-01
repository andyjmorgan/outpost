import type { Item } from '../outpost/sessions'

export type RankedTool = { key: string; count: number; failed: boolean; item: Item }

/**
 * The three tools a run used most, most used first. keyOf names what a step looks like (null for
 * a step that is not a tool use: thinking, plans, approvals), so steps that look alike count
 * together. A tie goes to the tool used first, so the order only changes when one tool really
 * overtakes another. A tool is failed once any of its calls failed; item is its latest call.
 */
export function rankTools(items: Item[], keyOf: (item: Item) => string | null): RankedTool[] {
  const seen = new Map<string, RankedTool & { first: number }>()
  items.forEach((item, n) => {
    const key = keyOf(item)
    if (key === null) return
    const entry = seen.get(key) ?? { key, count: 0, failed: false, item, first: n }
    entry.count++
    entry.item = item
    if (item.status === 'failed') entry.failed = true
    seen.set(key, entry)
  })
  return [...seen.values()]
    .sort((a, b) => b.count - a.count || a.first - b.first)
    .slice(0, 3)
    .map(({ key, count, failed, item }) => ({ key, count, failed, item }))
}
